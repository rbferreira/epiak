// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package study prepares a night of Epibot's learning mode (spec 115, ADR-0024): the material, built
// here from what Epiak measured and what a person wrote and never from text that came from outside,
// split in groups of subjects that fit one request; and the clock that says when a night is due.
package study

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/notebook"
)

// Limits of the material.
const (
	Window   = 90 * 24 * time.Hour // the incidents studied
	nameMax  = 120                 // runes of a name
	entryMax = 600                 // runes of a knowledge entry, title and fields together
)

type host struct {
	id        int64
	name      string
	labels    map[string]string
	dependsOn []string
	disabled  bool
	onDemand  bool
	pkg       string
	hostCheck int64
	updated   time.Time
}

type check struct {
	id, host  int64
	name, typ string
	intervalS int
	severity  string
	enabled   bool
	created   time.Time
	updated   time.Time
}

type incident struct {
	id                          int64
	root, rootName              string
	severity, state, resolution string
	opened, resolved            time.Time // resolved zero while open
	takenBy                     string
	mergedInto                  int64
	subject                     string // the notebook's key: host:…, check:… or installation
	wide                        bool   // one of a wave
}

type entry struct {
	id                 int64
	typ, title         string
	fields             map[string]string
	confirmed, updated time.Time
	subjects           []string
}

// inventory is what is read for a night, once.
type inventory struct {
	hosts      []*host
	hostNamed  map[string]*host // by the name as kept
	cleanNamed map[string]*host // by the name as shown
	hostByID   map[int64]*host
	checks     []*check
	checkByID  map[int64]*check
	incidents  []*incident
	entries    []*entry
	notes      []notebook.Note
}

func load(ctx context.Context, d *db.DB, nb *notebook.Store, now time.Time) (*inventory, error) {
	in, err := machines(ctx, d)
	if err != nil {
		return nil, err
	}
	err = each(ctx, d, "incidents", func(r *sql.Rows) error {
		i := &incident{}
		var opened, resolved string
		if err := r.Scan(&i.id, &i.root, &i.rootName, &i.severity, &i.state, &opened, &resolved, &i.takenBy, &i.mergedInto, &i.resolution); err != nil {
			return err
		}
		if i.severity == "info" { // it only informs (a new image): nothing failed, so there is nothing to learn from it
			return nil
		}
		i.opened, _ = db.ParseTime(opened)
		i.resolved, _ = db.ParseTime(resolved)
		i.subject = in.subjectOf(i)
		in.incidents = append(in.incidents, i)
		return nil
	}, db.FormatTime(now.Add(-Window)))
	if err != nil {
		return nil, err
	}
	byID := map[int64]*entry{}
	err = each(ctx, d, "knowledge", func(r *sql.Rows) error {
		e := &entry{}
		var fields, confirmedAt, updated string
		if err := r.Scan(&e.id, &e.typ, &e.title, &fields, &confirmedAt, &updated); err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(fields), &e.fields)
		e.confirmed, _ = db.ParseTime(confirmedAt)
		e.updated, _ = db.ParseTime(updated)
		in.entries = append(in.entries, e)
		byID[e.id] = e
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = each(ctx, d, "subjects", func(r *sql.Rows) error {
		var id int64
		var s string
		if err := r.Scan(&id, &s); err != nil {
			return err
		}
		if e := byID[id]; e != nil {
			e.subjects = append(e.subjects, s)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	notes, err := nb.List(ctx, notebook.Filter{})
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		if n.State != notebook.Archived {
			in.notes = append(in.notes, n)
		}
	}
	return in, nil
}

// machines reads the hosts and the checks.
func machines(ctx context.Context, d *db.DB) (*inventory, error) {
	in := &inventory{hostNamed: map[string]*host{}, cleanNamed: map[string]*host{}, hostByID: map[int64]*host{}, checkByID: map[int64]*check{}}
	err := each(ctx, d, "hosts", func(r *sql.Rows) error {
		h := &host{}
		var labels, deps, updated string
		if err := r.Scan(&h.id, &h.name, &labels, &deps, &h.disabled, &h.onDemand, &h.pkg, &h.hostCheck, &updated); err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(labels), &h.labels)
		_ = json.Unmarshal([]byte(deps), &h.dependsOn)
		h.updated, _ = db.ParseTime(updated)
		in.hosts = append(in.hosts, h)
		in.hostNamed[h.name], in.cleanNamed[clean(h.name)], in.hostByID[h.id] = h, h, h
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = each(ctx, d, "checks", func(r *sql.Rows) error {
		c := &check{}
		var created, updated string
		if err := r.Scan(&c.id, &c.host, &c.name, &c.typ, &c.intervalS, &c.severity, &c.enabled, &created, &updated); err != nil {
			return err
		}
		c.created, _ = db.ParseTime(created)
		c.updated, _ = db.ParseTime(updated)
		in.checks = append(in.checks, c)
		in.checkByID[c.id] = c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return in, nil
}

// subjectOf is the notebook's subject of an incident: its host or its check, as they are now, or the
// installation for what has neither or is gone.
func (in *inventory) subjectOf(i *incident) string {
	kind, rest, _ := strings.Cut(i.root, ":")
	base, _, _ := strings.Cut(rest, "/")
	h := ""
	switch kind {
	case "host", "agent", "docker", "container":
		h = base
	case "check":
		if id, err := strconv.ParseInt(base, 10, 64); err == nil && in.checkByID[id] != nil {
			return "check:" + base
		}
	case "threshold":
		_, h, _ = crossed(i.rootName)
	}
	if in.hostNamed[h] != nil {
		return "host:" + clean(h)
	}
	return notebook.Installation
}

// crossed reads the name Epiak gives a threshold's incident: "@linux_container_oom_killed|docker1|db"
// for a package's, "name · host" for a rule a person wrote. It returns the threshold, its host and
// what on the host it is about.
func crossed(rootName string) (threshold, host, about string) {
	if code, ok := strings.CutPrefix(rootName, "@"); ok {
		parts := strings.SplitN(code, "|", 3)
		parts = append(parts, "", "")
		return parts[0], parts[1], parts[2]
	}
	parts := append(strings.SplitN(rootName, " · ", 3), "", "")
	return parts[0], parts[1], parts[2]
}

// unitOf is the unit a subject belongs to: a host with its checks, a check of no host, or the
// installation (labels too).
func (in *inventory) unitOf(subject string) string {
	kind, rest, _ := strings.Cut(subject, ":")
	switch kind {
	case "host":
		if in.cleanNamed[rest] != nil {
			return subject
		}
	case "check":
		id, _ := strconv.ParseInt(strings.SplitN(rest, "/", 2)[0], 10, 64)
		if c := in.checkByID[id]; c != nil {
			if h := in.hostByID[c.host]; h != nil {
				return "host:" + clean(h.name)
			}
			return "check:" + strconv.FormatInt(c.id, 10)
		}
	}
	return notebook.Installation
}

// subjects are every subject that exists: hosts, checks, the labels hosts carry, the installation.
func (in *inventory) subjects() []string {
	out := []string{notebook.Installation}
	for _, h := range in.hosts {
		out = append(out, "host:"+clean(h.name))
		for k, v := range h.labels {
			out = append(out, "label:"+clean(k)+"="+clean(v))
		}
	}
	for _, c := range in.checks {
		out = append(out, "check:"+strconv.FormatInt(c.id, 10))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// clean takes control characters and newlines out of a name and cuts it at nameMax runes.
func clean(s string) string {
	return cut(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s), nameMax)
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// words is a person's text with its line breaks made spaces and other control characters taken out.
func words(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}
