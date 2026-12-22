// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// FeatureUsage is one feature's calls in a period (FR-008).
type FeatureUsage struct {
	Feature   string `json:"feature"`
	Calls     int    `json:"calls"`
	Failed    int    `json:"failed"`
	Skipped   int    `json:"skipped"`
	TokensIn  int64  `json:"tokens_in"`
	TokensOut int64  `json:"tokens_out"`
}

// Failure is the provider's last failure and since when it has been failing.
type Failure struct {
	At           time.Time  `json:"at"`
	Feature      string     `json:"feature"`
	Reason       string     `json:"reason" i18n:"code"`
	FailingSince *time.Time `json:"failing_since"` // nil when a call has succeeded since
}

// Usage is the calls in [from, to) per feature: the features, the host investigations (which the cap
// counts, though they are not in Features) and the Test, in that order.
func Usage(ctx context.Context, d *db.DB, from, to time.Time) ([]FeatureUsage, error) {
	byName := map[string]*FeatureUsage{}
	out := []FeatureUsage{}
	for _, f := range append(append([]string{}, Features...), HostInvestigation, Test) {
		out = append(out, FeatureUsage{Feature: f})
	}
	for i := range out {
		byName[out[i].Feature] = &out[i]
	}
	rows, err := d.Read().QueryContext(ctx, `SELECT feature, outcome, COUNT(*), SUM(tokens_in), SUM(tokens_out) FROM ai_calls
		WHERE at >= ? AND at < ? GROUP BY feature, outcome`, db.FormatTime(from), db.FormatTime(to))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var feature, outcome string
		var n int
		var in, out int64
		if err := rows.Scan(&feature, &outcome, &n, &in, &out); err != nil {
			return nil, err
		}
		u := byName[feature]
		if u == nil {
			continue
		}
		u.TokensIn += in
		u.TokensOut += out
		switch outcome {
		case "done":
			u.Calls += n
		case "failed":
			u.Calls += n
			u.Failed += n
		case "skipped":
			u.Skipped += n
		}
	}
	return out, rows.Err()
}

// LastFailure is the provider's last failed call, nil when none, with the start of the run of
// failures still going on.
func LastFailure(ctx context.Context, d *db.DB) (*Failure, error) {
	var f Failure
	var at string
	err := d.Read().QueryRowContext(ctx, `SELECT at, feature, reason FROM ai_calls WHERE outcome = 'failed' ORDER BY at DESC, id DESC LIMIT 1`).
		Scan(&at, &f.Feature, &f.Reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if f.At, err = db.ParseTime(at); err != nil {
		return nil, err
	}
	var lastDone sql.NullString
	if err := d.Read().QueryRowContext(ctx, `SELECT MAX(at) FROM ai_calls WHERE outcome = 'done'`).Scan(&lastDone); err != nil {
		return nil, err
	}
	if lastDone.Valid && lastDone.String > at {
		return &f, nil // it has worked since
	}
	var first string
	if err := d.Read().QueryRowContext(ctx, `SELECT MIN(at) FROM ai_calls WHERE outcome = 'failed' AND at > ?`,
		lastDone.String).Scan(&first); err != nil {
		return nil, err
	}
	since, err := db.ParseTime(first)
	if err != nil {
		return nil, err
	}
	f.FailingSince = &since
	return &f, nil
}

// Prune deletes call records older than retention (they follow the incidents' history), but never
// those of the month the cap is counting: a retention shorter than the month would take its use
// out of the sum and let the features spend past the cap.
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	from, _ := MonthBounds(s.Clock.Now(), s.location())
	if from.Before(before) {
		before = from
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM ai_calls WHERE at < ?`, db.FormatTime(before))
		return err
	})
}
