// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package localfiles reads the local checks and actions defined in /etc/epiak/actions.d/ (spec
// 003, FR-012, research R17). Only root decides what runs: a file is used only if it and every
// directory above it are owned by root and writable by nobody else, and it is not a symbolic
// link. A file with any error is ignored as a whole, and the reason is reported to the server.
package localfiles

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Dir is where the files live.
const Dir = "/etc/epiak/actions.d"

// Limits of data-model.md.
const (
	minEvery       = 10 * time.Second
	maxEvery       = time.Hour
	defaultTimeout = 60 * time.Second // actions
	maxTimeout     = time.Hour
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

// Check is a local check: its command runs every Every, for at most Timeout.
type Check struct {
	Name    string
	Run     string
	Every   time.Duration
	Timeout time.Duration
	File    string
}

// Action is a command an operator can run by its name.
type Action struct {
	Name    string
	Run     string
	Timeout time.Duration
	File    string
}

// Set is everything the directory defines, and how each file was read.
type Set struct {
	Checks  map[string]Check
	Actions map[string]Action
	Files   []agentproto.File
}

// Rule is who may own the files: root on a host, the test's own user in tests. Top is the last
// directory checked going up, /etc on a host.
type Rule struct {
	UID int
	Top string
}

// HostRule is the rule on a host.
var HostRule = Rule{UID: 0, Top: "/etc"}

// fileDoc is the format of a file. Unknown keys make it invalid, so a typo is reported.
type fileDoc struct {
	Actions map[string]struct {
		Run     string `yaml:"run"`
		Timeout string `yaml:"timeout"`
	} `yaml:"actions"`
	Checks map[string]struct {
		Run     string `yaml:"run"`
		Every   string `yaml:"every"`
		Timeout string `yaml:"timeout"`
	} `yaml:"checks"`
}

// Load reads every *.yaml file of dir, in name order. A missing directory defines nothing.
func Load(dir string, rule Rule) Set {
	set := Set{Checks: map[string]Check{}, Actions: map[string]Action{}, Files: []agentproto.File{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return set
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yaml") && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	dirReason := checkDirs(dir, rule)
	for _, name := range names {
		path := filepath.Join(dir, name)
		reason := dirReason
		var checks []Check
		var actions []Action
		if reason == "" {
			reason = checkFile(path, rule)
		}
		if reason == "" {
			checks, actions, reason = parse(path)
		}
		if reason == "" {
			reason = duplicates(set, checks, actions)
		}
		if reason != "" {
			set.Files = append(set.Files, agentproto.File{Path: path, State: agentproto.FileIgnored, Reason: reason})
			continue
		}
		f := agentproto.File{Path: path, State: agentproto.FileLoaded}
		for _, c := range checks {
			set.Checks[c.Name] = c
			f.Checks = append(f.Checks, agentproto.LocalCheck{Name: c.Name, Run: c.Run,
				EveryS: int64(c.Every / time.Second), TimeoutS: int64(c.Timeout / time.Second)})
		}
		for _, a := range actions {
			set.Actions[a.Name] = a
			f.Actions = append(f.Actions, agentproto.LocalAction{Name: a.Name, TimeoutS: int64(a.Timeout / time.Second)})
		}
		set.Files = append(set.Files, f)
	}
	return set
}

// Reasons are codes with parameters, "@code|param|…", which the server translates.
func reason(code string, params ...string) string {
	return "@" + strings.Join(append([]string{code}, params...), "|")
}

// Trusted applies the rule to another file under /etc/epiak, and to every directory above it, as to
// a file of this directory: "" when only root could have written it, or the coded reason it must
// not be used (spec 092: /etc/epiak/vantage.yaml).
func Trusted(path string, rule Rule) string {
	if r := checkDirs(filepath.Dir(path), rule); r != "" {
		return r
	}
	return checkFile(path, rule)
}

// checkDirs applies the rule to dir and every directory above it up to rule.Top.
func checkDirs(dir string, rule Rule) string {
	d := filepath.Clean(dir)
	top := filepath.Clean(rule.Top)
	for {
		if r := checkOwner(d, rule, true); r != "" {
			return r
		}
		if d == top || d == filepath.Dir(d) {
			return ""
		}
		d = filepath.Dir(d)
	}
}

func checkFile(path string, rule Rule) string {
	return checkOwner(path, rule, false)
}

// checkOwner applies the rule to one path, without following a symbolic link.
func checkOwner(path string, rule Rule, dir bool) string {
	info, err := os.Lstat(path)
	if err != nil {
		return reason("unreadable", path)
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return reason("symlink", path)
	case dir && !info.IsDir(), !dir && !info.Mode().IsRegular():
		return reason("not_regular", path)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != rule.UID {
		return reason("not_root", path)
	}
	if info.Mode().Perm()&0o020 != 0 {
		return reason("group_writable", path)
	}
	if info.Mode().Perm()&0o002 != 0 {
		return reason("other_writable", path)
	}
	return ""
}

// parse reads one file's checks and actions.
func parse(path string) ([]Check, []Action, string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, reason("unreadable", path)
	}
	var doc fileDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) { // an empty file defines nothing
		return nil, nil, reason("syntax", firstLine(err.Error()))
	}
	var checks []Check
	for name, c := range doc.Checks {
		if !namePattern.MatchString(name) {
			return nil, nil, reason("bad_name", name)
		}
		if strings.TrimSpace(c.Run) == "" {
			return nil, nil, reason("no_run", name)
		}
		every, err := time.ParseDuration(c.Every)
		if err != nil || every < minEvery || every > maxEvery {
			return nil, nil, reason("bad_every", name)
		}
		timeout := every
		if c.Timeout != "" {
			if timeout, err = time.ParseDuration(c.Timeout); err != nil || timeout < time.Second || timeout > every {
				return nil, nil, reason("bad_check_timeout", name)
			}
		}
		checks = append(checks, Check{Name: name, Run: c.Run, Every: every.Truncate(time.Second), Timeout: timeout.Truncate(time.Second), File: path})
	}
	var actions []Action
	for name, a := range doc.Actions {
		if !namePattern.MatchString(name) {
			return nil, nil, reason("bad_name", name)
		}
		if strings.TrimSpace(a.Run) == "" {
			return nil, nil, reason("no_run", name)
		}
		timeout := defaultTimeout
		if a.Timeout != "" {
			if timeout, err = time.ParseDuration(a.Timeout); err != nil || timeout < time.Second || timeout > maxTimeout {
				return nil, nil, reason("bad_action_timeout", name)
			}
		}
		actions = append(actions, Action{Name: name, Run: a.Run, Timeout: timeout.Truncate(time.Second), File: path})
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].Name < checks[j].Name })
	sort.Slice(actions, func(i, j int) bool { return actions[i].Name < actions[j].Name })
	return checks, actions, ""
}

// duplicates reports a name an earlier file already defines: the later file is ignored.
func duplicates(set Set, checks []Check, actions []Action) string {
	for _, c := range checks {
		if prev, ok := set.Checks[c.Name]; ok {
			return reason("duplicate", c.Name, prev.File)
		}
	}
	for _, a := range actions {
		if prev, ok := set.Actions[a.Name]; ok {
			return reason("duplicate", a.Name, prev.File)
		}
	}
	return ""
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
