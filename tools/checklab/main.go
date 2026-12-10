// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command checklab fails when a text file of the repository carries data from a private network
// (a lab address, a personal domain, a real host or person name). Examples, fixtures and specs use
// reserved values instead: 192.0.2.0/24, 198.51.100.0/24, 2001:db8::/32, example.com, example.test.
//
// The markers are regular expressions, one per line; a line that starts with # is a comment. The
// repository carries only format-level rules (tools/checklab/markers.txt): the real names to keep
// out are private to each maintainer. They live in a file outside the tree, named by the
// environment variable EPIAK_LAB_MARKERS, which is read in addition when it is set; a variable that
// names a missing file is an error. A line "allow: <text>" names one exact text that is public on
// purpose (the project's site on a personal domain): standing alone, with no letter, digit, dot or
// hyphen glued before it and no letter, digit or hyphen after it, it is taken out of a line before
// the markers are tried, so the same marker anywhere else on that line, or a longer name that only
// contains it, still counts. Run it with `make checklab`.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// skipDirs are never scanned: tool state, dependencies and build output.
var skipDirs = map[string]bool{".git": true, ".claude": true, ".specify": true, ".graphify": true, "vendor": true,
	"node_modules": true, "dist": true, "bin": true, "test-results": true, "playwright-report": true}

// skipFiles are never scanned, by path relative to the root (slash separated): files that are not
// published, and generated lock files whose content is third-party.
var skipFiles = map[string]bool{"CLAUDE.md": true, "go.sum": true, "web/app/package-lock.json": true,
	"tools/checklab/markers.txt": true}

// maxSize is the largest file read; a bigger one is a data file, not text a person wrote.
const maxSize = 8 << 20

// Hit is one marker found in one line of one file.
type Hit struct {
	File   string
	Line   int
	Marker string
}

func main() {
	markersPath := flag.String("markers", "", "markers file (default: tools/checklab/markers.txt under the root)")
	flag.Parse()
	root := "."
	if flag.NArg() > 0 {
		root = flag.Arg(0)
	}
	if *markersPath == "" {
		*markersPath = filepath.Join(root, "tools", "checklab", "markers.txt")
	}
	markers, err := loadAll(*markersPath, os.Getenv("EPIAK_LAB_MARKERS"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "checklab:", err)
		os.Exit(2)
	}
	hits, err := scan(root, markers)
	if err != nil {
		fmt.Fprintln(os.Stderr, "checklab:", err)
		os.Exit(2)
	}
	for _, h := range hits {
		fmt.Fprintf(os.Stderr, "%s:%d: private data (marker %s)\n", h.File, h.Line, h.Marker)
	}
	if len(hits) > 0 {
		fmt.Fprintf(os.Stderr, "checklab: %d hit(s); use reserved example values (see the package comment)\n", len(hits))
		os.Exit(1)
	}
}

type marker struct {
	src   string
	re    *regexp.Regexp
	allow *regexp.Regexp // an "allow:" line: this exact text, standing alone, is public on purpose
}

// loadAll reads the in-tree markers file and, when extra is not empty, the private one it names.
func loadAll(tree, extra string) ([]marker, error) {
	markers, err := loadMarkers(tree)
	if err != nil {
		return nil, err
	}
	if extra == "" {
		return markers, nil
	}
	more, err := loadMarkers(extra)
	if err != nil {
		return nil, fmt.Errorf("EPIAK_LAB_MARKERS: %w", err)
	}
	return append(markers, more...), nil
}

// loadMarkers reads a markers file: one regular expression per line, blank lines and # comments
// ignored. A file with no marker is valid.
func loadMarkers(path string) ([]marker, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error cannot lose data
	var out []marker
	s := bufio.NewScanner(f)
	for n := 1; s.Scan(); n++ {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if text, ok := strings.CutPrefix(line, "allow:"); ok {
			if text = strings.TrimSpace(text); text == "" {
				return nil, fmt.Errorf("%s:%d: allow with no text", path, n)
			}
			re := regexp.MustCompile(`(^|[^A-Za-z0-9.-])` + regexp.QuoteMeta(text) + `([^A-Za-z0-9-]|$)`)
			out = append(out, marker{src: line, allow: re})
			continue
		}
		re, err := regexp.Compile(line)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, marker{src: line, re: re})
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// scan returns every marker found in the text files under root, in path order.
func scan(root string, markers []marker) ([]Hit, error) {
	var hits []Hit
	var allow []*regexp.Regexp
	for _, m := range markers {
		if m.allow != nil {
			allow = append(allow, m.allow)
		}
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if skipFiles[rel] {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			return nil // binary
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, a := range allow {
				line = a.ReplaceAllString(line, "${1}${2}")
			}
			for _, m := range markers {
				if m.re != nil && m.re.MatchString(line) {
					hits = append(hits, Hit{File: rel, Line: i + 1, Marker: m.src})
				}
			}
		}
		return nil
	})
	return hits, err
}
