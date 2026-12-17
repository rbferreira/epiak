// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/notebook"
)

// Limits of a night's requests (FR-003).
const (
	MaxGroupBytes = 24 * 1024 // the JSON of one group
	MaxGroups     = 40        // the groups of one night
)

// Request is what a night studies: a general one all of it, a night what changed since the last
// night that ended.
type Request struct {
	Kind  string // KindNight or KindGeneral
	Since time.Time
	Now   time.Time
	Loc   *time.Location
}

// Group is the material of one request to the model, and what the notebook checks its answer by.
type Group struct {
	Subjects  []string // its units: hosts, checks of no host, the installation
	JSON      []byte
	Material  notebook.Material
	Incidents int
	LeftOut   int // its oldest incidents, left out to fit MaxGroupBytes
}

type hostOut struct {
	Subject   string            `json:"subject"`
	Name      string            `json:"name"`
	Labels    map[string]string `json:"labels,omitempty"`
	DependsOn []string          `json:"depends_on,omitempty"`
	Disabled  bool              `json:"disabled,omitempty"`
	OnDemand  bool              `json:"on_demand,omitempty"`
	Package   string            `json:"package,omitempty"`
	HostCheck string            `json:"host_check,omitempty"`
	Source    notebook.Source   `json:"source"`
}

type checkOut struct {
	Subject   string          `json:"subject"`
	Host      string          `json:"host,omitempty"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	IntervalS int             `json:"interval_s"`
	Severity  string          `json:"severity"`
	Enabled   bool            `json:"enabled"`
	Since     string          `json:"since"`
	Failed    [3]int          `json:"failed_7_30_90_days"`
	DownS     [3]int64        `json:"down_s_7_30_90_days"`
	Source    notebook.Source `json:"source"`
}

type incidentOut struct {
	Subject   string `json:"subject"`
	Object    string `json:"object,omitempty"`    // the key Epiak gave it, when it is not the subject
	Threshold string `json:"threshold,omitempty"` // the threshold it crossed, for one of a threshold
	About     string `json:"about,omitempty"`     // and what on the host: a container, a port, a disk
	Severity  string `json:"severity"`
	Opened    string `json:"opened"`
	Weekday   string `json:"weekday"`
	Hour      int    `json:"hour"`
	// Event says it is something that happened and not something that lasted: it has no end.
	Event     bool   `json:"event,omitempty"`
	Closed    string `json:"closed,omitempty"`
	DurationS int64  `json:"duration_s,omitempty"`
	// Wide says it was part of a wave: many hosts failing within minutes.
	Wide      bool            `json:"wide,omitempty"`
	TakenBy   string          `json:"taken_by,omitempty"`
	JoinedTo  int64           `json:"joined_to,omitempty"`
	ClosedHow string          `json:"closed_how,omitempty"`
	Source    notebook.Source `json:"source"`
}

type entryOut struct {
	Type     string            `json:"type"`
	Title    string            `json:"title"`
	Fields   map[string]string `json:"fields,omitempty"`
	Subjects []string          `json:"subjects"`
	Source   notebook.Source   `json:"source"`
}

type noteOut struct {
	ID        int64  `json:"id"`
	Subject   string `json:"subject"`
	Text      string `json:"text" i18n:"external"` // the notebook's, which passed its rules
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Seen      int    `json:"seen"`
	FirstSeen string `json:"first_seen,omitempty"`
	LastSeen  string `json:"last_seen,omitempty"`
	EveryS    int64  `json:"every_s,omitempty"`
}

type groupOut struct {
	Hosts     []hostOut     `json:"hosts"`
	Checks    []checkOut    `json:"checks"`
	Incidents []incidentOut `json:"incidents"`
	Repeats   []repeatOut   `json:"repeats"`
	Together  []pairOut     `json:"together"`
	Waves     []waveOut     `json:"waves,omitempty"`
	Knowledge []entryOut    `json:"knowledge"`
	Notes     []noteOut     `json:"notes"`
	LeftOut   int           `json:"incidents_left_out,omitempty"`
}

// unit is what belongs together: a host with its checks, a check of no host, or the installation.
type unit struct {
	key       string
	hosts     []*host
	checks    []*check
	incidents []*incident // listed, oldest first
	repeats   []repeatOut
	pairs     []pairOut
	waves     []waveOut
	entries   []*entry
	notes     []notebook.Note
	changed   bool
	cut       int
}

type builder struct {
	in       *inventory
	r        Request
	today    string
	subjects []string
	failed   map[int64][3]int
	down     map[int64][3]int64
}

// Build reads the installation once and returns the groups of a night, the ones with most incidents
// first, and how many groups were left out past MaxGroups.
func Build(ctx context.Context, d *db.DB, nb *notebook.Store, r Request) ([]Group, int, error) {
	in, err := load(ctx, d, nb, r.Now)
	if err != nil {
		return nil, 0, err
	}
	b := &builder{in: in, r: r, today: r.Now.In(r.Loc).Format(time.DateOnly), subjects: in.subjects()}
	b.stats()
	var groups []Group
	var cur []*unit
	for _, u := range b.units() {
		if r.Kind != KindGeneral && !u.changed {
			continue
		}
		if len(cur) > 0 {
			if g := b.group(append(slices.Clone(cur), u)); len(g.JSON) <= MaxGroupBytes {
				cur = append(cur, u)
				continue
			}
			groups = append(groups, b.group(cur))
		}
		cur = []*unit{u}
		if len(b.group(cur).JSON) > MaxGroupBytes {
			groups = append(groups, b.fit(u))
			cur = nil
		}
	}
	if len(cur) > 0 {
		groups = append(groups, b.group(cur))
	}
	slices.SortStableFunc(groups, func(a, c Group) int { return cmp.Compare(c.Incidents, a.Incidents) })
	if len(groups) > MaxGroups {
		return groups[:MaxGroups], len(groups) - MaxGroups, nil
	}
	return groups, 0, nil
}

// fit is a unit too large alone, its oldest incidents left out until it fits.
func (b *builder) fit(u *unit) Group {
	all := u.incidents
	k := sort.Search(len(all)+1, func(k int) bool {
		v := *u
		v.incidents, v.cut = all[k:], k
		return len(b.group([]*unit{&v}).JSON) <= MaxGroupBytes
	})
	k = min(k, len(all))
	v := *u
	v.incidents, v.cut = all[k:], k
	return b.group([]*unit{&v})
}

// units are in an order that puts what a host depends on right after it, so that packing keeps them
// in one group when they fit.
func (b *builder) units() []*unit {
	in := b.in
	m := map[string]*unit{}
	get := func(key string) *unit {
		if m[key] == nil {
			m[key] = &unit{key: key, changed: b.r.Kind == KindGeneral}
		}
		return m[key]
	}
	after := func(t time.Time) bool { return t.After(b.r.Since) }
	for _, h := range in.hosts {
		u := get("host:" + clean(h.name))
		u.hosts = append(u.hosts, h)
		u.changed = u.changed || after(h.updated)
	}
	for _, c := range in.checks {
		u := get(in.unitOf("check:" + itoa(c.id)))
		u.checks = append(u.checks, c)
		u.changed = u.changed || after(c.updated)
	}
	if w := in.waves(in.incidents, b.r.Loc); len(w) > 0 {
		get(notebook.Installation).waves = w
	}
	for _, i := range in.incidents {
		if i.resolved.IsZero() { // what goes on now is on Epiak's screens, and tomorrow a note of it would be wrong
			continue
		}
		u := get(in.unitOf(i.subject))
		if b.r.Kind == KindGeneral || after(i.opened) || after(i.resolved) {
			u.incidents = append(u.incidents, i)
			u.changed = true
		}
	}
	for _, rp := range repeats(in.incidents, b.r.Loc) {
		u := get(in.unitOf(rp.Subject))
		u.repeats = append(u.repeats, rp)
	}
	for _, p := range pairs(in.incidents, b.r.Loc) {
		p.Names = [2]string{in.nameOf(p.Subjects[0]), in.nameOf(p.Subjects[1])}
		for _, key := range slices.Compact([]string{in.unitOf(p.Subjects[0]), in.unitOf(p.Subjects[1])}) {
			get(key).pairs = append(get(key).pairs, p)
		}
	}
	for _, e := range in.entries {
		keys := []string{notebook.Installation}
		if len(e.subjects) > 0 {
			keys = nil
			for _, s := range e.subjects {
				keys = append(keys, in.unitOf(clean(s)))
			}
			slices.Sort(keys)
			keys = slices.Compact(keys)
		}
		for _, key := range keys {
			u := get(key)
			u.entries = append(u.entries, e)
			u.changed = u.changed || after(e.updated)
		}
	}
	for _, n := range in.notes {
		u := get(in.unitOf(n.Subject))
		u.notes = append(u.notes, n)
	}
	var order []*unit
	placed := map[string]bool{}
	var visit func(key string)
	visit = func(key string) {
		u := m[key]
		if u == nil || placed[key] {
			return
		}
		placed[key] = true
		order = append(order, u)
		for _, h := range u.hosts {
			for _, dep := range h.dependsOn {
				visit(in.unitOf(clean(dep)))
			}
		}
	}
	for _, h := range in.hosts {
		visit("host:" + clean(h.name))
	}
	for _, key := range slices.Sorted(maps.Keys(m)) {
		if key != notebook.Installation {
			visit(key)
		}
	}
	visit(notebook.Installation)
	return order
}

// stats counts, for each check, its failures and its time down over 7, 30 and 90 days.
func (b *builder) stats() {
	b.failed, b.down = map[int64][3]int{}, map[int64][3]int64{}
	for _, i := range b.in.incidents {
		rest, ok := strings.CutPrefix(i.subject, "check:")
		id, err := strconv.ParseInt(rest, 10, 64)
		if !ok || err != nil || i.resolution == "merged" {
			continue
		}
		f, d := b.failed[id], b.down[id]
		for x, days := range []int{7, 30, 90} {
			from := b.r.Now.AddDate(0, 0, -days)
			if i.opened.Before(from) {
				continue
			}
			f[x]++
			if i.root == i.subject { // a check down, not its micro-outages or a notice
				end := b.r.Now
				if !i.resolved.IsZero() {
					end = i.resolved
				}
				d[x] += int64(end.Sub(i.opened).Seconds())
			}
		}
		b.failed[id], b.down[id] = f, d
	}
}

// group renders units as one request.
func (b *builder) group(units []*unit) Group {
	loc := b.r.Loc
	var out groupOut
	var g Group
	seen := map[notebook.Source]bool{}
	cite := func(s notebook.Source) notebook.Source {
		if !seen[s] {
			seen[s] = true
			g.Material.Sources = append(g.Material.Sources, s)
		}
		return s
	}
	pairSeen, entrySeen := map[[2]string]bool{}, map[int64]bool{}
	for _, u := range units {
		g.Subjects = append(g.Subjects, u.key)
		g.LeftOut += u.cut
		g.Incidents += len(u.incidents)
		for _, h := range u.hosts {
			ho := hostOut{Subject: "host:" + clean(h.name), Name: clean(h.name), Disabled: h.disabled, OnDemand: h.onDemand, Package: clean(h.pkg),
				Source: cite(notebook.Source{Kind: "host", Ref: itoa(h.id), Day: b.today})}
			for k, v := range h.labels {
				if ho.Labels == nil {
					ho.Labels = map[string]string{}
				}
				ho.Labels[clean(k)] = clean(v)
			}
			for _, dep := range h.dependsOn {
				ho.DependsOn = append(ho.DependsOn, clean(dep))
			}
			if c := b.in.checkByID[h.hostCheck]; c != nil {
				ho.HostCheck = "check:" + itoa(c.id)
			}
			out.Hosts = append(out.Hosts, ho)
		}
		for _, c := range u.checks {
			co := checkOut{Subject: "check:" + itoa(c.id), Name: clean(c.name), Type: c.typ, IntervalS: c.intervalS, Severity: c.severity,
				Enabled: c.enabled, Since: c.created.In(loc).Format(time.DateOnly), Failed: b.failed[c.id], DownS: b.down[c.id],
				Source: cite(notebook.Source{Kind: "check", Ref: itoa(c.id), Day: b.today})}
			if h := b.in.hostByID[c.host]; h != nil {
				co.Host = "host:" + clean(h.name)
			}
			out.Checks = append(out.Checks, co)
		}
		for _, i := range u.incidents {
			out.Incidents = append(out.Incidents, b.incident(i, cite))
		}
		for _, rp := range u.repeats {
			for _, s := range rp.Sources {
				cite(s)
			}
			out.Repeats = append(out.Repeats, rp)
		}
		for _, p := range u.pairs {
			if !pairSeen[p.Subjects] {
				pairSeen[p.Subjects] = true
				for _, s := range p.Sources {
					cite(s)
				}
				out.Together = append(out.Together, p)
			}
		}
		for _, wv := range u.waves {
			for _, s := range wv.Sources {
				cite(s)
			}
			out.Waves = append(out.Waves, wv)
		}
		for _, e := range u.entries {
			if !entrySeen[e.id] {
				entrySeen[e.id] = true
				out.Knowledge = append(out.Knowledge, b.entry(e, cite))
			}
		}
		for _, n := range u.notes {
			out.Notes = append(out.Notes, noteOut{ID: n.ID, Subject: n.Subject, Text: n.Text, Kind: n.Kind, State: n.State, Seen: n.Seen,
				FirstSeen: n.FirstSeen, LastSeen: n.LastSeen, EveryS: n.EveryS})
		}
	}
	out.LeftOut = g.LeftOut
	g.JSON, _ = json.Marshal(out)
	g.Material.Subjects = b.subjects
	return g
}

func (b *builder) incident(i *incident, cite func(notebook.Source) notebook.Source) incidentOut {
	loc := b.r.Loc
	o := i.opened.In(loc)
	io := incidentOut{Subject: i.subject, Severity: i.severity, Opened: o.Format("2006-01-02 15:04"), Weekday: weekday(o.Weekday()),
		Hour: o.Hour(), TakenBy: clean(i.takenBy), JoinedTo: i.mergedInto, Wide: i.wide, Source: cite(source(i, loc))}
	if strings.HasPrefix(i.root, "threshold:") { // its key is a number and a hash, which say nothing
		threshold, _, about := crossed(i.rootName)
		io.Threshold, io.About = clean(threshold), clean(about)
	} else if obj := clean(i.root); obj != i.subject {
		io.Object = obj
	}
	if i.resolution == "noted" { // Epiak closes it after a time of its own, which says nothing
		io.Event = true
		return io
	}
	io.ClosedHow = endings[i.resolution]
	io.Closed = i.resolved.In(loc).Format("2006-01-02 15:04")
	io.DurationS = int64(i.resolved.Sub(i.opened).Seconds())
	return io
}

// entry is a confirmed entry, its title and fields together cut at entryMax runes.
func (b *builder) entry(e *entry, cite func(notebook.Source) notebook.Source) entryOut {
	left := entryMax
	take := func(s string) string {
		s = cut(words(s), left)
		left -= len([]rune(s))
		return s
	}
	on := e.confirmed
	if on.IsZero() {
		on = e.updated
	}
	eo := entryOut{Type: e.typ, Title: take(e.title), Subjects: []string{},
		Source: cite(notebook.Source{Kind: "knowledge", Ref: itoa(e.id), Day: on.In(b.r.Loc).Format(time.DateOnly)})}
	for _, k := range slices.Sorted(maps.Keys(e.fields)) {
		if v := take(e.fields[k]); v != "" {
			if eo.Fields == nil {
				eo.Fields = map[string]string{}
			}
			eo.Fields[clean(k)] = v
		}
	}
	for _, s := range e.subjects {
		eo.Subjects = append(eo.Subjects, clean(s))
	}
	return eo
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
