// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package notebook is Epibot's own notebook (spec 115, ADR-0024): short notes about one subject
// each, each with the sources that show it, written at night from operations Epiak checks one by
// one, and read and corrected by people. A note is tentative until its sources fall on three days
// or a person confirms it; only settled notes enter a conversation. A night never changes what a
// person wrote, edited or pinned, and can be undone.
package notebook

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Ceilings (FR-005).
const (
	MaxPerSubject = 10
	MaxNotes      = 1000
)

// Installation is the subject of what is true of the whole installation; it always exists.
const Installation = "installation"

// Kinds, states and authors of a note.
const (
	Fact    = "fact"    // can be looked up
	Pattern = "pattern" // repeats

	Tentative = "tentative"
	Settled   = "settled"
	Archived  = "archived"

	ByAgent  = "agent"
	ByPerson = "person"
)

// Errors of a person's operations. A value refused is a Code.
var (
	ErrNotFound        = errors.New("notebook: not found")
	ErrVersionConflict = errors.New("notebook: changed since it was read")
	ErrNotLast         = errors.New("notebook: not the last night that wrote")
)

// Code is a refusal a person reads, worded by the interface.
type Code string

func (c Code) Error() string { return "notebook: " + string(c) }

// Source is one piece of evidence: an incident, a check, a host or a knowledge entry, and the day
// it falls on in the installation's zone (YYYY-MM-DD).
type Source struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Day  string `json:"day"`
}

// Note is one note, as kept and as shown.
type Note struct {
	ID          int64      `json:"id"`
	Subject     string     `json:"subject"`
	Text        string     `json:"text" i18n:"external"` // the model's or a person's words
	Kind        string     `json:"kind"`
	State       string     `json:"state"`
	WrittenBy   string     `json:"written_by"`
	Pinned      bool       `json:"pinned"`
	ConfirmedBy string     `json:"confirmed_by,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
	PersonAt    *time.Time `json:"person_at,omitempty"`
	Seen        int        `json:"seen"`
	FirstSeen   string     `json:"first_seen,omitempty"`
	LastSeen    string     `json:"last_seen,omitempty"`
	EveryS      int64      `json:"every_s,omitempty"`
	ArchivedAt  *time.Time `json:"archived_at,omitempty"`
	WhyArchived string     `json:"why_archived,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Version     int64      `json:"version"`
	Sources     []Source   `json:"sources"`

	leftOut int // sources a read left out (Settled keeps the few a line shows)
}

// personal: a person wrote, edited or pinned it, and no night changes it.
func (n *Note) personal() bool { return n.WrittenBy == ByPerson || n.Pinned }

// Store keeps the notebook.
type Store struct {
	db    *db.DB
	clock clock.Clock
	zone  func() *time.Location
}

// New returns a Store; zone is the installation's time zone, read when a day is counted.
func New(d *db.DB, clk clock.Clock, zone func() *time.Location) *Store {
	return &Store{db: d, clock: clk, zone: zone}
}

var subjectForm = regexp.MustCompile(`^(installation|host:[^\s]+|check:[0-9]+(/.*)?|label:[a-zA-Z_][a-zA-Z0-9_]*=\S.*)$`)

// kindCode is why a kind and a period are refused, or "".
func kindCode(kind string, everyS int64) string {
	if kind != Fact && kind != Pattern {
		return "bad_kind"
	}
	if everyS < 0 || (kind == Fact && everyS > 0) {
		return "bad_period"
	}
	return ""
}

const noteColumns = `id, subject, text, kind, state, written_by, pinned, confirmed_by, confirmed_at, person_at,
	seen, first_seen, last_seen, every_s, archived_at, why_archived, created_at, updated_at, version`

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// load reads the notes that where selects, with their sources, in order.
func load(ctx context.Context, q querier, where, order string, args ...any) ([]Note, error) {
	return loadSome(ctx, q, 0, where, order, args...)
}

// loadSome is load with only the latest keep sources of each note (all when keep is 0): a note
// remembers how many it left out, which its line says.
func loadSome(ctx context.Context, q querier, keep int, where, order string, args ...any) ([]Note, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+noteColumns+` FROM agent_notes `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, fmt.Errorf("notebook: load: %w", err)
	}
	out := []Note{}
	at := map[int64]int{}
	for rows.Next() {
		var n Note
		var by, confAt, personAt, first, last, archAt, why sql.NullString
		var created, updated string
		if err := rows.Scan(&n.ID, &n.Subject, &n.Text, &n.Kind, &n.State, &n.WrittenBy, &n.Pinned, &by, &confAt, &personAt,
			&n.Seen, &first, &last, &n.EveryS, &archAt, &why, &created, &updated, &n.Version); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("notebook: load: %w", err)
		}
		n.ConfirmedBy, n.FirstSeen, n.LastSeen, n.WhyArchived = by.String, first.String, last.String, why.String
		n.ConfirmedAt, n.PersonAt, n.ArchivedAt = optionalTime(confAt), optionalTime(personAt), optionalTime(archAt)
		n.CreatedAt, _ = db.ParseTime(created)
		n.UpdatedAt, _ = db.ParseTime(updated)
		n.Sources = []Source{}
		at[n.ID] = len(out)
		out = append(out, n)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("notebook: load: %w", err)
	}
	if len(out) == 0 {
		return out, nil
	}
	rows, err = q.QueryContext(ctx, `SELECT note_id, kind, ref, day, total FROM (
		SELECT note_id, kind, ref, day, COUNT(*) OVER (PARTITION BY note_id) AS total,
			ROW_NUMBER() OVER (PARTITION BY note_id ORDER BY day DESC, kind DESC, ref DESC) AS newest
		FROM agent_note_sources WHERE note_id IN (SELECT id FROM agent_notes `+where+`))
		WHERE ? = 0 OR newest <= ? ORDER BY note_id, day, kind, ref`, append(args[:len(args):len(args)], keep, keep)...)
	if err != nil {
		return nil, fmt.Errorf("notebook: sources: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var src Source
		var total int
		if err := rows.Scan(&id, &src.Kind, &src.Ref, &src.Day, &total); err != nil {
			return nil, fmt.Errorf("notebook: sources: %w", err)
		}
		n := &out[at[id]]
		n.Sources = append(n.Sources, src)
		n.leftOut = total - len(n.Sources)
	}
	return out, rows.Err()
}

func optionalTime(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t, err := db.ParseTime(v.String)
	if err != nil {
		return nil
	}
	return &t
}

func storedTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return db.FormatTime(*t)
}

func storedText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// put writes a note and its sources as they are: a new one when its id is 0 or below.
func put(ctx context.Context, tx *sql.Tx, n *Note) error {
	var id any
	if n.ID > 0 {
		id = n.ID
	}
	err := tx.QueryRowContext(ctx, `INSERT INTO agent_notes (`+noteColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET subject = excluded.subject, text = excluded.text, kind = excluded.kind, state = excluded.state,
			written_by = excluded.written_by, pinned = excluded.pinned, confirmed_by = excluded.confirmed_by,
			confirmed_at = excluded.confirmed_at, person_at = excluded.person_at, seen = excluded.seen,
			first_seen = excluded.first_seen, last_seen = excluded.last_seen, every_s = excluded.every_s,
			archived_at = excluded.archived_at, why_archived = excluded.why_archived, created_at = excluded.created_at,
			updated_at = excluded.updated_at, version = excluded.version
		RETURNING id`,
		id, n.Subject, n.Text, n.Kind, n.State, n.WrittenBy, n.Pinned, storedText(n.ConfirmedBy), storedTime(n.ConfirmedAt),
		storedTime(n.PersonAt), n.Seen, storedText(n.FirstSeen), storedText(n.LastSeen), n.EveryS, storedTime(n.ArchivedAt),
		storedText(n.WhyArchived), db.FormatTime(n.CreatedAt), db.FormatTime(n.UpdatedAt), n.Version).Scan(&n.ID)
	if err != nil {
		return fmt.Errorf("notebook: write note: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_note_sources WHERE note_id = ?`, n.ID); err != nil {
		return fmt.Errorf("notebook: write sources: %w", err)
	}
	for _, src := range n.Sources {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (?, ?, ?, ?)`,
			n.ID, src.Kind, src.Ref, src.Day); err != nil {
			return fmt.Errorf("notebook: write sources: %w", err)
		}
	}
	return nil
}

// Filter narrows List; an empty field is any.
type Filter struct {
	Subject string
	State   string
}

// List returns the notes, by subject and then as written.
func (s *Store) List(ctx context.Context, f Filter) ([]Note, error) {
	return load(ctx, s.db.Read(), `WHERE (? = '' OR subject = ?) AND (? = '' OR state = ?)`, `subject, id`,
		f.Subject, f.Subject, f.State, f.State)
}

// Get returns one note.
func (s *Store) Get(ctx context.Context, id int64) (Note, error) {
	ns, err := load(ctx, s.db.Read(), `WHERE id = ?`, `id`, id)
	if err != nil {
		return Note{}, err
	}
	if len(ns) == 0 {
		return Note{}, ErrNotFound
	}
	return ns[0], nil
}

// Write keeps a note a person wrote: settled and confirmed by them, since it is their word.
func (s *Store) Write(ctx context.Context, by string, in Note) (Note, error) {
	in.Text = strings.TrimSpace(in.Text)
	if c := kindCode(in.Kind, in.EveryS); c != "" {
		return Note{}, Code(c)
	}
	if c := textCode(in.Text); c != "" {
		return Note{}, Code(c)
	}
	now := s.clock.Now()
	n := Note{Subject: in.Subject, Text: in.Text, Kind: in.Kind, EveryS: in.EveryS, State: Settled, WrittenBy: ByPerson,
		ConfirmedBy: by, ConfirmedAt: &now, PersonAt: &now, CreatedAt: now, UpdatedAt: now, Version: 1}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		ok, err := exists(ctx, tx, n.Subject)
		if err != nil {
			return err
		}
		if !ok {
			return Code("unknown_subject")
		}
		if err := room(ctx, tx, n.Subject); err != nil {
			return err
		}
		return put(ctx, tx, &n)
	})
	if err != nil {
		return Note{}, err
	}
	return n, nil
}

// room says, as a Code, when the subject or the notebook has no place for one more live note.
func room(ctx context.Context, tx *sql.Tx, subject string) error {
	var inSubject, all int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE subject = ?), COUNT(*) FROM agent_notes WHERE state <> 'archived'`,
		subject).Scan(&inSubject, &all); err != nil {
		return fmt.Errorf("notebook: count: %w", err)
	}
	if inSubject >= MaxPerSubject {
		return Code("subject_full")
	}
	if all >= MaxNotes {
		return Code("notebook_full")
	}
	return nil
}

// change applies a person's change to one note, which is theirs from then on for Undo.
func (s *Store) change(ctx context.Context, id int64, fn func(tx *sql.Tx, n *Note, now time.Time) error) (Note, error) {
	var n Note
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		ns, err := load(ctx, tx, `WHERE id = ?`, `id`, id)
		if err != nil {
			return err
		}
		if len(ns) == 0 {
			return ErrNotFound
		}
		n = ns[0]
		now := s.clock.Now()
		if err := fn(tx, &n, now); err != nil {
			return err
		}
		n.PersonAt, n.UpdatedAt = &now, now
		n.Version++
		return put(ctx, tx, &n)
	})
	if err != nil {
		return Note{}, err
	}
	return n, nil
}

// Edit replaces a note's text with a person's, who then answers for it: written by a person,
// confirmed by them. version is the one the person read.
func (s *Store) Edit(ctx context.Context, by string, id, version int64, text string) (Note, error) {
	text = strings.TrimSpace(text)
	if c := textCode(text); c != "" {
		return Note{}, Code(c)
	}
	return s.change(ctx, id, func(_ *sql.Tx, n *Note, now time.Time) error {
		if n.Version != version {
			return ErrVersionConflict
		}
		if n.State == Archived {
			return Code("note_archived")
		}
		n.Text, n.WrittenBy, n.State, n.ConfirmedBy, n.ConfirmedAt = text, ByPerson, Settled, by, &now
		return nil
	})
}

// Confirm settles a note on a person's word. version is the one the person read: the text they
// confirm is the text they saw. An archived note is brought back, when its subject exists and there
// is room for it: the way for a person to undo what the rules of age did to a note.
func (s *Store) Confirm(ctx context.Context, by string, id, version int64) (Note, error) {
	return s.change(ctx, id, func(tx *sql.Tx, n *Note, now time.Time) error {
		if n.Version != version {
			return ErrVersionConflict
		}
		if n.State == Archived {
			if ok, err := exists(ctx, tx, n.Subject); err != nil {
				return err
			} else if !ok {
				return Code("unknown_subject")
			}
			if err := room(ctx, tx, n.Subject); err != nil {
				return err
			}
			n.ArchivedAt, n.WhyArchived = nil, ""
		}
		n.State, n.ConfirmedBy, n.ConfirmedAt = Settled, by, &now
		return nil
	})
}

// Pin keeps a note from every night and every rule of age, or lets it go again. version is the one
// the person read.
func (s *Store) Pin(ctx context.Context, id, version int64, pinned bool) (Note, error) {
	return s.change(ctx, id, func(_ *sql.Tx, n *Note, _ time.Time) error {
		if n.Version != version {
			return ErrVersionConflict
		}
		if n.State == Archived {
			return Code("note_archived")
		}
		n.Pinned = pinned
		return nil
	})
}

// Delete removes a note and its sources.
func (s *Store) Delete(ctx context.Context, id int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM agent_notes WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("notebook: delete: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// exists says whether a subject is still in the inventory: a host by name, a check by id, a label
// some host carries, or the installation.
func exists(ctx context.Context, tx *sql.Tx, subject string) (bool, error) {
	if !subjectForm.MatchString(subject) {
		return false, nil
	}
	kind, rest, _ := strings.Cut(subject, ":")
	var q string
	var args []any
	switch kind {
	case Installation:
		return true, nil
	case "host":
		q, args = `SELECT COUNT(*) FROM hosts WHERE name = ?`, []any{rest}
	case "check":
		id, _ := strconv.ParseInt(strings.SplitN(rest, "/", 2)[0], 10, 64)
		q, args = `SELECT COUNT(*) FROM checks WHERE id = ?`, []any{id}
	default: // label
		k, v, _ := strings.Cut(rest, "=")
		q, args = `SELECT COUNT(*) FROM hosts, json_each(hosts.labels) WHERE json_each.key = ? AND json_each.value = ?`, []any{k, v}
	}
	var n int
	if err := tx.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return false, fmt.Errorf("notebook: subject %s: %w", subject, err)
	}
	return n > 0, nil
}

// days is the distinct days of the sources, in order.
func days(srcs []Source) []string {
	var out []string
	for _, s := range srcs {
		out = append(out, s.Day)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
