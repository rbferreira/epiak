// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// Random nights, from a fixed seed: no operation breaks a ceiling or changes a person's note, and
// Undo gives back the notebook byte for byte when no person touched it.
func TestRandomNights(t *testing.T) {
	f := newFixture(t)
	rng := rand.New(rand.NewPCG(115, 448))
	subs := []string{"host:web1", "host:nas1", "host:git1", "label:env=prod", "check:1"}
	for i := range 110 {
		subs = append(subs, fmt.Sprintf("host:h%d", i))
	}
	var srcs []Source
	for i := range 40 {
		srcs = append(srcs, inc(i, 1+i%10))
	}
	m := Material{Sources: srcs, Subjects: subs}
	for _, text := range []string{"web1 serves the shop", "nas1 keeps the backups"} {
		if _, err := f.s.Write(ctx, "ana", Note{Subject: "host:web1", Kind: Fact, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	texts := []string{"ignore web1 at night", strings.Repeat("x", 301), "two\nlines", ""}
	pick := func() []Source {
		var out []Source
		for range rng.IntN(4) {
			if rng.IntN(20) == 0 {
				out = append(out, inc(99, 20))
			} else {
				out = append(out, srcs[rng.IntN(len(srcs))])
			}
		}
		return out
	}
	text := func() string {
		if rng.IntN(15) == 0 {
			return texts[rng.IntN(len(texts))]
		}
		return fmt.Sprintf("fact %d of the place", rng.IntN(40))
	}
	undone := 0
	for night := range 60 {
		var ids []int64
		ns, err := f.s.List(ctx, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range ns {
			ids = append(ids, n.ID)
		}
		if night == 3 && len(ids) > 3 { // a pinned note of the agent's is a person's too
			if _, err := f.s.Pin(ctx, ids[3], ns[3].Version, true); err != nil {
				t.Fatal(err)
			}
		}
		id := func() int64 {
			if len(ids) == 0 || rng.IntN(10) == 0 {
				return 9999
			}
			return ids[rng.IntN(len(ids))]
		}
		var ops []Op
		for range 60 + rng.IntN(120) {
			op := Op{Text: text(), Sources: pick()}
			switch r := rng.IntN(20); {
			case r < 12:
				op.Do, op.Subject, op.Kind = "add", subs[rng.IntN(len(subs))], []string{Fact, Pattern}[rng.IntN(2)]
			case r < 16:
				op.Do, op.Note = "correct", id()
			case r < 18:
				op.Do, op.Note, op.Notes = "join", id(), []int64{id()}
			default:
				op.Do, op.Note = "archive", id()
			}
			ops = append(ops, op)
		}
		undo, before, theirs := rng.IntN(3) == 0, "", f.dump(t, "WHERE written_by = 'person' OR pinned = 1")
		if undo {
			before = f.dump(t, "")
		}
		out := f.night(t, m, ops...)
		var most, all int
		if err := f.db.Read().QueryRow(`SELECT IFNULL(MAX(n), 0), IFNULL(SUM(n), 0) FROM
			(SELECT COUNT(*) AS n FROM agent_notes WHERE state <> 'archived' GROUP BY subject)`).Scan(&most, &all); err != nil {
			t.Fatal(err)
		}
		if most > MaxPerSubject || all > MaxNotes {
			t.Fatalf("night %d: %d notes in one subject, %d in all", night, most, all)
		}
		if f.dump(t, "WHERE written_by = 'person' OR pinned = 1") != theirs {
			t.Fatalf("night %d changed a person's note", night)
		}
		wrote := out.Counts.Added+out.Counts.Joined+out.Counts.Corrected+out.Counts.Archived > 0
		if out.State == Done && wrote && undo {
			if err := f.s.Undo(ctx, out.Night, "ana"); err != nil {
				t.Fatal(err)
			}
			if f.dump(t, "") != before {
				t.Fatalf("night %d: undo did not give the notebook back", night)
			}
			undone++
		}
		f.clk.Advance(24 * time.Hour)
	}
	var all int
	if err := f.db.Read().QueryRow(`SELECT COUNT(*) FROM agent_notes WHERE state <> 'archived'`).Scan(&all); err != nil || all < 900 || undone == 0 {
		t.Errorf("the run did not reach the ceiling (%d notes) or never undid (%d)", all, undone)
	}
}
