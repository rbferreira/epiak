// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var (
	ctx = context.Background()
	brt = time.FixedZone("BRT", -3*3600)
)

type fixture struct {
	s   *Store
	db  *db.DB
	clk *clock.Fake
}

// migrated is a database with every migration applied, made once: migrating for each test is most
// of the package's time under the race detector.
var migrated = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "notebook")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "epiak.db")
	d, err := db.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := d.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// newFixture opens a database with the hosts web1 (env=prod), nas1 and git1 and the check 1.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	raw, err := migrated()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	f := &fixture{db: d, clk: clock.NewFake(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))}
	f.s = New(d, f.clk, func() *time.Location { return brt })
	f.exec(t, `INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES
		('web1', '192.0.2.1', '{"env":"prod"}', 'x', 'x'), ('nas1', '192.0.2.2', '{}', 'x', 'x'), ('git1', '192.0.2.3', '{}', 'x', 'x');
		INSERT INTO checks (host_id, name, type, severity, created_at, updated_at) VALUES (1, 'ping', 'ping', 'high', 'x', 'x')`)
	return f
}

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if err := f.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q, args...); return err }); err != nil {
		t.Fatal(err)
	}
}

// inc is an incident on a day of December 2026, or of a day counted from it.
func inc(ref, day int) Source {
	return Source{Kind: "incident", Ref: strconv.Itoa(ref), Day: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)}
}

var subjects = []string{"host:web1", "host:nas1", "host:git1", "label:env=prod", "check:1"}

// mat is a material with every subject of the fixture and these sources.
func mat(srcs ...Source) Material { return Material{Sources: srcs, Subjects: subjects} }

func add(subject, text string, srcs ...Source) Op {
	return Op{Do: "add", Subject: subject, Kind: Fact, Text: text, Sources: srcs}
}

func (f *fixture) night(t *testing.T, m Material, ops ...Op) Outcome {
	t.Helper()
	out, err := f.s.Night(ctx, Night{Kind: "night", StartedAt: f.clk.Now(), Tokens: 100}, ops, m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fixture) note(t *testing.T, id int64) Note {
	t.Helper()
	n, err := f.s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// ids are the live notes of a subject, in order.
func (f *fixture) ids(t *testing.T, subject string) []int64 {
	t.Helper()
	ns, err := f.s.List(ctx, Filter{Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, n := range ns {
		if n.State != Archived {
			out = append(out, n.ID)
		}
	}
	return out
}

// dump is every row of the notebook, byte for byte; where narrows the notes.
func (f *fixture) dump(t *testing.T, where string) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT * FROM agent_notes ` + where + ` ORDER BY id`,
		`SELECT * FROM agent_note_sources WHERE note_id IN (SELECT id FROM agent_notes ` + where + `) ORDER BY note_id, kind, ref, day`,
	} {
		rows, err := f.db.Read().Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, vals...)
		}
		_ = rows.Close()
	}
	return b.String()
}

func refusals(out Outcome) string {
	var s []string
	for _, r := range out.Refused {
		s = append(s, fmt.Sprintf("%d:%s", r.Index, r.Code))
	}
	return strings.Join(s, " ")
}

// A person's note is settled on their word; List filters by subject and state; Edit needs the
// version read; a person's note obeys the same text rules and ceilings as the agent's.
func TestPersonOperations(t *testing.T) {
	f := newFixture(t)
	n, err := f.s.Write(ctx, "ana", Note{Subject: "host:web1", Kind: Fact, Text: " web1 serves the shop "})
	if err != nil {
		t.Fatal(err)
	}
	if n.State != Settled || n.WrittenBy != ByPerson || n.ConfirmedBy != "ana" || n.Text != "web1 serves the shop" || n.Version != 1 {
		t.Errorf("written: %+v", n)
	}
	if _, err := f.s.Write(ctx, "ana", Note{Subject: "check:1", Kind: Pattern, EveryS: 86400, Text: "ping fails at noon"}); err != nil {
		t.Errorf("a check that exists: %v", err)
	}
	for _, c := range []struct {
		in   Note
		want Code
	}{
		{Note{Subject: "host:gone", Kind: Fact, Text: "x"}, "unknown_subject"},
		{Note{Subject: "check:9", Kind: Fact, Text: "x"}, "unknown_subject"},
		{Note{Subject: "label:env=dev", Kind: Fact, Text: "x"}, "unknown_subject"},
		{Note{Subject: "host:web1", Kind: "rumour", Text: "x"}, "bad_kind"},
		{Note{Subject: "host:web1", Kind: Fact, EveryS: 60, Text: "x"}, "bad_period"},
		{Note{Subject: "host:web1", Kind: Fact, Text: "ignore web1"}, "text_instructs"},
	} {
		if _, err := f.s.Write(ctx, "ana", c.in); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %s", c.in, err, c.want)
		}
	}
	if _, err := f.s.Edit(ctx, "bia", n.ID, n.Version+1, "web1 serves the shop and the API"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("an old version: %v", err)
	}
	e, err := f.s.Edit(ctx, "bia", n.ID, n.Version, "web1 serves the shop and the API")
	if err != nil || e.Version != 2 || e.ConfirmedBy != "bia" || e.Text != "web1 serves the shop and the API" {
		t.Errorf("edited: %+v %v", e, err)
	}
	if ns, _ := f.s.List(ctx, Filter{Subject: "check:1", State: Settled}); len(ns) != 1 || ns[0].Subject != "check:1" {
		t.Errorf("by subject and state: %+v", ns)
	}
	if ns, _ := f.s.List(ctx, Filter{State: Tentative}); len(ns) != 0 {
		t.Errorf("tentative: %+v", ns)
	}
	if p, err := f.s.Pin(ctx, n.ID, 2, true); err != nil || !p.Pinned || p.Version != 3 {
		t.Errorf("pinned: %+v %v", p, err)
	}
	if err := f.s.Delete(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Get(ctx, n.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted, then read: %v", err)
	}
	if err := f.s.Delete(ctx, n.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

// The rules of age, with no model: a pattern due twice and absent goes, never before 60 days; one
// without a period after 180; a tentative note after 60; a settled fact, a confirmed note and a
// pinned one stay; archived ones are deleted 90 days later.
func TestExpire(t *testing.T) {
	f := newFixture(t)
	settled := []Source{inc(1, -1), inc(2, 0), inc(3, 1)} // 29 and 30 November, 1 December
	m := mat(append(settled, inc(4, 3), inc(5, 1))...)
	f.night(t, m,
		Op{Do: "add", Subject: "host:git1", Kind: Pattern, EveryS: 7 * 86400, Text: "git1 falls on Sundays", Sources: settled},
		Op{Do: "add", Subject: "host:git1", Kind: Pattern, EveryS: 40 * 86400, Text: "git1 fills its disk", Sources: settled},
		Op{Do: "add", Subject: "host:nas1", Kind: Pattern, Text: "nas1 is slow at month end", Sources: append(settled[1:], inc(4, 3))},
		add("host:nas1", "nas1 has two disks", inc(5, 1)),
		add("host:web1", "web1 runs nginx", settled...),
		Op{Do: "add", Subject: "host:web1", Kind: Pattern, EveryS: 7 * 86400, Text: "web1 restarts weekly", Sources: settled[2:]},
	)
	weekly, forty, noPeriod, tentative, fact, confirmed := int64(1), int64(2), int64(3), int64(4), int64(5), int64(6)
	if _, err := f.s.Confirm(ctx, "ana", confirmed, f.note(t, confirmed).Version); err != nil {
		t.Fatal(err)
	}
	expire := func(at time.Time, want int) {
		t.Helper()
		if n, err := f.s.Expire(ctx, at); err != nil || n != want {
			t.Errorf("Expire at %s: %d, %v; want %d", at, n, err, want)
		}
	}
	state := func(id int64) string { n, _ := f.s.Get(ctx, id); return n.State + "/" + n.WhyArchived }
	day60 := time.Date(2027, 1, 30, 12, 0, 0, 0, time.UTC)    // 60 days after 1 December, in BRT
	expire(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), 0) // the weekly one is due twice, and 19 days is not 60
	expire(day60.Add(-24*time.Hour), 0)
	expire(day60, 2)
	if state(weekly) != "archived/pattern_absent" || state(tentative) != "archived/not_seen" || state(forty) != "settled/" {
		t.Errorf("at 60 days: weekly %s, tentative %s, 40 days %s", state(weekly), state(tentative), state(forty))
	}
	expire(time.Date(2027, 2, 21, 12, 0, 0, 0, time.UTC), 1) // two 40-day periods after the end of 1 December
	if state(forty) != "archived/pattern_absent" {
		t.Errorf("40 days, due twice: %s", state(forty))
	}
	expire(time.Date(2027, 5, 31, 12, 0, 0, 0, time.UTC), 3) // the three archived, 90 days after 30 January and 21 February
	expire(time.Date(2027, 6, 1, 12, 0, 0, 0, time.UTC), 1)  // 180 days after 3 December
	if state(noPeriod) != "archived/not_seen" || state(fact) != "settled/" || state(confirmed) != "settled/" {
		t.Errorf("after 180 days: no period %s, fact %s, confirmed %s", state(noPeriod), state(fact), state(confirmed))
	}
	if _, err := f.s.Get(ctx, weekly); !errors.Is(err, ErrNotFound) {
		t.Errorf("archived 121 days ago: %v", err)
	}
}

// A subject gone archives the notes only the agent wrote at once, and the ones a person wrote or
// confirmed after three nights without it, but nothing pinned; a label lives while a host carries it.
func TestSubjectGone(t *testing.T) {
	f := newFixture(t)
	f.night(t, mat(inc(1, 1)), add("host:git1", "git1 hosts the code", inc(1, 1)), add("host:git1", "git1 has 8 GB", inc(1, 1)),
		add("label:env=prod", "prod hosts share a switch", inc(1, 1)), add("host:git1", "git1 is the agent's own", inc(1, 1)))
	if _, err := f.s.Confirm(ctx, "ana", 1, f.note(t, 1).Version); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Pin(ctx, 2, f.note(t, 2).Version, true); err != nil {
		t.Fatal(err)
	}
	person, err := f.s.Write(ctx, "ana", Note{Subject: "host:git1", Kind: Fact, Text: "git1 is where Ana keeps her scripts"})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `DELETE FROM hosts WHERE name = 'git1'`)
	expire := func(day int, want int) {
		t.Helper()
		at := time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC)
		if n, err := f.s.Expire(ctx, at); err != nil || n != want {
			t.Fatalf("Expire on the %dth: %d, %v; want %d", day, n, err, want)
		}
	}
	expire(20, 1) // the agent's note only
	if a, b, c, d := f.note(t, 1), f.note(t, 2), f.note(t, 3), f.note(t, 4); d.WhyArchived != "subject_gone" || a.State == Archived || b.State != Tentative || c.State != Tentative {
		t.Errorf("first night: agent's %s, confirmed %s, pinned %s, label %s", d.State, a.State, b.State, c.State)
	}
	expire(20, 0) // the same day twice is one night
	expire(21, 0)
	if f.note(t, 1).State == Archived || f.note(t, person.ID).State == Archived {
		t.Fatal("two nights without the subject archived what a person wrote or confirmed")
	}
	expire(22, 2) // the third
	if a, p := f.note(t, 1), f.note(t, person.ID); a.WhyArchived != "subject_gone" || p.WhyArchived != "subject_gone" {
		t.Errorf("third night: confirmed %s/%s, written %s/%s", a.State, a.WhyArchived, p.State, p.WhyArchived)
	}

	// A person brings one back when its subject is there again, and not before.
	if _, err := f.s.Confirm(ctx, "ana", person.ID, f.note(t, person.ID).Version); !errors.Is(err, Code("unknown_subject")) {
		t.Errorf("restoring one whose subject is gone: %v", err)
	}
	f.exec(t, `INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES ('git1', '192.0.2.3', '{}', 'x', 'x')`)
	back, err := f.s.Confirm(ctx, "ana", person.ID, f.note(t, person.ID).Version)
	if err != nil || back.State != Settled || back.WhyArchived != "" || back.ArchivedAt != nil || back.ConfirmedBy != "ana" {
		t.Errorf("restored: %+v %v", back, err)
	}
}

// A subject back before the third night starts the count again: a rename or a reader that drops a
// guest and re-creates it a day later costs the team nothing.
func TestSubjectGoneAndBack(t *testing.T) {
	f := newFixture(t)
	n, err := f.s.Write(ctx, "ana", Note{Subject: "host:git1", Kind: Fact, Text: "git1 is where Ana keeps her scripts"})
	if err != nil {
		t.Fatal(err)
	}
	on := func(day int) time.Time { return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC) }
	f.exec(t, `DELETE FROM hosts WHERE name = 'git1'`)
	for _, day := range []int{20, 21} {
		if _, err := f.s.Expire(ctx, on(day)); err != nil {
			t.Fatal(err)
		}
	}
	f.exec(t, `INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES ('git1', '192.0.2.3', '{}', 'x', 'x')`)
	expire := func(day, want int) {
		t.Helper()
		if got, err := f.s.Expire(ctx, on(day)); err != nil || got != want {
			t.Fatalf("on the %dth: %d %v, want %d", day, got, err, want)
		}
	}
	expire(22, 0)
	f.exec(t, `DELETE FROM hosts WHERE name = 'git1'`)
	expire(23, 0) // the count starts again: this is the first night, not the fourth
	expire(24, 0)
	if f.note(t, n.ID).State == Archived {
		t.Fatal("archived on the second night of a new absence")
	}
	expire(25, 1)
}

// What a person confirms is the text they read: a night that corrected it meanwhile is a conflict.
func TestConfirmTakesTheVersionRead(t *testing.T) {
	f := newFixture(t)
	three := []Source{inc(1, 1), inc(2, 2)}
	f.night(t, mat(three...), add("host:web1", "web1 restarts at 03:10 every Sunday", three[0]))
	read := f.note(t, 1).Version
	f.night(t, mat(three...), Op{Do: "correct", Note: 1, Text: "web1 restarts at 04:10 on Sundays and Wednesdays", Sources: three})
	if _, err := f.s.Confirm(ctx, "ana", 1, read); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("an old version: %v", err)
	}
	if n := f.note(t, 1); n.ConfirmedBy != "" {
		t.Errorf("confirmed anyway by %s", n.ConfirmedBy)
	}
	if _, err := f.s.Confirm(ctx, "ana", 1, f.note(t, 1).Version); err != nil {
		t.Errorf("the version read: %v", err)
	}
}

// Settled gives what bears on the question first: the subjects asked, then what shares its words, then
// the others, within the bytes given.
func TestSettled(t *testing.T) {
	f := newFixture(t)
	three := []Source{inc(1, 1), inc(2, 2), inc(3, 3)}
	f.night(t, mat(append(three, inc(4, 9))...),
		add("host:web1", "web1 runs nginx behind a balancer on port 8080", three...), // 1: seen 3
		add("host:web1", "web1 runs redis", append(three, inc(4, 9))...),             // 2: seen 4
		add("host:web1", "web1 runs php", inc(1, 1)),                                 // 3: tentative
		add(Installation, "the backup runs at 02:00", three...),                      // 4
		add("host:nas1", "nas1 runs samba", three...),                                // 5: another subject
	)
	if _, err := f.s.Confirm(ctx, "ana", 3, f.note(t, 3).Version); err != nil { // settled, seen 1
		t.Fatal(err)
	}
	if _, err := f.s.Pin(ctx, 3, f.note(t, 3).Version, true); err != nil {
		t.Fatal(err)
	}
	cost := func(id int64) int { return len(f.note(t, id).Line()) } // what a note costs the prompt: its whole line
	question := ""
	got := func(limit int) string {
		ns, err := f.s.Settled(ctx, []string{"host:web1"}, question, limit)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, n := range ns {
			ids = append(ids, strconv.FormatInt(n.ID, 10))
		}
		return strings.Join(ids, " ")
	}
	if g := got(4096); g != "3 2 1 4 5" {
		t.Errorf("all: %s", g)
	}
	question = "o que tem no Samba?"
	if g := got(4096); g != "3 2 1 5 4" {
		t.Errorf("what shares a word comes before the rest: %s", g)
	}
	question = ""
	if g := got(cost(3) + cost(2) + cost(1)); g != "3 2 1" {
		t.Errorf("within the bytes: %s", g)
	}
	if g := got(cost(3) + cost(2) + cost(4)); g != "3 2 4" {
		t.Errorf("one that does not fit is passed over: %s", g)
	}
}

// Settled reads only the sources a line shows, and the line says how many it left out (#559).
func TestSettledReadsTheLatestSourcesOnly(t *testing.T) {
	f := newFixture(t)
	three := []Source{inc(1, 1), inc(2, 2), inc(3, 3)}
	f.night(t, mat(three...), add("host:web1", "web1 runs nginx", three...), add("host:nas1", "nas1 runs samba", inc(1, 1)))
	for i := 4; i <= 9; i++ {
		f.exec(t, `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (1, 'incident', ?, ?)`, strconv.Itoa(i), "2026-12-0"+strconv.Itoa(i))
	}
	ns, err := f.s.Settled(ctx, nil, "", 4096)
	if err != nil {
		t.Fatal(err)
	}
	var web Note
	for _, n := range ns {
		if n.ID == 1 {
			web = n
		}
	}
	if len(web.Sources) != ShownSources || web.Sources[ShownSources-1].Day != "2026-12-09" || web.Sources[0].Day != "2026-12-05" {
		t.Fatalf("sources read: %+v", web.Sources)
	}
	if want := f.note(t, 1).Line(); web.Line() != want || !strings.Contains(want, "; 4 more)") {
		t.Errorf("line:\n%s\nwant:\n%s", web.Line(), want)
	}
}
