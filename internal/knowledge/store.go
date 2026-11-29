// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Store keeps the entries. The API records the audit log; the store enforces who may do what.
type Store struct {
	DB       *db.DB
	Clock    clock.Clock
	Location func() *time.Location // Epiak's zone, for known issues' end dates; nil is UTC
}

// Actor is who writes: a person's user name, and whether they came with an API token. A token can
// only write drafts (ADR-0015, Who can do what).
type Actor struct {
	Name  string
	Token bool
}

// DrafterName is the name the drafter writes as.
const DrafterName = "epiak"

func (s *Store) today() string {
	loc := time.UTC
	if s.Location != nil {
		loc = s.Location()
	}
	return s.Clock.Now().In(loc).Format(time.DateOnly)
}

// Create adds an entry: confirmed for a person unless they ask for a draft, always a draft for a
// token. A model is named by tokens only, and makes the origin "ai".
func (s *Store) Create(ctx context.Context, a Actor, in Input) (Entry, error) {
	status := Confirmed
	if in.Status == Draft || a.Token {
		status = Draft
	} else if in.Status != "" && in.Status != Confirmed {
		return Entry{}, fieldErr("status", "invalid_choice", map[string]any{"field": "status", "allowed": "draft, confirmed"})
	}
	origin := ByPerson
	if in.Model != "" {
		if !a.Token {
			return Entry{}, fieldErr("model", "knowledge_model_tokens_only", nil)
		}
		origin = ByAI
	}
	if err := in.clean(status == Confirmed); err != nil {
		return Entry{}, err
	}
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.insert(ctx, tx, in, status, origin, "", a.Name)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// insert writes a cleaned input with its subjects and incidents.
func (s *Store) insert(ctx context.Context, tx *sql.Tx, in Input, status, origin, root, by string) (int64, error) {
	now := db.FormatTime(s.Clock.Now())
	fields, _ := json.Marshal(in.Fields)
	var confirmedBy, confirmedAt any
	if status == Confirmed {
		confirmedBy, confirmedAt = by, now
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO knowledge_entries (type, title, body, fields, fields_text, until, status,
		origin, model, root, created_by, created_at, confirmed_by, confirmed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Type, in.Title, in.Body, string(fields), fieldsText(in.Type, in.Fields), until(in), status,
		origin, in.Model, root, by, now, confirmedBy, confirmedAt, now)
	if err != nil {
		return 0, fmt.Errorf("knowledge: insert: %w", err)
	}
	id, _ := res.LastInsertId()
	return id, s.link(ctx, tx, id, in)
}

// until is the known issue's end date, or NULL.
func until(in Input) any {
	if in.Type == KnownIssue && in.Fields["until"] != "" {
		return in.Fields["until"]
	}
	return nil
}

// link replaces an entry's subjects and incidents.
func (s *Store) link(ctx context.Context, tx *sql.Tx, id int64, in Input) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_subjects WHERE entry_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_incidents WHERE entry_id = ?`, id); err != nil {
		return err
	}
	for _, sub := range in.Subjects {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (?, ?)`, id, sub); err != nil {
			return fmt.Errorf("knowledge: subject: %w", err)
		}
	}
	for _, inc := range in.Incidents {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_incidents (entry_id, incident_id) VALUES (?, ?)`, id, inc); err != nil {
			return fmt.Errorf("knowledge: incident: %w", err)
		}
	}
	return nil
}

const entryColumns = `id, type, title, body, fields, status, origin, model, root, created_by, created_at,
	confirmed_by, confirmed_at, updated_by, updated_at, version`

type scanner interface{ Scan(...any) error }

func (s *Store) scan(row scanner) (Entry, error) {
	var e Entry
	var fields, createdAt, updatedAt string
	var confirmedBy, confirmedAt, updatedBy sql.NullString
	err := row.Scan(&e.ID, &e.Type, &e.Title, &e.Body, &fields, &e.Status, &e.Origin, &e.Model, &e.root, &e.CreatedBy,
		&createdAt, &confirmedBy, &confirmedAt, &updatedBy, &updatedAt, &e.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	_ = json.Unmarshal([]byte(fields), &e.Fields)
	if e.Fields == nil {
		e.Fields = map[string]string{}
	}
	e.CreatedAt, _ = db.ParseTime(createdAt)
	e.UpdatedAt, _ = db.ParseTime(updatedAt)
	if confirmedBy.Valid {
		e.ConfirmedBy = &confirmedBy.String
	}
	if confirmedAt.Valid {
		t, _ := db.ParseTime(confirmedAt.String)
		e.ConfirmedAt = &t
	}
	if updatedBy.Valid {
		e.UpdatedBy = &updatedBy.String
	}
	e.Expired = expired(e.Type, e.Fields, s.today())
	e.Subjects, e.Incidents = []string{}, []int64{}
	return e, nil
}

// Get returns one entry, whole.
func (s *Store) Get(ctx context.Context, id int64) (Entry, error) {
	e, err := s.scan(s.DB.Read().QueryRowContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id = ?`, id))
	if err != nil {
		return Entry{}, err
	}
	list := []Entry{e}
	if err := s.fill(ctx, list); err != nil {
		return Entry{}, err
	}
	return list[0], nil
}

// fill loads the subjects and incidents of entries.
func (s *Store) fill(ctx context.Context, list []Entry) error {
	if len(list) == 0 {
		return nil
	}
	at := map[int64]int{}
	ids := make([]any, len(list))
	for i, e := range list {
		at[e.ID], ids[i] = i, e.ID
	}
	in := placeholders(len(ids))
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT entry_id, subject FROM knowledge_subjects WHERE entry_id IN (`+in+`) ORDER BY rowid`, ids...)
	if err != nil {
		return fmt.Errorf("knowledge: subjects: %w", err)
	}
	for rows.Next() {
		var id int64
		var sub string
		if err := rows.Scan(&id, &sub); err != nil {
			_ = rows.Close()
			return err
		}
		list[at[id]].Subjects = append(list[at[id]].Subjects, sub)
	}
	_ = rows.Close()
	rows, err = s.DB.Read().QueryContext(ctx, `SELECT entry_id, incident_id FROM knowledge_incidents WHERE entry_id IN (`+in+`) ORDER BY incident_id`, ids...)
	if err != nil {
		return fmt.Errorf("knowledge: incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, inc int64
		if err := rows.Scan(&id, &inc); err != nil {
			return err
		}
		list[at[id]].Incidents = append(list[at[id]].Incidents, inc)
	}
	return rows.Err()
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// change runs fn on an entry read in the write transaction, after checking its version, and
// increases the version.
func (s *Store) change(ctx context.Context, id, version int64, fn func(tx *sql.Tx, cur Entry) error) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		cur, err := s.scan(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if cur.Version != version {
			return ErrVersionConflict
		}
		if err := fn(tx, cur); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE knowledge_entries SET version = version + 1 WHERE id = ?`, id)
		return err
	})
}

// write sets an entry's content from a cleaned input.
func (s *Store) write(ctx context.Context, tx *sql.Tx, id int64, in Input, by string) error {
	fields, _ := json.Marshal(in.Fields)
	_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET type = ?, title = ?, body = ?, fields = ?, fields_text = ?,
		until = ?, updated_by = ?, updated_at = ? WHERE id = ?`,
		in.Type, in.Title, in.Body, string(fields), fieldsText(in.Type, in.Fields), until(in), by,
		db.FormatTime(s.Clock.Now()), id)
	if err != nil {
		return fmt.Errorf("knowledge: update: %w", err)
	}
	return s.link(ctx, tx, id, in)
}

// Update changes an entry's content and keeps its status. A token may change drafts only.
func (s *Store) Update(ctx context.Context, a Actor, id int64, in Input) (Entry, error) {
	err := s.change(ctx, id, in.Version, func(tx *sql.Tx, cur Entry) error {
		if a.Token && cur.Status != Draft {
			return ErrPeopleOnly
		}
		if err := in.clean(cur.Status == Confirmed); err != nil {
			return err
		}
		return s.write(ctx, tx, id, in, a.Name)
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// Confirm turns a draft into knowledge, with the changes the person made in the same request.
func (s *Store) Confirm(ctx context.Context, a Actor, id int64, in Input) (Entry, error) {
	if a.Token {
		return Entry{}, ErrPeopleOnly
	}
	err := s.change(ctx, id, in.Version, func(tx *sql.Tx, cur Entry) error {
		if cur.Status != Draft {
			return ErrNotDraft
		}
		if err := in.clean(true); err != nil {
			return err
		}
		if err := s.write(ctx, tx, id, in, a.Name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET status = 'confirmed', root = '', confirmed_by = ?,
			confirmed_at = ? WHERE id = ?`, a.Name, db.FormatTime(s.Clock.Now()), id)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// Archive takes a confirmed entry out of retrieval; Restore brings it back.
func (s *Store) Archive(ctx context.Context, a Actor, id, version int64) (Entry, error) {
	return s.setStatus(ctx, a, id, version, Confirmed, Archived, ErrNotConfirmed)
}

// Restore returns an archived entry to confirmed.
func (s *Store) Restore(ctx context.Context, a Actor, id, version int64) (Entry, error) {
	return s.setStatus(ctx, a, id, version, Archived, Confirmed, ErrNotArchived)
}

func (s *Store) setStatus(ctx context.Context, a Actor, id, version int64, from, to string, wrong error) (Entry, error) {
	if a.Token {
		return Entry{}, ErrPeopleOnly
	}
	err := s.change(ctx, id, version, func(tx *sql.Tx, cur Entry) error {
		if cur.Status != from {
			return wrong
		}
		_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET status = ?, updated_by = ?, updated_at = ? WHERE id = ?`,
			to, a.Name, db.FormatTime(s.Clock.Now()), id)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// Discard deletes a draft. Confirmed and archived entries are never deleted.
func (s *Store) Discard(ctx context.Context, a Actor, id, version int64) (Entry, error) {
	if a.Token {
		return Entry{}, ErrPeopleOnly
	}
	var gone Entry
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		cur, err := s.scan(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if cur.Version != version {
			return ErrVersionConflict
		}
		if cur.Status != Draft {
			return ErrNotDraft
		}
		gone = cur
		_, err = tx.ExecContext(ctx, `DELETE FROM knowledge_entries WHERE id = ?`, id)
		return err
	})
	return gone, err
}

// DiscardMax is the most drafts one DiscardMany takes (spec 084).
const DiscardMax = 200

// Skipped is a draft DiscardMany left alone, and why: not_draft or not_found.
type Skipped struct {
	ID     int64  `json:"id"`
	Reason string `json:"reason" i18n:"code"`
}

// DiscardMany deletes the drafts listed in one transaction and leaves everything else alone: an
// entry that is confirmed or archived, or does not exist, is reported and kept. It returns the
// drafts it deleted, as they were.
func (s *Store) DiscardMany(ctx context.Context, a Actor, ids []int64) ([]Entry, []Skipped, error) {
	if a.Token {
		return nil, nil, ErrPeopleOnly
	}
	var gone []Entry
	var skipped []Skipped
	seen := map[int64]bool{}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		gone, skipped = nil, nil // a retried transaction starts again
		clear(seen)
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			cur, err := s.scan(tx.QueryRowContext(ctx, `SELECT `+entryColumns+` FROM knowledge_entries WHERE id = ?`, id))
			if errors.Is(err, ErrNotFound) {
				skipped = append(skipped, Skipped{ID: id, Reason: "not_found"})
				continue
			}
			if err != nil {
				return err
			}
			if cur.Status != Draft {
				skipped = append(skipped, Skipped{ID: id, Reason: "not_draft"})
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_entries WHERE id = ?`, id); err != nil {
				return fmt.Errorf("knowledge: discard: %w", err)
			}
			gone = append(gone, cur)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return gone, skipped, nil
}
