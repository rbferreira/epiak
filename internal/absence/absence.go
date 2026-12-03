// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package absence remembers when Epiak itself was away (spec 111). While Epiak is not running it
// measures nothing: that time is not up and not down, it is missing. Every start records the
// absence that ends with it, from when the run before stopped (or was last known alive), and the
// first start with this version looks back once over the check series for the older ones.
package absence

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/lifecycle"
)

// How an absence ended.
const (
	Clean   = "clean"   // Epiak was stopped: an upgrade, a restart by a person
	Unclean = "unclean" // the run before did not stop cleanly: a crash, a kill, a power cut
	Found   = "found"   // found in the check series by the look back; nothing says it was clean
)

// Absence is a stretch of time in which Epiak was not running.
type Absence struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	How   string    `json:"how"`
}

// Seconds is how long the absence lasted.
func (a Absence) Seconds() float64 { return a.End.Sub(a.Start).Seconds() }

// FromStart is the absence a start records, given what lifecycle.Start said of the run before it.
// There is none on the first start ever, or when the start cannot tell when the run before ended.
func FromStart(prev lifecycle.Previous, now time.Time) (Absence, bool) {
	if prev.Since.IsZero() || !now.After(prev.Since) {
		return Absence{}, false
	}
	how := Clean
	if !prev.Clean {
		how = Unclean
	}
	return Absence{Start: prev.Since, End: now, How: how}, true
}

// Record stores a; an absence with the same start is kept as it was.
func Record(ctx context.Context, d *db.DB, a Absence) error {
	if !a.End.After(a.Start) {
		return nil
	}
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO absences (started_at, ended_at, how) VALUES (?, ?, ?)
			ON CONFLICT (started_at) DO UPDATE SET ended_at = MAX(ended_at, excluded.ended_at)`,
			db.FormatTime(a.Start), db.FormatTime(a.End), a.How)
		return err
	})
	if err != nil {
		return fmt.Errorf("absence: %w", err)
	}
	return nil
}

// List returns the absences that overlap (from, to), newest first, at most limit.
func List(ctx context.Context, d *db.DB, from, to time.Time, limit int) ([]Absence, error) {
	rows, err := d.Read().QueryContext(ctx, `SELECT started_at, ended_at, how FROM absences
		WHERE started_at < ? AND ended_at > ? ORDER BY started_at DESC LIMIT ?`, db.FormatTime(to), db.FormatTime(from), limit)
	if err != nil {
		return nil, fmt.Errorf("absence: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Absence{}
	for rows.Next() {
		var start, end string
		var a Absence
		if err := rows.Scan(&start, &end, &a.How); err != nil {
			return nil, fmt.Errorf("absence: %w", err)
		}
		if a.Start, err = db.ParseTime(start); err != nil {
			return nil, err
		}
		if a.End, err = db.ParseTime(end); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
