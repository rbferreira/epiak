// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package cause finds an incident's probable cause by rules when it opens (spec 010, research R5):
// dependencies that failed first, incidents nearby, configuration changes and metrics out of their
// seven-day range. It needs no AI; a model, when one is set, writes its own text on top.
package cause

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Kinds of candidate. Their rank is Finder.Find's.
const (
	Dependency = "dependency"
	Nearby     = "nearby"
	Change     = "change"
	Event      = "event" // a reboot or an OOM kill on the machine (spec 087)
	Metric     = "metric"
)

// MaxCandidates is how many candidates an incident keeps.
const MaxCandidates = 5

// MaxModelText is the most characters of the model's cause (research R7).
const MaxModelText = 600

// Candidate is one fact that may explain an incident. Params hold the facts a sentence is made of,
// never the sentence, so each reader gets it in their own language (data-model.md).
type Candidate struct {
	Kind   string            `json:"kind"`
	At     time.Time         `json:"at"`
	Params map[string]string `json:"params"`
	Ref    string            `json:"ref"`
	Series string            `json:"series,omitempty"`
	Value  *float64          `json:"value,omitempty"`
	Low    *float64          `json:"low,omitempty"`
	High   *float64          `json:"high,omitempty"`
}

// Cause is an incident's probable cause: the rules' candidates and, when a model wrote one, its text.
type Cause struct {
	IncidentID int64       `json:"-"`
	FoundAt    time.Time   `json:"found_at"`
	Candidates []Candidate `json:"candidates"`
	ModelText  *string     `json:"model_text"`
	Model      *string     `json:"model"`
	ModelAt    *time.Time  `json:"model_at"`
	// ModelSkipped is why the model was not asked ("cap_reached"), or why its answer could not be
	// used ("bad_answer", spec 090); nil when it was or no one tried.
	ModelSkipped *string `json:"model_skipped"`
	// ModelAnswer is the model's cited answer as package ai stores it (spec 090); nil before it or
	// for a cause written before spec 090.
	ModelAnswer json.RawMessage `json:"-"`
}

// Authors of a probable cause, rated apart (spec 090).
const (
	OfRules = "rules"
	OfModel = "model"
)

// Rating is a person's verdict on the probable cause shown.
type Rating struct {
	Of      string    `json:"of"` // rules or model
	Verdict string    `json:"verdict"`
	Source  string    `json:"source"`
	RatedBy string    `json:"rated_by"`
	RatedAt time.Time `json:"rated_at"`
}

// ErrNotFound means the incident has no probable cause.
var ErrNotFound = errors.New("cause: not found")

// Store keeps the causes and ratings.
type Store struct {
	DB    *db.DB
	Clock clock.Clock

	mu      sync.Mutex
	waiters map[int64][]chan struct{}
}

// Save stores an incident's candidates once; a second Save for the same incident changes nothing
// (FR-015). Waiters are woken.
func (s *Store) Save(ctx context.Context, c Cause) error {
	if len(c.Candidates) > MaxCandidates {
		c.Candidates = c.Candidates[:MaxCandidates]
	}
	if c.Candidates == nil {
		c.Candidates = []Candidate{}
	}
	b, err := json.Marshal(c.Candidates)
	if err != nil {
		return err
	}
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_causes (incident_id, found_at, candidates) VALUES (?, ?, ?)
			ON CONFLICT (incident_id) DO NOTHING`, c.IncidentID, db.FormatTime(c.FoundAt), string(b))
		return err
	})
	s.wake(c.IncidentID)
	return err
}

// Get returns an incident's cause.
func (s *Store) Get(ctx context.Context, id int64) (Cause, error) {
	var (
		c                    = Cause{IncidentID: id}
		found, cands         string
		text, model, modelAt sql.NullString
		skipped, answer      sql.NullString
	)
	err := s.DB.Read().QueryRowContext(ctx, `SELECT found_at, candidates, model_text, model, model_at, model_skipped, model_answer
		FROM incident_causes WHERE incident_id = ?`, id).Scan(&found, &cands, &text, &model, &modelAt, &skipped, &answer)
	if errors.Is(err, sql.ErrNoRows) {
		return Cause{}, ErrNotFound
	}
	if err != nil {
		return Cause{}, err
	}
	if c.FoundAt, err = db.ParseTime(found); err != nil {
		return Cause{}, err
	}
	if err := json.Unmarshal([]byte(cands), &c.Candidates); err != nil {
		return Cause{}, err
	}
	if text.Valid {
		c.ModelText, c.Model = &text.String, &model.String
		if t, err := db.ParseTime(modelAt.String); err == nil {
			c.ModelAt = &t
		}
	}
	if skipped.Valid && skipped.String != "" {
		c.ModelSkipped = &skipped.String
	}
	if answer.Valid && answer.String != "" {
		c.ModelAnswer = json.RawMessage(answer.String)
	}
	return c, nil
}

// GetMany returns the causes of several incidents with one query; an incident without one is
// absent from the map. It serves lists (the overview) that would otherwise ask once per row.
func (s *Store) GetMany(ctx context.Context, ids []int64) (map[int64]Cause, error) {
	out := make(map[int64]Cause, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT incident_id, found_at, candidates, model_text, model
		FROM incident_causes WHERE incident_id IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			c            Cause
			found, cands string
			text, model  sql.NullString
		)
		if err := rows.Scan(&c.IncidentID, &found, &cands, &text, &model); err != nil {
			return nil, err
		}
		if c.FoundAt, err = db.ParseTime(found); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cands), &c.Candidates); err != nil {
			return nil, err
		}
		if text.Valid {
			c.ModelText, c.Model = &text.String, &model.String
		}
		out[c.IncidentID] = c
	}
	return out, rows.Err()
}

// SetModelSkipped says why the model was not asked for an incident's cause (spec 015).
func (s *Store) SetModelSkipped(ctx context.Context, id int64, reason string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE incident_causes SET model_skipped = ? WHERE incident_id = ? AND model_text IS NULL`, reason, id)
		return err
	})
}

// SetModelText stores the model's cause, cut at a sentence end past MaxModelText.
func (s *Store) SetModelText(ctx context.Context, id int64, text, model string) error {
	text = Clip(strings.TrimSpace(text), MaxModelText)
	if text == "" {
		return errors.New("cause: empty model text")
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE incident_causes SET model_text = ?, model = ?, model_at = ? WHERE incident_id = ?`,
			text, model, db.FormatTime(s.Clock.Now()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// SetModelAnswer stores the model's cited answer (spec 090): its summary as the model's text, which
// messages and the context document carry, and the whole answer for the page.
func (s *Store) SetModelAnswer(ctx context.Context, id int64, summary string, answer []byte, model string) error {
	summary = Clip(strings.TrimSpace(summary), MaxModelText)
	if summary == "" {
		return errors.New("cause: empty model text")
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE incident_causes SET model_text = ?, model = ?, model_at = ?, model_answer = ?,
			model_skipped = NULL WHERE incident_id = ?`, summary, model, db.FormatTime(s.Clock.Now()), string(answer), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// Clip cuts text to at most n characters, at the last sentence end inside the limit when there is
// one, otherwise at the last space.
func Clip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	r := []rune(text)[:n]
	cut := string(r)
	if i := strings.LastIndexAny(cut, ".!?"); i > n/3 {
		return cut[:i+1]
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		return strings.TrimRight(cut[:i], " ,;:") + "…"
	}
	return cut
}

// Wait returns the incident's cause as soon as it is stored, or ErrNotFound at until.
func (s *Store) Wait(ctx context.Context, id int64, until time.Time) (Cause, error) {
	for {
		ch := s.waiter(id)
		c, err := s.Get(ctx, id)
		if !errors.Is(err, ErrNotFound) {
			s.drop(id, ch)
			return c, err
		}
		d := until.Sub(s.Clock.Now())
		if d <= 0 {
			s.drop(id, ch)
			return Cause{}, ErrNotFound
		}
		select {
		case <-ch:
		case <-s.Clock.After(d):
			s.drop(id, ch)
			return s.Get(ctx, id)
		case <-ctx.Done():
			s.drop(id, ch)
			return Cause{}, ctx.Err()
		}
	}
}

func (s *Store) waiter(id int64) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiters == nil {
		s.waiters = map[int64][]chan struct{}{}
	}
	ch := make(chan struct{})
	s.waiters[id] = append(s.waiters[id], ch)
	return ch
}

func (s *Store) drop(id int64, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[id]
	for i, c := range list {
		if c == ch {
			s.waiters[id] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(s.waiters[id]) == 0 {
		delete(s.waiters, id)
	}
}

func (s *Store) wake(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ch := range s.waiters[id] {
		close(ch)
	}
	delete(s.waiters, id)
}

// Rate stores a rating of one author, replacing an earlier one of the same author, and the
// incident event cause_rated.
func (s *Store) Rate(ctx context.Context, id int64, r Rating) error {
	if r.Of != OfModel {
		r.Of = OfRules
	}
	detail, _ := json.Marshal(map[string]string{"verdict": r.Verdict, "source": r.Source, "of": r.Of})
	at := db.FormatTime(r.RatedAt)
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO cause_ratings (incident_id, of, verdict, source, rated_by, rated_at)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (incident_id, of) DO UPDATE SET verdict = excluded.verdict,
			source = excluded.source, rated_by = excluded.rated_by, rated_at = excluded.rated_at`,
			id, r.Of, r.Verdict, r.Source, r.RatedBy, at); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, 'cause_rated', ?, ?)`,
			id, at, r.RatedBy, string(detail))
		return err
	})
}

// Ratings returns an incident's ratings by author; an author nobody rated is absent.
func (s *Store) Ratings(ctx context.Context, id int64) (map[string]Rating, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT of, verdict, source, rated_by, rated_at FROM cause_ratings WHERE incident_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]Rating{}
	for rows.Next() {
		var r Rating
		var at string
		if err := rows.Scan(&r.Of, &r.Verdict, &r.Source, &r.RatedBy, &at); err != nil {
			return nil, err
		}
		if r.RatedAt, err = db.ParseTime(at); err != nil {
			return nil, err
		}
		out[r.Of] = r
	}
	return out, rows.Err()
}

// Rating returns an incident's rating of what is shown first, or ErrNotFound: the model's when
// it was rated, else the rules'.
func (s *Store) Rating(ctx context.Context, id int64) (Rating, error) {
	all, err := s.Ratings(ctx, id)
	if err != nil {
		return Rating{}, err
	}
	if r, ok := all[OfModel]; ok {
		return r, nil
	}
	if r, ok := all[OfRules]; ok {
		return r, nil
	}
	return Rating{}, ErrNotFound
}
