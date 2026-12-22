// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/locales"
)

func newDrafter(t *testing.T) (*Drafter, *Store) {
	t.Helper()
	s, _ := newStore(t)
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	// The migration starts the cursor at the real upgrade time; tests replay from the beginning.
	exec(t, s, `UPDATE knowledge_cursor SET resolved_at = '2000-01-01T00:00:00.000000000Z', incident_id = 0`)
	threshold := 5 * time.Minute
	d := &Drafter{Store: s, Catalog: cat, Graph: lab, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Threshold: func(context.Context) (time.Duration, error) { return threshold, nil }}
	return d, s
}

func exec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q, args...); return err }); err != nil {
		t.Fatal(err)
	}
}

var t0 = time.Date(2026, 10, 24, 3, 0, 0, 0, time.UTC)

// incRow is a resolved incident row.
type incRow struct {
	id                    int64
	root, name, reason    string
	opened                time.Time
	down                  time.Duration
	maintenance, notified bool
	ackBy                 string
	ackAfter              time.Duration
	resolution            string
}

func put(t *testing.T, s *Store, inc incRow) {
	t.Helper()
	if inc.resolution == "" {
		inc.resolution = "recovered"
	}
	if inc.reason == "" {
		inc.reason = "no reply to ping"
	}
	var ackBy, ackAt any
	if inc.ackBy != "" {
		ackBy, ackAt = inc.ackBy, db.FormatTime(inc.opened.Add(inc.ackAfter))
	}
	exec(t, s, `INSERT INTO incidents (id, root, root_name, severity, state, reason, maintenance, notified, acknowledged_by,
		acknowledged_at, opened_at, resolved_at, resolution) VALUES (?, ?, ?, 'high', 'resolved', ?, ?, ?, ?, ?, ?, ?, ?)`,
		inc.id, inc.root, inc.name, inc.reason, inc.maintenance, inc.notified, ackBy, ackAt,
		db.FormatTime(inc.opened), db.FormatTime(inc.opened.Add(inc.down)), inc.resolution)
}

func drafts(t *testing.T, s *Store) []Entry {
	t.Helper()
	list, _, err := s.List(ctx, Filter{Status: Draft, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// TestDraftFilter is ADR-0015's confirmation: no draft for micro-outages, maintenance, merged,
// removed, no data or short unattended incidents; a draft otherwise. No AI is involved.
func TestDraftFilter(t *testing.T) {
	d, s := newDrafter(t)
	at := t0
	next := func() time.Time { at = at.Add(time.Hour); return at }
	long, short := 10*time.Minute, 2*time.Minute
	cases := []struct {
		inc   incRow
		draft bool
	}{
		{incRow{root: "check:1/blips", down: long, notified: true}, false},
		{incRow{root: "host:m", maintenance: true, down: long}, false},
		{incRow{root: "host:merged", down: long, resolution: "merged"}, false},
		{incRow{root: "host:removed", down: long, resolution: "removed"}, false},
		{incRow{root: "host:nodata", down: long, resolution: "no_data"}, false},
		{incRow{root: "host:short", down: short, notified: true}, false},
		{incRow{root: "host:short-taken", down: short, notified: true, ackBy: "alex", ackAfter: time.Minute}, true},
		{incRow{root: "host:web-01", name: "web-01", down: short, notified: true}, true}, // an action ran (below)
		{incRow{root: "host:long", down: long, notified: true}, true},
		{incRow{root: "host:maint-notified", maintenance: true, notified: true, down: long}, true},
	}
	var want []string
	for i, c := range cases {
		c.inc.id, c.inc.opened = int64(i+1), next()
		if c.inc.name == "" {
			c.inc.name = strings.TrimPrefix(c.inc.root, "host:")
		}
		put(t, s, c.inc)
		if c.inc.root == "host:web-01" {
			exec(t, s, `INSERT INTO action_runs (host, action, requested_by, requested_at, finished_at, state)
				VALUES ('web-01', 'restart-nginx', 'alex', ?, ?, 'done')`, db.FormatTime(c.inc.opened.Add(time.Minute)),
				db.FormatTime(c.inc.opened.Add(90*time.Second)))
		}
		if c.draft {
			want = append(want, c.inc.root)
		}
	}
	n, err := d.Step(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range drafts(t, s) {
		got = append(got, e.Subjects[0])
		if e.Origin != ByMechanical || e.CreatedBy != DrafterName || e.Type != Resolution {
			t.Errorf("draft %+v", e)
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") || n != len(want) {
		t.Errorf("drafts for %v (%d), want %v", got, n, want)
	}

	// Threshold 0: every qualifying incident writes a draft, whatever its length.
	d.Threshold = func(context.Context) (time.Duration, error) { return 0, nil }
	put(t, s, incRow{id: 50, root: "host:tiny", name: "tiny", opened: next(), down: 30 * time.Second, notified: true})
	if n, _ := d.Step(ctx); n != 1 {
		t.Errorf("threshold 0 wrote %d", n)
	}
}

func TestDraftContent(t *testing.T) {
	d, s := newDrafter(t)
	put(t, s, incRow{id: 1, root: "check:12", name: "web-01/nginx", reason: "connection refused", opened: t0, down: 26 * time.Minute,
		notified: true, ackBy: "alex", ackAfter: 3 * time.Minute})
	exec(t, s, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (1, 'host:app-01', 'app-01', ?)`, db.FormatTime(t0))
	// Finished 3 minutes before the recovery: proposed as the fix.
	exec(t, s, `INSERT INTO action_runs (host, action, requested_by, requested_at, finished_at, state)
		VALUES ('web-01', 'restart-nginx', 'alex', ?, ?, 'done')`, db.FormatTime(t0.Add(22*time.Minute)), db.FormatTime(t0.Add(23*time.Minute)))
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	ds := drafts(t, s)
	if len(ds) != 1 {
		t.Fatalf("%d drafts", len(ds))
	}
	e, _ := s.Get(ctx, ds[0].ID)
	for _, want := range []string{"#1 opened 2026-10-24 03:00 UTC, down for 26 min", "impacted: app-01", "taken by alex at 03:03",
		"restart-nginx on web-01: done (03:22)", "recovered at 03:26"} {
		if !strings.Contains(e.Body, want) {
			t.Errorf("body lacks %q:\n%s", want, e.Body)
		}
	}
	if e.Title != "web-01/nginx: connection refused" || e.Fields["symptom"] != "connection refused" ||
		e.Fields["fix"] != "Ran restart-nginx on web-01." {
		t.Errorf("draft %q %v", e.Title, e.Fields)
	}
}

func TestDraftGrouping(t *testing.T) {
	d, s := newDrafter(t)
	put(t, s, incRow{id: 1, root: "host:nas", name: "nas", opened: t0, down: time.Hour, notified: true})
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	put(t, s, incRow{id: 2, root: "host:nas", name: "nas", opened: t0.Add(5 * time.Hour), down: time.Hour, notified: true})
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	ds := drafts(t, s)
	if len(ds) != 1 {
		t.Fatalf("%d drafts, want one per object", len(ds))
	}
	e, _ := s.Get(ctx, ds[0].ID)
	if len(e.Incidents) != 2 || strings.Count(e.Body, "\n") != 1 || e.UpdatedBy != nil {
		t.Errorf("grouped draft: %v\n%s", e.Incidents, e.Body)
	}

	// A person edits it; the next incident adds a line and keeps what they typed.
	in := Input{Type: Resolution, Title: "NAS NIC hangs", Body: e.Body + "\nNIC firmware 1.2 is suspect.", Subjects: e.Subjects,
		Incidents: e.Incidents, Fields: map[string]string{"symptom": "no reply to ping", "cause": "NIC firmware"}, Version: e.Version}
	if _, err := s.Update(ctx, alex, e.ID, in); err != nil {
		t.Fatal(err)
	}
	put(t, s, incRow{id: 3, root: "host:nas", name: "nas", opened: t0.Add(10 * time.Hour), down: time.Hour, notified: true})
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	e, _ = s.Get(ctx, e.ID)
	if e.Title != "NAS NIC hangs" || e.Fields["cause"] != "NIC firmware" || !strings.Contains(e.Body, "suspect") ||
		!strings.Contains(e.Body, "#3 opened") || len(e.Incidents) != 3 {
		t.Errorf("person's edit lost: %q %v\n%s", e.Title, e.Fields, e.Body)
	}

	// Replaying the cursor changes nothing.
	exec(t, s, `UPDATE knowledge_cursor SET resolved_at = '2000-01-01T00:00:00.000000000Z', incident_id = 0`)
	before := e.Version
	if n, err := d.Step(ctx); err != nil || n != 0 {
		t.Errorf("replay wrote %d, %v", n, err)
	}
	if e, _ = s.Get(ctx, e.ID); e.Version != before {
		t.Errorf("replay changed the draft: version %d → %d", before, e.Version)
	}

	// Once confirmed, the next incident starts a new draft.
	in = Input{Type: Resolution, Title: e.Title, Body: e.Body, Subjects: e.Subjects, Incidents: e.Incidents,
		Fields: map[string]string{"symptom": "no reply to ping", "fix": "reboot the NIC"}, Version: e.Version}
	if _, err := s.Confirm(ctx, alex, e.ID, in); err != nil {
		t.Fatal(err)
	}
	put(t, s, incRow{id: 4, root: "host:nas", name: "nas", opened: t0.Add(20 * time.Hour), down: time.Hour, notified: true})
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if ds := drafts(t, s); len(ds) != 1 || ds[0].ID == e.ID {
		t.Errorf("after confirming: %+v", ds)
	}
}

// A check that flaps, never confirmed or discarded, keeps a body of its latest incidents, not of the
// first ones the body has room for; every incident stays linked to it.
func TestDraftBodyKeepsTheLatest(t *testing.T) {
	d, s := newDrafter(t)
	for i := range maxIncidents + 5 {
		put(t, s, incRow{id: int64(i + 1), root: "host:nas", name: "nas", opened: t0.Add(time.Duration(i) * 5 * time.Hour), down: time.Hour, notified: true})
	}
	for range 10 {
		if n, err := d.Step(ctx); err != nil || n == 0 {
			break
		}
	}
	ds := drafts(t, s)
	if len(ds) != 1 {
		t.Fatalf("%d drafts", len(ds))
	}
	e, _ := s.Get(ctx, ds[0].ID)
	if len(e.Incidents) != maxIncidents+5 || strings.Count(e.Body, "\n") != maxIncidents-1 ||
		!strings.Contains(e.Body, fmt.Sprintf("#%d opened", maxIncidents+5)) || strings.Contains(e.Body, "#5 opened") {
		t.Errorf("%d incidents linked, %d lines, latest %v, fifth %v", len(e.Incidents), strings.Count(e.Body, "\n")+1,
			strings.Contains(e.Body, fmt.Sprintf("#%d opened", maxIncidents+5)), strings.Contains(e.Body, "#5 opened"))
	}
}

const codedName = "@linux_filesystem_used|pve2|/mnt/grid-node02-data"

// A threshold's object has a coded name; a draft written from its incident words it, in the
// installation's language, and never copies the code.
func TestDraftWordsCodedNames(t *testing.T) {
	d, s := newDrafter(t)
	d.Name = (&notify.Renderer{Catalog: d.Catalog}).Name
	put(t, s, incRow{id: 1, root: "check:12", name: codedName, reason: "connection refused", opened: t0, down: 26 * time.Minute,
		notified: true, ackBy: "alex", ackAfter: 3 * time.Minute})
	exec(t, s, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (1, 'host:app-01', ?, ?)`, "@linux_swap_used|app-01", db.FormatTime(t0))
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	e, _ := s.Get(ctx, drafts(t, s)[0].ID)
	if want := "The disk /mnt/grid-node02-data of the host pve2 is almost full: connection refused"; e.Title != want {
		t.Errorf("title %q, want %q", e.Title, want)
	}
	if strings.Contains(e.Title+e.Body, "@") || !strings.Contains(e.Body, "The host app-01 is using a lot of swap") {
		t.Errorf("a code is left: %q / %q", e.Title, e.Body)
	}
}

// Drafts written before names were worded are rewritten at start, once; a confirmed entry is left
// as its people wrote it.
func TestWordTitles(t *testing.T) {
	d, s := newDrafter(t)
	put(t, s, incRow{id: 1, root: "check:12", name: codedName, reason: "connection refused", opened: t0, down: 26 * time.Minute,
		notified: true, ackBy: "alex", ackAfter: 3 * time.Minute})
	if _, err := d.Step(ctx); err != nil { // the old drafter: no Name, the code copied raw
		t.Fatal(err)
	}
	ai, err := s.CreateByAI(ctx, "m", Input{Type: Postmortem, Title: "Incident #1: " + codedName, Fields: map[string]string{"summary": "x"},
		Subjects: []string{"check:12"}, Incidents: []int64{1}})
	if err != nil {
		t.Fatal(err)
	}
	conf, err := s.Create(ctx, alex, Input{Type: Note, Title: "mine " + codedName, Subjects: []string{"check:12"}, Incidents: []int64{1}})
	if err != nil {
		t.Fatal(err)
	}
	before := drafts(t, s)
	if len(before) != 2 || !strings.Contains(before[0].Title+before[1].Title, "@linux") {
		t.Fatalf("setup: %+v", before)
	}
	d.Name = (&notify.Renderer{Catalog: d.Catalog}).Name
	n, err := d.WordTitles(ctx)
	if err != nil || n != 2 {
		t.Fatalf("reworded %d, %v", n, err)
	}
	for _, e := range drafts(t, s) {
		if strings.Contains(e.Title, "@") || !strings.Contains(e.Title, "The disk /mnt/grid-node02-data of the host pve2 is almost full") {
			t.Errorf("title %q", e.Title)
		}
	}
	got, _ := s.Get(ctx, ai.ID)
	if got.Title != "Incident #1: The disk /mnt/grid-node02-data of the host pve2 is almost full" || got.Version != ai.Version+1 {
		t.Errorf("AI draft %q v%d", got.Title, got.Version)
	}
	if c, _ := s.Get(ctx, conf.ID); c.Title != "mine "+codedName {
		t.Errorf("confirmed entry changed: %q", c.Title)
	}
	if n, err := d.WordTitles(ctx); err != nil || n != 0 {
		t.Errorf("second run reworded %d, %v", n, err)
	}
}

// TestDraftSaysTheFixHeld (spec 090, FR-020, SC-005): the draft of an incident whose watched fix
// held says so, with what the person did, which becomes its fix; a draft written before the watch
// held is written again, and one a person edited gets a line.
func TestDraftSaysTheFixHeld(t *testing.T) {
	d, s := newDrafter(t)
	held := map[int64]bool{}
	d.Held = func(_ context.Context, lang string, id int64) (string, string) {
		if !held[id] {
			return "", ""
		}
		return "the fix held: disk under 83% (15 min)", "cleared old snapshots"
	}
	put(t, s, incRow{id: 1, root: "host:web-01", name: "web-01", opened: t0, down: 20 * time.Minute, notified: true, ackBy: "ana"})
	if _, err := d.Step(ctx); err != nil {
		t.Fatal(err)
	}
	list := drafts(t, s)
	if len(list) != 1 || strings.Contains(list[0].Body, "the fix held") || list[0].Fields["fix"] != "" {
		t.Fatalf("before the watch held: %+v", list)
	}
	held[1] = true
	if err := d.Refresh(ctx, 1); err != nil {
		t.Fatal(err)
	}
	e := drafts(t, s)[0]
	if !strings.Contains(e.Body, "the fix held: disk under 83% (15 min)") || !strings.Contains(e.Body, "done: cleared old snapshots") ||
		e.Fields["fix"] != "cleared old snapshots" {
		t.Fatalf("after: %q %v", e.Body, e.Fields)
	}
	// Edited by a person: a line is added, nothing they typed is rewritten.
	exec(t, s, `UPDATE knowledge_entries SET body = 'my own words', updated_by = 'alex' WHERE id = ?`, e.ID)
	if err := d.Refresh(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if e := drafts(t, s)[0]; !strings.HasPrefix(e.Body, "my own words\n- #1 · the fix held") {
		t.Errorf("edited: %q", e.Body)
	}
	if err := d.Refresh(ctx, 99); err != nil {
		t.Errorf("an incident without a draft: %v", err)
	}
}

// An incident written late, with a resolution time before one already drafted, is drafted too: the
// cursor is an event time (#562).
func TestDrafterTakesAnIncidentWrittenLate(t *testing.T) {
	d, s := newDrafter(t)
	put(t, s, incRow{id: 1, root: "host:nas", name: "nas", opened: t0, down: time.Hour, notified: true})
	if n, err := d.Step(ctx); err != nil || n != 1 {
		t.Fatalf("first: %d %v", n, err)
	}
	// A buffered result: it resolved at 03:30, and is written after the cursor went on to 04:00.
	put(t, s, incRow{id: 2, root: "host:web", name: "web", opened: t0, down: 30 * time.Minute, notified: true})
	if n, err := d.Step(ctx); err != nil || n != 1 {
		t.Fatalf("late: %d %v", n, err)
	}
	if n, err := d.Step(ctx); err != nil || n != 0 || len(drafts(t, s)) != 2 {
		t.Errorf("again: %d %v %d drafts", n, err, len(drafts(t, s)))
	}
	// And the cursor did not go back: one far behind the window stays undrafted.
	put(t, s, incRow{id: 3, root: "host:old", name: "old", opened: t0.Add(-10 * time.Hour), down: time.Hour, notified: true})
	if n, err := d.Step(ctx); err != nil || n != 0 {
		t.Errorf("beyond the window: %d %v", n, err)
	}
}
