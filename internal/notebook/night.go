// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// States of a night this package writes. A night that is cancelled writes nothing, so none is "running"; missed is nights.go's.
const (
	Done    = "done"
	Partial = "partial" // stopped at its ceiling of tokens, keeping what was checked
	Failed  = "failed"
	Undone  = "undone"
)

// keptBefore is how many of the latest nights keep the notebook as it was before them.
const keptBefore = 30

// Night is one night as the study ran it.
type Night struct {
	Kind      string // night, general or now
	DueAt     time.Time
	StartedAt time.Time
	Tokens    int64
	Why       string // a code when it stopped short: the night is partial
	Skipped   int    // requests whose answer could not be used
	// Refuse is the operations refused before the notebook saw them, by index, with their code: a
	// source of another request than the one the operation came from.
	Refuse map[int]string
}

// Op is one operation the model answered.
type Op struct {
	Do      string   `json:"do"`              // add, join, correct, archive
	Note    int64    `json:"note,omitempty"`  // correct, archive: the note; join: the one kept
	Notes   []int64  `json:"notes,omitempty"` // join: the ones that go into it
	Subject string   `json:"subject,omitempty"`
	Kind    string   `json:"kind,omitempty"`
	Text    string   `json:"text,omitempty" i18n:"external"`
	EveryS  int64    `json:"every_s,omitempty"`
	Sources []Source `json:"sources,omitempty"`
}

// Material is what the checks of an operation need of what was studied: the sources given, each
// with its day, and every subject that exists now (a confirmed note is archived only when its
// subject is not among them).
type Material struct {
	Sources  []Source
	Subjects []string
}

// Counts is what a night did.
type Counts struct {
	Added     int `json:"added"`
	Joined    int `json:"joined"`
	Corrected int `json:"corrected"`
	Archived  int `json:"archived"`
	Refused   int `json:"refused"`
	Skipped   int `json:"skipped"`
}

// Refusal is an operation refused: its index in the answer and a code.
type Refusal struct {
	Index int    `json:"index"`
	Code  string `json:"code"`
}

// Outcome is how a night ended.
type Outcome struct {
	Night   int64     `json:"night"`
	State   string    `json:"state"`
	Why     string    `json:"why,omitempty"`
	Counts  Counts    `json:"counts"`
	Refused []Refusal `json:"refused"`
}

// Night writes the operations of one night in one transaction, applied in order on the notebook as
// it goes, so each ceiling counts what is there at that moment. An operation refused does not
// refuse the others; a night that would archive over a quarter of the notes (from 8 up) writes
// nothing but its own row, failed.
func (s *Store) Night(ctx context.Context, n Night, ops []Op, in Material) (Outcome, error) {
	out := Outcome{State: Done, Why: n.Why, Refused: []Refusal{}}
	if n.Why != "" {
		out.State = Partial
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		notes, err := load(ctx, tx, "", "id")
		if err != nil {
			return err
		}
		b := newBook(notes, in, s.clock.Now(), n.StartedAt)
		for i, op := range ops {
			c, ok := n.Refuse[i]
			if !ok {
				c = b.apply(op)
			}
			if c != "" {
				out.Refused = append(out.Refused, Refusal{Index: i, Code: c})
			}
		}
		out.Counts = b.counts
		out.Counts.Refused, out.Counts.Skipped = len(out.Refused), n.Skipped
		var before any
		switch {
		case b.live0 >= 8 && b.archived*4 > b.live0:
			out.State, out.Why, out.Counts = Failed, "archives_over_quarter", Counts{Refused: len(ops), Skipped: n.Skipped}
		case len(b.changed) > 0:
			raw, err := json.Marshal(notes)
			if err != nil {
				return fmt.Errorf("notebook: before: %w", err)
			}
			before = string(raw)
			for _, c := range b.changed {
				if err := put(ctx, tx, c); err != nil {
					return err
				}
			}
		}
		counts, _ := json.Marshal(out.Counts)
		err = tx.QueryRowContext(ctx, `INSERT INTO agent_nights (kind, due_at, started_at, ended_at, state, why, tokens, counts, before)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, n.Kind, instant(n.DueAt), instant(n.StartedAt), db.FormatTime(b.now),
			out.State, storedText(out.Why), n.Tokens, string(counts), before).Scan(&out.Night)
		if err != nil {
			return fmt.Errorf("notebook: night: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE agent_nights SET before = NULL WHERE before IS NOT NULL
			AND id NOT IN (SELECT id FROM agent_nights ORDER BY id DESC LIMIT ?)`, keptBefore)
		if err != nil {
			return fmt.Errorf("notebook: night: %w", err)
		}
		return trim(ctx, tx)
	})
	if err != nil {
		return Outcome{}, err
	}
	return out, nil
}

func instant(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return db.FormatTime(t)
}

// Undo puts the notebook back as it was before the last night that wrote, but for the notes a person
// wrote, edited, confirmed or pinned since, which stay as they are, and those a person deleted.
func (s *Store) Undo(ctx context.Context, night int64, by string) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		var last sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT `+lastWrote).Scan(&last); err != nil {
			return fmt.Errorf("notebook: undo: %w", err)
		}
		var raw, ended string
		err := tx.QueryRowContext(ctx, `SELECT IFNULL(before, ''), IFNULL(ended_at, '') FROM agent_nights WHERE id = ?`, night).Scan(&raw, &ended)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("notebook: undo: %w", err)
		}
		if last.Int64 != night {
			return ErrNotLast
		}
		var before []Note
		if err := json.Unmarshal([]byte(raw), &before); err != nil {
			return fmt.Errorf("notebook: undo: %w", err)
		}
		endedAt, err := db.ParseTime(ended)
		if err != nil {
			return err
		}
		was := map[int64]*Note{}
		for i := range before {
			was[before[i].ID] = &before[i]
		}
		now, err := load(ctx, tx, "", "id")
		if err != nil {
			return err
		}
		for _, n := range now {
			switch w, ok := was[n.ID]; {
			case n.PersonAt != nil && !n.PersonAt.Before(endedAt):
			case ok:
				if reflect.DeepEqual(n, *w) { // the night did not touch it
					continue
				}
				if err := put(ctx, tx, w); err != nil {
					return err
				}
			default:
				if _, err := tx.ExecContext(ctx, `DELETE FROM agent_notes WHERE id = ?`, n.ID); err != nil {
					return fmt.Errorf("notebook: undo: %w", err)
				}
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE agent_nights SET state = 'undone', undone_by = ?, undone_at = ? WHERE id = ?`,
			by, db.FormatTime(s.clock.Now()), night)
		return err
	})
}

// book is the notebook in memory while a night's operations are checked and applied.
type book struct {
	notes    map[int64]*Note
	given    map[Source]bool
	subjects map[string]bool
	now      time.Time
	newID    int64 // below zero until written
	live0    int   // live notes before the night
	archived int   // archived by this night, joins included
	counts   Counts
	changed  []*Note
}

// newBook counts in live0 the notes Expire archived since the night started: Expire runs first, in
// its own transaction, and the quarter is of the notebook as the night found it.
func newBook(notes []Note, in Material, now, started time.Time) *book {
	b := &book{notes: map[int64]*Note{}, given: map[Source]bool{}, subjects: map[string]bool{Installation: true}, now: now}
	for _, n := range notes {
		n.Sources = slices.Clone(n.Sources)
		b.notes[n.ID] = &n
		byAge := n.ArchivedAt != nil && !started.IsZero() && !n.ArchivedAt.Before(started) && slices.Contains(ageCodes, n.WhyArchived)
		if n.State != Archived || byAge {
			b.live0++
		}
	}
	for _, src := range in.Sources {
		b.given[src] = true
	}
	for _, sub := range in.Subjects {
		b.subjects[sub] = true
	}
	return b
}

// apply checks one operation and, if it holds, applies it; it returns the code of a refusal or "".
func (b *book) apply(op Op) string {
	text := strings.TrimSpace(op.Text)
	switch op.Do {
	case "add":
		return b.add(op, text)
	case "join":
		return b.join(op, text)
	case "correct":
		n, c := b.note(op.Note)
		if c == "" {
			c = textCode(text)
		}
		if c == "" && op.EveryS != 0 {
			c = kindCode(n.Kind, op.EveryS)
		}
		var srcs []Source
		if c == "" {
			srcs, c = b.sources(op.Sources, n.Sources)
		}
		if c != "" {
			return c
		}
		if op.EveryS != 0 {
			n.EveryS = op.EveryS
		}
		n.Sources = srcs
		b.retext(n, text)
		b.counts.Corrected++
		return ""
	case "archive":
		n, c := b.note(op.Note)
		if c == "" && b.confirmedStays(n) {
			c = "confirmed_note"
		}
		if c != "" {
			return c
		}
		b.archive(n, "night")
		b.counts.Archived++
		return ""
	}
	return "unknown_op"
}

func (b *book) add(op Op, text string) string {
	if !subjectForm.MatchString(op.Subject) || !b.subjects[op.Subject] {
		return "unknown_subject"
	}
	if c := kindCode(op.Kind, op.EveryS); c != "" {
		return c
	}
	if c := textCode(text); c != "" {
		return c
	}
	srcs, c := b.sources(op.Sources, nil)
	if c != "" {
		return c
	}
	var live []*Note
	all := 0
	for _, n := range b.notes {
		if n.State != Archived {
			all++
			if n.Subject == op.Subject {
				live = append(live, n)
			}
		}
	}
	slices.SortFunc(live, func(x, y *Note) int { return cmpID(x.ID, y.ID) })
	for _, n := range live {
		if same(n.Text, text) {
			if n.personal() {
				return "person_note"
			}
			n.Sources = union(n.Sources, srcs)
			b.settle(n, true)
			b.touch(n)
			b.counts.Joined++
			return ""
		}
	}
	if len(live) >= MaxPerSubject {
		return "subject_full"
	}
	if all >= MaxNotes {
		return "notebook_full"
	}
	b.newID--
	n := &Note{ID: b.newID, Subject: op.Subject, Text: text, Kind: op.Kind, EveryS: op.EveryS, WrittenBy: ByAgent,
		CreatedAt: b.now, UpdatedAt: b.now, Version: 1, Sources: srcs}
	b.settle(n, false)
	b.notes[n.ID] = n
	b.changed = append(b.changed, n)
	b.counts.Added++
	return ""
}

func (b *book) join(op Op, text string) string {
	kept, c := b.note(op.Note)
	if c != "" {
		return c
	}
	if len(op.Notes) == 0 {
		return "bad_join"
	}
	var gone []*Note
	own := kept.Sources
	for _, id := range op.Notes {
		j, c := b.note(id)
		switch {
		case c != "":
			return c
		case j == kept || slices.Contains(gone, j):
			return "bad_join"
		case j.Subject != kept.Subject:
			return "different_subject"
		case b.confirmedStays(j):
			return "confirmed_note"
		}
		gone = append(gone, j)
		own = union(own, j.Sources)
	}
	if c := textCode(text); c != "" {
		return c
	}
	srcs, c := b.sources(op.Sources, own)
	if c != "" {
		return c
	}
	kept.Sources = union(own, srcs)
	b.retext(kept, text)
	for _, j := range gone {
		b.archive(j, "joined")
	}
	b.counts.Joined++
	return ""
}

// note is a live note a night may change, or the code of why not.
func (b *book) note(id int64) (*Note, string) {
	n, ok := b.notes[id]
	if !ok || n.State == Archived {
		return nil, "unknown_note"
	}
	if n.personal() {
		return nil, "person_note"
	}
	return n, ""
}

// confirmedStays: a note a person confirmed is archived only when its subject is gone.
func (b *book) confirmedStays(n *Note) bool { return n.ConfirmedBy != "" && b.subjects[n.Subject] }

// sources checks the sources of an operation: at least one, each in the material or already the
// note's own.
func (b *book) sources(given, own []Source) ([]Source, string) {
	if len(given) == 0 {
		return nil, "no_source"
	}
	for _, src := range given {
		if !b.given[src] && !slices.Contains(own, src) {
			return nil, "source_not_in_material"
		}
	}
	return union(given), ""
}

func union(lists ...[]Source) []Source {
	out := []Source{}
	for _, l := range lists {
		for _, s := range l {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// cmpID orders written notes first, by id, then the new ones as they were added.
func cmpID(x, y int64) int {
	switch {
	case x > 0 && y < 0:
		return -1
	case x < 0 && y > 0:
		return 1
	case x > 0:
		return cmp.Compare(x, y)
	}
	return cmp.Compare(y, x)
}

// settle counts the days of a note's sources and settles it at three, or when a person confirmed
// it; keep leaves a settled note settled with fewer.
func (b *book) settle(n *Note, keep bool) {
	ds := days(n.Sources)
	n.Seen, n.FirstSeen, n.LastSeen = len(ds), "", ""
	if len(ds) > 0 {
		n.FirstSeen, n.LastSeen = ds[0], ds[len(ds)-1]
	}
	switch {
	case n.Seen >= 3 || n.ConfirmedBy != "":
		n.State = Settled
	case !keep:
		n.State = Tentative
	}
}

// retext gives a note its new text: one that did not change keeps its state; one that did is no
// longer what a person confirmed, and is settled again only by its days.
func (b *book) retext(n *Note, text string) {
	keep := same(n.Text, text)
	if !keep {
		n.ConfirmedBy, n.ConfirmedAt = "", nil
	}
	n.Text = text
	b.settle(n, keep)
	b.touch(n)
}

func (b *book) archive(n *Note, why string) {
	n.State, n.ArchivedAt, n.WhyArchived = Archived, &b.now, why
	b.archived++
	b.touch(n)
}

// touch marks a note written by this night.
func (b *book) touch(n *Note) {
	if n.ID < 0 || slices.Contains(b.changed, n) {
		return
	}
	n.UpdatedAt = b.now
	n.Version++
	b.changed = append(b.changed, n)
}
