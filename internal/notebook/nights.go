// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Missed is the state of a night that did not run; Why says if Epiak was off or came back late.
const Missed = "missed"

// Recorded is a night of the schedule as the clock reads it.
type Recorded struct {
	ID      int64
	Kind    string
	State   string
	Why     string
	DueAt   time.Time // zero when it had none
	EndedAt time.Time
}

// Recent returns the latest nights of the schedule, newest first: a study run now is not one of
// them, since it does not move the schedule.
func (s *Store) Recent(ctx context.Context, n int) ([]Recorded, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT id, kind, state, IFNULL(why, ''), IFNULL(due_at, ''), IFNULL(ended_at, '')
		FROM agent_nights WHERE kind <> 'now' ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("notebook: nights: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Recorded{}
	for rows.Next() {
		var r Recorded
		var due, ended string
		if err := rows.Scan(&r.ID, &r.Kind, &r.State, &r.Why, &due, &ended); err != nil {
			return nil, fmt.Errorf("notebook: nights: %w", err)
		}
		r.DueAt, _ = db.ParseTime(due)
		r.EndedAt, _ = db.ParseTime(ended)
		out = append(out, r)
	}
	return out, rows.Err()
}

// keptNights is how many nights stay written down.
const keptNights = 400

// trim drops the nights past keptNights.
func trim(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM agent_nights WHERE id <= (SELECT MAX(id) FROM agent_nights) - ?`, keptNights)
	return err
}

// Shown is a night as a person reads it.
type Shown struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	Why       string     `json:"why,omitempty"`
	DueAt     *time.Time `json:"due_at,omitempty"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Tokens    int64      `json:"tokens"`
	Counts    Counts     `json:"counts"`
	UndoneBy  string     `json:"undone_by,omitempty"`
	UndoneAt  *time.Time `json:"undone_at,omitempty"`
	CanUndo   bool       `json:"can_undo"`
}

// lastWrote is the night Undo takes: the last that wrote and was not undone.
const lastWrote = `(SELECT MAX(id) FROM agent_nights WHERE state IN ('done', 'partial') AND before IS NOT NULL)`

// Nights returns the latest nights, newest first, those a person asked for too.
func (s *Store) Nights(ctx context.Context, limit int) ([]Shown, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT id, kind, state, IFNULL(why, ''), due_at, started_at, ended_at, tokens, counts,
		IFNULL(undone_by, ''), undone_at, id IS `+lastWrote+` FROM agent_nights ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("notebook: nights: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Shown{}
	for rows.Next() {
		var n Shown
		var due, started, ended, undone sql.NullString
		var counts string
		if err := rows.Scan(&n.ID, &n.Kind, &n.State, &n.Why, &due, &started, &ended, &n.Tokens, &counts, &n.UndoneBy, &undone, &n.CanUndo); err != nil {
			return nil, fmt.Errorf("notebook: nights: %w", err)
		}
		n.DueAt, n.StartedAt, n.EndedAt, n.UndoneAt = optionalTime(due), optionalTime(started), optionalTime(ended), optionalTime(undone)
		_ = json.Unmarshal([]byte(counts), &n.Counts)
		out = append(out, n)
	}
	return out, rows.Err()
}

// Learned are the texts of the notes a night wrote that are in use already, the best seen first.
func (s *Store) Learned(ctx context.Context, night int64) ([]string, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT n.text FROM agent_notes n JOIN agent_nights g ON g.id = ?
		WHERE n.state = 'settled' AND n.written_by = 'agent' AND n.created_at >= g.started_at AND n.created_at <= g.ended_at
		ORDER BY n.seen DESC, n.id LIMIT 10`, night)
	if err != nil {
		return nil, fmt.Errorf("notebook: learned: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, fmt.Errorf("notebook: learned: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Names is what the subjects and the sources of the notes are called now, by "kind:ref": a host's
// name, a check's after its host's, a knowledge entry's title. What is gone is not in it.
func (s *Store) Names(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, q := range []string{
		`SELECT 'host:' || name, name FROM hosts`,
		`SELECT 'check:' || c.id, IFNULL(h.name || '/', '') || c.name FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`,
		`SELECT 'knowledge:' || id, title FROM knowledge_entries
			WHERE id IN (SELECT CAST(ref AS INTEGER) FROM agent_note_sources WHERE kind = 'knowledge')`,
	} {
		if err := func() error {
			rows, err := s.db.Read().QueryContext(ctx, q)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var key, name string
				if err := rows.Scan(&key, &name); err != nil {
					return err
				}
				out[key] = name
			}
			return rows.Err()
		}(); err != nil {
			return nil, fmt.Errorf("notebook: names: %w", err)
		}
	}
	return out, nil
}

// Fail writes down a night that ran and wrote nothing, with the code of why: the agent cannot study,
// or no answer could be used.
func (s *Store) Fail(ctx context.Context, n Night) (Outcome, error) {
	out := Outcome{State: Failed, Why: n.Why, Counts: Counts{Skipped: n.Skipped}, Refused: []Refusal{}}
	counts, _ := json.Marshal(out.Counts)
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `INSERT INTO agent_nights (kind, due_at, started_at, ended_at, state, why, tokens, counts)
			VALUES (?, ?, ?, ?, 'failed', ?, ?, ?) RETURNING id`, n.Kind, instant(n.DueAt), instant(n.StartedAt),
			db.FormatTime(s.clock.Now()), n.Why, n.Tokens, string(counts)).Scan(&out.Night); err != nil {
			return err
		}
		return trim(ctx, tx)
	})
	if err != nil {
		return Outcome{}, fmt.Errorf("notebook: failed night: %w", err)
	}
	return out, nil
}

// Miss writes down a night of the schedule that did not run, with the code of why.
func (s *Store) Miss(ctx context.Context, kind string, due time.Time, why string) (int64, error) {
	var id int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `INSERT INTO agent_nights (kind, due_at, ended_at, state, why) VALUES (?, ?, ?, 'missed', ?) RETURNING id`,
			kind, db.FormatTime(due), db.FormatTime(s.clock.Now()), why).Scan(&id)
	})
	if err != nil {
		return 0, fmt.Errorf("notebook: missed night: %w", err)
	}
	return id, nil
}
