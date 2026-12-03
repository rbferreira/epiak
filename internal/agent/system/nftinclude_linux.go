// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

var nftInclude = regexp.MustCompile(`^include\s+"([^"]+)"`)

// Bounds of the include walk. It runs as root on every host, once a minute, over text that anyone
// who can write the files chooses, so it is bounded in what it follows (depth, files, names a
// wildcard matches, entries of a directory looked at, include statements of a file, marks it may
// leave) and in time.
const (
	incDepth   = 4
	incFiles   = 64
	incPerGlob = 64
	incScan    = 1024
	incStmts   = 128
	incMarks   = 16 // what the server keeps of Truncated
	incBudget  = 2 * time.Second
)

// includeMark is how an include the walk did not follow is said in the report's Truncated: the
// include's own path or wildcard, written so that it can never be taken for a directory cut (which
// is a plain directory name): a path without a wildcard has its last character in brackets, which
// matches the same path and equals no directory. "" for a path the report could not carry.
func includeMark(t string) string {
	if len(t) > 126 || t == "" {
		return ""
	}
	if strings.ContainsAny(t, "*?[") {
		return t
	}
	return t[:len(t)-1] + "[" + t[len(t)-1:] + "]"
}

// collapseMarks joins the directories the report cut and the marks of includes in the at most
// incMarks entries the server keeps. Over that, the include marks that do not fit are replaced by
// three wildcards for the .nft files at the three depths below /etc: coarser, and still no file the
// agent reads by name (none ends in .nft) is exempted.
func collapseMarks(dirs, marks []string) []string {
	if len(dirs)+len(marks) <= incMarks {
		return append(dirs, marks...)
	}
	keep := max(incMarks-len(dirs)-3, 0)
	out := append(dirs, marks[:min(keep, len(marks))]...)
	for _, c := range []string{"/etc/*.nft", "/etc/*/*.nft", "/etc/*/*/*.nft"} {
		out = appendOnce(out, c)
	}
	return out
}

// errIncludeIncomplete says the include walk could not tell which files nftables loads (a file too
// large to read whole, too many statements, no time left): the round is then unknown, never "the
// files are gone".
var errIncludeIncomplete = errors.New("system: the nftables includes cannot be listed in full")

// stripNftComment removes a "#" comment: the "#" counts only outside a quoted string.
func stripNftComment(l string) string {
	q := false
	for i := 0; i < len(l); i++ {
		switch l[i] {
		case '"':
			q = !q
		case '#':
			if !q {
				return l[:i]
			}
		}
	}
	return l
}

// nftTarget is the path an include line names. nft searches a relative name in its include
// directory, /etc by default (-I), not in the directory of the file that includes it, and "./" names
// the working directory, which the unit starts as "/". The path is cleaned, so "/etc/x/../y" is
// "/etc/y".
func nftTarget(t string) string {
	switch {
	case strings.HasPrefix(t, "/"):
	case strings.HasPrefix(t, "./"):
		t = "/" + t
	default:
		t = "/etc/" + t
	}
	return path.Clean(t)
}

// nftIncludes lists, by their path on the host, the files nftables loads because
// /etc/nftables.conf, /etc/nftables.nft (Alpine) or /etc/sysconfig/nftables.conf includes them, directly or through another
// included file, and the marks of everything it did not follow, for the report's Truncated: the
// include target itself, an exact path or a wildcard, so only what was cut is taken for not lost.
// Only the include lines are read; nothing of them is kept or sent.
//
// Everything is opened below /etc, once, with no symbolic link on the way (see beneath). A path
// outside /etc, or that is not a regular file, is not followed. A wildcard is in the file name only.
func (f *Firewall) nftIncludes() (files, marks []string, err error) {
	root, err := openBeneath(path.Join(f.o.Root, "etc"))
	if err != nil {
		return nil, nil, nil // no /etc to read, or it is not a directory: no includes
	}
	defer root.Close()
	deadline := time.Now().Add(incBudget)
	type item struct {
		rel   string
		depth int
	}
	queue := []item{{"nftables.conf", 0}, {"nftables.nft", 0}, {"sysconfig/nftables.conf", 0}} // nftables.nft is Alpine's main file
	visited := map[string]bool{}
	got := map[string]bool{}
	marked := map[string]bool{}
	mark := func(t string) {
		if m := includeMark(t); m != "" && !marked[m] {
			marked[m] = true
			marks = append(marks, m)
		}
	}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if visited[it.rel] {
			continue
		}
		visited[it.rel] = true
		fd, err := root.openFile(it.rel)
		if err != nil {
			continue
		}
		// A source larger than the read limit is read up to it, as the report reads it (its
		// FirewallFile says Truncated): the same text gives the same files every round, so what is
		// past the limit was never listed and cannot read as lost.
		b, err := io.ReadAll(io.LimitReader(fd, maxFirewallFile))
		_ = fd.Close()
		if err != nil {
			return nil, nil, errIncludeIncomplete
		}
		stmts := 0
		for _, line := range bytes.Split(b, []byte("\n")) {
			l := strings.TrimSpace(stripNftComment(string(line)))
			for _, stmt := range strings.Split(l, ";") {
				m := nftInclude.FindStringSubmatch(strings.TrimSpace(stmt))
				if m == nil {
					continue
				}
				if stmts++; stmts > incStmts || time.Now().After(deadline) {
					return nil, nil, errIncludeIncomplete
				}
				t := nftTarget(m[1])
				if !strings.HasPrefix(t, "/etc/") {
					continue
				}
				if it.depth >= incDepth || len(got) >= incFiles {
					mark(t) // not followed: said, and not taken for lost
					continue
				}
				hits, trunc := f.globBeneath(root, strings.TrimPrefix(t, "/etc/"))
				if trunc {
					mark(t)
				}
				for _, h := range hits {
					if got[h] {
						continue
					}
					if len(got) >= incFiles {
						mark(t)
						break
					}
					got[h] = true
					files = append(files, "/etc/"+h)
					queue = append(queue, item{h, it.depth + 1})
				}
			}
		}
	}
	sort.Strings(files)
	return files, marks, nil
}

// globBeneath expands an include target given relative to /etc: the name itself, or, with the
// shell's wildcards in the file name only, the regular files of its directory that match, the first
// incPerGlob by name out of at most incScan entries looked at. trunc says some were not listed: there
// were more, or the directory could not be read to the end.
func (f *Firewall) globBeneath(root *beneath, rel string) (hits []string, trunc bool) {
	dir, pat := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	if strings.ContainsAny(dir, "*?[") {
		return nil, false // nft expands these too; the agent follows wildcards in the file name only
	}
	if !strings.ContainsAny(pat, "*?[") {
		if !validFileName(path.Base(rel)) || len(rel)+len("/etc/") > 128 {
			return nil, false
		}
		return []string{rel}, false // opened, and found regular or not, when it is read
	}
	d, err := root.openDir(dir)
	if err != nil {
		return nil, !errors.Is(err, os.ErrNotExist) // no such directory: nothing matches, as in nft
	}
	defer func() { _ = d.Close() }()
	var names []string
	scanned := 0
scan:
	for {
		ents, err := d.ReadDir(128)
		for _, e := range ents {
			if scanned >= incScan {
				trunc = true
				break scan
			}
			scanned++
			if ok, _ := path.Match(pat, e.Name()); ok && e.Type().IsRegular() && validFileName(e.Name()) {
				names = append(names, e.Name())
			}
		}
		if err != nil {
			trunc = trunc || !errors.Is(err, io.EOF)
			break
		}
	}
	slices.Sort(names)
	if len(names) > incPerGlob {
		names, trunc = names[:incPerGlob], true
	}
	for _, n := range names {
		p := n
		if dir != "" {
			p = dir + "/" + n
		}
		if len(p)+len("/etc/") <= 128 {
			hits = append(hits, p)
		}
	}
	return hits, trunc
}
