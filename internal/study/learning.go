// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/settings"
)

// Learning is the learning mode's settings: off until an administrator turns it on (ADR-0024).
type Learning struct {
	Enabled   bool   `json:"enabled"`
	Hour      int    `json:"hour"`
	Weekday   int    `json:"weekday"`    // of the general study; 0 is Sunday
	MaxTokens int64  `json:"max_tokens"` // of one night
	Guidance  string `json:"guidance" i18n:"external"`
	Version   int64  `json:"version"`

	since time.Time // when it was last turned on
}

// DefaultLearning is what a new installation has.
func DefaultLearning() Learning {
	return Learning{Hour: Default.Hour, Weekday: int(Default.Weekday), MaxTokens: 200_000}
}

// Schedule is what the clock needs of them.
func (l Learning) Schedule() Settings {
	return Settings{On: l.Enabled, Hour: l.Hour, Weekday: time.Weekday(l.Weekday), Since: l.since}
}

// Validate holds each value to its range.
func (l Learning) Validate() error {
	for _, r := range []struct {
		field        string
		v, low, high int64
	}{
		{"hour", int64(l.Hour), 0, 23}, {"weekday", int64(l.Weekday), 0, 6}, {"max_tokens", l.MaxTokens, 10_000, 2_000_000},
		{"guidance", int64(utf8.RuneCountInString(l.Guidance)), 0, 2000},
	} {
		if r.v < r.low || r.v > r.high {
			return &settings.RangeError{Field: r.field, Min: r.low, Max: r.high}
		}
	}
	return nil
}

// LearningStore keeps them.
type LearningStore struct {
	DB    *db.DB
	Clock clock.Clock
}

// Get returns the settings as they are now.
func (s *LearningStore) Get(ctx context.Context) (Learning, error) {
	return readLearning(s.DB.Read().QueryRowContext(ctx, learningQuery))
}

const learningQuery = `SELECT enabled, hour, weekday, max_tokens, guidance, IFNULL(since, ''), version FROM agent_learning WHERE id = 1`

func readLearning(row *sql.Row) (Learning, error) {
	var l Learning
	var since string
	if err := row.Scan(&l.Enabled, &l.Hour, &l.Weekday, &l.MaxTokens, &l.Guidance, &since, &l.Version); err != nil {
		return Learning{}, fmt.Errorf("study: settings: %w", err)
	}
	l.since, _ = db.ParseTime(since)
	return l, nil
}

// Put saves the settings, of which in.Version is the one the caller read.
func (s *LearningStore) Put(ctx context.Context, in Learning, by string) (Learning, error) {
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.PutTx(ctx, tx, in, by) }); err != nil {
		return Learning{}, err
	}
	return s.Get(ctx)
}

// PutTx is Put inside the caller's transaction, for the configuration import.
func (s *LearningStore) PutTx(ctx context.Context, tx *sql.Tx, in Learning, by string) error {
	in.Guidance = strings.TrimSpace(in.Guidance)
	if err := in.Validate(); err != nil {
		return err
	}
	cur, err := readLearning(tx.QueryRowContext(ctx, learningQuery))
	if err != nil {
		return err
	}
	if cur.Version != in.Version {
		return settings.ErrVersionConflict
	}
	now := db.FormatTime(s.Clock.Now())
	_, err = tx.ExecContext(ctx, `UPDATE agent_learning SET since = CASE WHEN ? AND NOT enabled THEN ? ELSE since END, enabled = ?,
		hour = ?, weekday = ?, max_tokens = ?, guidance = ?, version = version + 1, updated_at = ?, updated_by = ? WHERE id = 1`,
		in.Enabled, now, in.Enabled, in.Hour, in.Weekday, in.MaxTokens, in.Guidance, now, by)
	if err != nil {
		return fmt.Errorf("study: settings: %w", err)
	}
	return nil
}
