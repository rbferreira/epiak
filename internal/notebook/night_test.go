// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tentative until the sources fall on three days, past days counted at once; a note added again in
// other words of the same text is not new: its sources join it.
func TestThreeDays(t *testing.T) {
	f := newFixture(t)
	out := f.night(t, mat(inc(1, 1), inc(2, 1), inc(3, 2), inc(4, 3), inc(5, 4), inc(6, 5), inc(7, 6)),
		add("host:web1", "web1 runs nginx", inc(1, 1), inc(2, 1), inc(3, 2)),
		Op{Do: "add", Subject: "host:git1", Kind: Pattern, EveryS: 7 * 86400, Text: "git1 falls on Sundays", Sources: []Source{inc(4, 3), inc(5, 4), inc(6, 5)}},
	)
	if out.State != Done || out.Counts.Added != 2 || len(out.Refused) != 0 {
		t.Fatalf("night: %+v", out)
	}
	if a, b := f.note(t, 1), f.note(t, 2); a.State != Tentative || a.Seen != 2 || b.State != Settled || b.Seen != 3 || b.FirstSeen != "2026-12-03" {
		t.Errorf("two days %s/%d, three past days %s/%d from %s", a.State, a.Seen, b.State, b.Seen, b.FirstSeen)
	}
	out = f.night(t, mat(inc(7, 6)), add("host:web1", "  WEB1 runs   nginx", inc(7, 6)))
	if a := f.note(t, 1); out.Counts.Joined != 1 || out.Counts.Added != 0 || a.State != Settled || a.Seen != 3 || len(a.Sources) != 4 || a.Text != "web1 runs nginx" {
		t.Errorf("the same text again: %+v, note %+v", out.Counts, a)
	}
}

// A correction keeps the sources that still hold and is tentative again below three days; a text
// that did not change keeps its state; a confirmation is of a text, and goes with it.
func TestCorrection(t *testing.T) {
	f := newFixture(t)
	three := []Source{inc(1, 1), inc(2, 2), inc(3, 3)}
	f.night(t, mat(three...), add("host:web1", "web1 runs nginx", three...), add("host:nas1", "nas1 runs samba", three...),
		add("host:git1", "git1 runs gitea", three...))
	if _, err := f.s.Confirm(ctx, "ana", 3, f.note(t, 3).Version); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(time.Hour)
	out := f.night(t, mat(inc(9, 9)),
		Op{Do: "correct", Note: 1, Text: "web1 runs nginx and redis", Sources: three[:2]},
		Op{Do: "correct", Note: 2, Text: "NAS1 runs samba", Sources: three[:1]},
		Op{Do: "correct", Note: 3, Text: "git1 runs forgejo", Sources: three},
		Op{Do: "correct", Note: 1, Text: "web1 runs nginx", Sources: []Source{inc(8, 8)}},
	)
	if out.Counts.Corrected != 3 || refusals(out) != "3:source_not_in_material" {
		t.Errorf("night: %+v %s", out.Counts, refusals(out))
	}
	a, b, c := f.note(t, 1), f.note(t, 2), f.note(t, 3)
	if a.State != Tentative || a.Seen != 2 || len(a.Sources) != 2 || a.Version != 2 {
		t.Errorf("changed, two days: %+v", a)
	}
	if b.State != Settled || b.Seen != 1 || b.Text != "NAS1 runs samba" {
		t.Errorf("unchanged text, one day: %+v", b)
	}
	if c.State != Settled || c.ConfirmedBy != "" {
		t.Errorf("a confirmed note corrected: %s by %q", c.State, c.ConfirmedBy)
	}
}

// At most 10 notes a subject and 1,000 in all; operations apply in order, so a join frees the room
// an add in the same night takes.
func TestCeilings(t *testing.T) {
	f := newFixture(t)
	var ops []Op
	for i := range 11 {
		ops = append(ops, add("host:web1", fmt.Sprintf("web1 fact %d", i), inc(1, 1)))
	}
	if out := f.night(t, mat(inc(1, 1)), ops...); out.Counts.Added != 10 || refusals(out) != "10:subject_full" {
		t.Errorf("eleven on one subject: %+v %s", out.Counts, refusals(out))
	}
	out := f.night(t, mat(inc(1, 1)), add("host:web1", "web1 fact 11", inc(1, 1)),
		Op{Do: "join", Note: 1, Notes: []int64{2}, Text: "web1 facts 0 and 1", Sources: []Source{inc(1, 1)}},
		add("host:web1", "web1 fact 12", inc(1, 1)))
	if refusals(out) != "0:subject_full" || out.Counts.Joined != 1 || out.Counts.Added != 1 {
		t.Errorf("full, then a join, then an add: %+v %s", out.Counts, refusals(out))
	}
	f.exec(t, `WITH RECURSIVE c(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM c WHERE i < 990)
		INSERT INTO agent_notes (subject, text, kind, state, written_by, created_at, updated_at)
		SELECT 'host:h' || (i % 99), 'note ' || i, 'fact', 'settled', 'agent', ?, ? FROM c`, "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z")
	if out := f.night(t, mat(inc(1, 1)), add(Installation, "the backup runs at 02:00", inc(1, 1))); refusals(out) != "0:notebook_full" {
		t.Errorf("the thousand-and-first: %s", refusals(out))
	}
	if _, err := f.s.Write(ctx, "ana", Note{Subject: Installation, Kind: Fact, Text: "the backup runs at 02:00"}); !errors.Is(err, Code("notebook_full")) {
		t.Errorf("a person's, full: %v", err)
	}
}

// eight adds eight notes, two subjects.
func eight(f *fixture, t *testing.T) {
	var ops []Op
	for i := range 8 {
		ops = append(ops, add(subjects[i%2], fmt.Sprintf("fact %d", i), inc(1, 1)))
	}
	f.night(t, mat(inc(1, 1)), ops...)
}

func archive(ids ...int64) []Op {
	var ops []Op
	for _, id := range ids {
		ops = append(ops, Op{Do: "archive", Note: id})
	}
	return ops
}

// A night that would archive over a quarter of the notes, joins included, writes nothing but its
// own row, failed; from 8 notes up. What Expire archived first that night is not counted, and the
// quarter is of the notes the night found before it.
func TestRefusedNight(t *testing.T) {
	f := newFixture(t)
	eight(f, t)
	before := f.dump(t, "")
	out := f.night(t, mat(inc(1, 1)), append(archive(1, 2, 3), add("host:git1", "git1 is new", inc(1, 1)))...)
	if out.State != Failed || out.Why != "archives_over_quarter" || out.Counts != (Counts{Refused: 4}) || f.dump(t, "") != before {
		t.Errorf("three of eight: %+v", out)
	}
	var state, why string
	if err := f.db.Read().QueryRow(`SELECT state, why FROM agent_nights WHERE id = ?`, out.Night).Scan(&state, &why); err != nil || state != Failed || why != "archives_over_quarter" {
		t.Errorf("its row: %s %s %v", state, why, err)
	}
	if out := f.night(t, mat(inc(1, 1)), archive(1, 2)...); out.State != Done || out.Counts.Archived != 2 {
		t.Errorf("two of eight: %+v", out)
	}

	f = newFixture(t)
	eight(f, t)
	join := Op{Do: "join", Note: 1, Notes: []int64{3, 5}, Text: "facts 0, 2 and 4", Sources: []Source{inc(1, 1)}}
	if out := f.night(t, mat(inc(1, 1)), append(archive(7), join)...); out.State != Failed {
		t.Errorf("a join of three and an archive: %+v", out)
	}

	f = newFixture(t)
	f.night(t, mat(inc(1, 1)), add("host:web1", "a", inc(1, 1)), add("host:web1", "b", inc(1, 1)), add("host:web1", "c", inc(1, 1)), add("host:web1", "d", inc(1, 1)))
	if out := f.night(t, mat(inc(1, 1)), archive(1, 2, 3)...); out.State != Done {
		t.Errorf("three of four, below eight: %+v", out)
	}

	f = newFixture(t)
	eight(f, t)
	var git []Op
	for i := range 4 {
		git = append(git, add("host:git1", fmt.Sprintf("git1 fact %d", i), inc(1, 1)))
	}
	f.night(t, mat(inc(1, 1)), git...)
	f.exec(t, `DELETE FROM hosts WHERE name = 'git1'`)
	started := f.clk.Now()
	if n, err := f.s.Expire(ctx, started); err != nil || n != 4 {
		t.Fatalf("Expire: %d %v", n, err)
	}
	// Three of the eight left would be over a quarter; of the twelve the night found, it is not.
	out, err := f.s.Night(ctx, Night{Kind: "night", StartedAt: started}, archive(1, 2, 3), mat(inc(1, 1)))
	if err != nil || out.State != Done {
		t.Errorf("three of twelve, after Expire took four: %+v %v", out, err)
	}
}

// Each source of an operation was in the material, with its day, or is already the note's.
func TestSourceNotInMaterial(t *testing.T) {
	f := newFixture(t)
	out := f.night(t, mat(inc(1, 1)),
		add("host:web1", "web1 runs nginx", inc(2, 1)),
		add("host:web1", "web1 runs nginx", inc(1, 2)),
		add("host:web1", "web1 runs nginx"),
		add("host:gone", "gone runs nginx", inc(1, 1)),
		Op{Do: "add", Subject: "host:web1", Kind: Fact, Text: "web1 runs nginx", Sources: []Source{{Kind: "check", Ref: "1", Day: "2026-12-01"}}},
		Op{Do: "forget", Note: 1},
	)
	if refusals(out) != "0:source_not_in_material 1:source_not_in_material 2:no_source 3:unknown_subject 4:source_not_in_material 5:unknown_op" {
		t.Errorf("refused: %s", refusals(out))
	}
}

// A night never changes what a person wrote, edited or pinned, and archives a confirmed note only
// when its subject is gone.
func TestPersonNoteUntouched(t *testing.T) {
	f := newFixture(t)
	p, err := f.s.Write(ctx, "ana", Note{Subject: "host:web1", Kind: Fact, Text: "web1 serves the shop"})
	if err != nil {
		t.Fatal(err)
	}
	m := mat(inc(1, 1))
	f.night(t, m, add("host:web1", "web1 runs nginx", inc(1, 1)), add("host:web1", "web1 runs redis", inc(1, 1)), add("host:web1", "web1 runs php", inc(1, 1)))
	if _, err := f.s.Pin(ctx, 3, f.note(t, 3).Version, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Confirm(ctx, "ana", 4, f.note(t, 4).Version); err != nil {
		t.Fatal(err)
	}
	theirs := f.dump(t, "WHERE id IN (1, 3)")
	out := f.night(t, m,
		Op{Do: "correct", Note: p.ID, Text: "web1 serves nothing", Sources: []Source{inc(1, 1)}},
		Op{Do: "archive", Note: p.ID},
		Op{Do: "join", Note: 2, Notes: []int64{p.ID}, Text: "web1 runs nginx", Sources: []Source{inc(1, 1)}},
		add("host:web1", "Web1 serves the shop", inc(1, 1)),
		Op{Do: "correct", Note: 3, Text: "web1 runs redis 7", Sources: []Source{inc(1, 1)}},
		Op{Do: "archive", Note: 4},
	)
	if refusals(out) != "0:person_note 1:person_note 2:person_note 3:person_note 4:person_note 5:confirmed_note" {
		t.Errorf("refused: %s", refusals(out))
	}
	if f.dump(t, "WHERE id IN (1, 3)") != theirs {
		t.Error("a night changed a person's note")
	}
	if out := f.night(t, Material{Sources: m.Sources}, archive(4)...); out.Counts.Archived != 1 {
		t.Errorf("confirmed, its subject gone: %s", refusals(out))
	}
}

// A join keeps the sources of every note in it, and archives the ones that went into it; it
// stays inside one subject.
func TestJoinKeepsSources(t *testing.T) {
	f := newFixture(t)
	f.night(t, mat(inc(1, 1), inc(2, 2), inc(3, 3)), add("host:web1", "web1 runs nginx", inc(1, 1)),
		add("host:web1", "web1 serves port 80", inc(2, 2)), add("host:web1", "web1 serves port 443", inc(3, 3)),
		add("host:nas1", "nas1 runs samba", inc(1, 1)))
	out := f.night(t, mat(),
		Op{Do: "join", Note: 1, Notes: []int64{4}, Text: "x", Sources: []Source{inc(1, 1)}},
		Op{Do: "join", Note: 1, Notes: []int64{1}, Text: "x", Sources: []Source{inc(1, 1)}},
		Op{Do: "join", Note: 1, Notes: []int64{2, 3}, Text: "web1 runs nginx on ports 80 and 443", Sources: []Source{inc(1, 1)}},
		Op{Do: "correct", Note: 2, Text: "web1 serves port 8080", Sources: []Source{inc(2, 2)}},
	)
	if refusals(out) != "0:different_subject 1:bad_join 3:unknown_note" || out.Counts.Joined != 1 {
		t.Errorf("night: %+v %s", out.Counts, refusals(out))
	}
	a, b := f.note(t, 1), f.note(t, 2)
	if a.State != Settled || a.Seen != 3 || len(a.Sources) != 3 || b.State != Archived || b.WhyArchived != "joined" {
		t.Errorf("kept %+v, gone %s/%s", a, b.State, b.WhyArchived)
	}
}

// Undo gives back the notebook as it was, byte for byte, and is for the last night that wrote only.
// What a person did after the night stays; a note a person deleted after it does not come back.
func TestUndo(t *testing.T) {
	f := newFixture(t)
	m := mat(inc(1, 1), inc(2, 2))
	first := f.night(t, m, add("host:web1", "web1 runs nginx", inc(1, 1)), add("host:web1", "web1 runs redis", inc(1, 1)),
		add("host:web1", "web1 runs php", inc(1, 1)), add("host:web1", "web1 runs perl", inc(1, 1)))
	before := f.dump(t, "")
	f.clk.Advance(time.Hour)
	second := f.night(t, m, Op{Do: "correct", Note: 1, Text: "web1 runs nginx 1.27", Sources: []Source{inc(2, 2)}},
		Op{Do: "archive", Note: 2}, add("host:nas1", "nas1 runs samba", inc(2, 2)), add("host:git1", "git1 runs gitea", inc(2, 2)),
		Op{Do: "correct", Note: 3, Text: "web1 runs php 8", Sources: []Source{inc(2, 2)}})
	if err := f.s.Undo(ctx, first.Night, "ana"); !errors.Is(err, ErrNotLast) {
		t.Errorf("undo of an older night: %v", err)
	}
	if err := f.s.Undo(ctx, 99, "ana"); !errors.Is(err, ErrNotFound) {
		t.Errorf("undo of no night: %v", err)
	}
	if err := f.s.Undo(ctx, second.Night, "ana"); err != nil {
		t.Fatal(err)
	}
	if got := f.dump(t, ""); got != before {
		t.Errorf("after undo:\n%s\nwant:\n%s", got, before)
	}
	var state, by string
	if err := f.db.Read().QueryRow(`SELECT state, undone_by FROM agent_nights WHERE id = ?`, second.Night).Scan(&state, &by); err != nil || state != Undone || by != "ana" {
		t.Errorf("the night: %s by %s, %v", state, by, err)
	}

	// Again, with a person in between: an edit, a confirmation and a deletion.
	f.clk.Advance(time.Hour)
	third := f.night(t, m, Op{Do: "correct", Note: 1, Text: "web1 runs nginx 1.27", Sources: []Source{inc(2, 2)}},
		Op{Do: "correct", Note: 3, Text: "web1 runs php 8", Sources: []Source{inc(2, 2)}},
		Op{Do: "correct", Note: 4, Text: "web1 runs perl 5", Sources: []Source{inc(2, 2)}},
		add("host:nas1", "nas1 runs samba", inc(2, 2)), add("host:git1", "git1 runs gitea", inc(2, 2)))
	f.clk.Advance(time.Minute)
	if _, err := f.s.Edit(ctx, "bia", 1, 2, "web1 runs nginx 1.28"); err != nil {
		t.Fatal(err)
	}
	nas := f.ids(t, "host:nas1")[0]
	if _, err := f.s.Confirm(ctx, "bia", nas, f.note(t, nas).Version); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Delete(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Undo(ctx, third.Night, "ana"); err != nil {
		t.Fatal(err)
	}
	if a := f.note(t, 1); a.Text != "web1 runs nginx 1.28" || a.WrittenBy != ByPerson {
		t.Errorf("edited after the night: %+v", a)
	}
	if c := f.note(t, 3); c.Text != "web1 runs php" {
		t.Errorf("untouched: %q", c.Text)
	}
	if _, err := f.s.Get(ctx, 4); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted after the night came back: %v", err)
	}
	if len(f.ids(t, "host:nas1")) != 1 || len(f.ids(t, "host:git1")) != 0 {
		t.Errorf("added: confirmed nas1 %v, untouched git1 %v", f.ids(t, "host:nas1"), f.ids(t, "host:git1"))
	}
}

// Two nights at once are one after the other: the ceiling holds over both, each has its row, and
// undo of the later one gives the earlier one's notebook.
func TestTwoNightsAtOnce(t *testing.T) {
	f := newFixture(t)
	outs := make([]Outcome, 2)
	var wg sync.WaitGroup
	for i := range outs {
		var ops []Op
		for j := range 6 {
			ops = append(ops, add("host:web1", fmt.Sprintf("night %d fact %d", i, j), inc(1, 1)))
		}
		wg.Go(func() {
			var err error
			if outs[i], err = f.s.Night(ctx, Night{Kind: "night"}, ops, mat(inc(1, 1))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if outs[0].Counts.Added+outs[1].Counts.Added != 10 || len(outs[0].Refused)+len(outs[1].Refused) != 2 || len(f.ids(t, "host:web1")) != 10 {
		t.Errorf("two nights: %+v %+v", outs[0], outs[1])
	}
	slices.SortFunc(outs, func(a, b Outcome) int { return int(a.Night - b.Night) })
	if err := f.s.Undo(ctx, outs[1].Night, "ana"); err != nil {
		t.Fatal(err)
	}
	if ids := f.ids(t, "host:web1"); len(ids) != 6 {
		t.Errorf("after undo of the later: %v", ids)
	}
}

// A night stopped at its ceiling of tokens keeps what it checked and says why.
func TestPartialNight(t *testing.T) {
	f := newFixture(t)
	out, err := f.s.Night(ctx, Night{Kind: "now", Why: "token_ceiling", Tokens: 5000}, []Op{add("host:web1", "web1 runs nginx", inc(1, 1))}, mat(inc(1, 1)))
	if err != nil || out.State != Partial || out.Why != "token_ceiling" || out.Counts.Added != 1 {
		t.Errorf("partial: %+v %v", out, err)
	}
	var counts string
	if err := f.db.Read().QueryRow(`SELECT counts FROM agent_nights WHERE id = ?`, out.Night).Scan(&counts); err != nil || !strings.Contains(counts, `"added":1`) {
		t.Errorf("counts kept: %s %v", counts, err)
	}
}
