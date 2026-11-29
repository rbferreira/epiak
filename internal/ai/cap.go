// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"database/sql"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// The monthly token cap (spec 015). The month is the calendar month in the installation's time
// zone, UTC when it has none; what it counts is every token recorded in ai_calls that month.
const (
	// WarnPercent is the share of the cap at which the warning starts.
	WarnPercent = 80
	// ReasonCapReached is why an automatic call was skipped.
	ReasonCapReached = "cap_reached"
	// MaxCap bounds the cap so the arithmetic stays far from overflow.
	MaxCap = int64(1_000_000_000_000)
)

// Cap states.
const (
	CapNone    = "none"    // no cap set
	CapOK      = "ok"      // under 80%
	CapWarning = "warning" // 80% or more, under the cap
	CapReached = "reached" // the cap or more
)

// CapStatus is the cap against this month's use.
type CapStatus struct {
	MonthlyTokens int64     `json:"monthly_tokens"` // 0: no cap
	Used          int64     `json:"used"`
	Percent       int       `json:"percent"` // whole percent of the cap, 0 with no cap
	State         string    `json:"state"`
	Month         string    `json:"month"`
	ResetsAt      time.Time `json:"resets_at"`
	Version       int64     `json:"version"`
}

func (s *Store) location() *time.Location {
	if s.Location != nil {
		if l := s.Location(); l != nil {
			return l
		}
	}
	return time.UTC
}

// MonthBounds is the calendar month holding now in loc: its first instant and the next month's.
func MonthBounds(now time.Time, loc *time.Location) (from, to time.Time) {
	n := now.In(loc)
	from = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, loc)
	return from, from.AddDate(0, 1, 0)
}

func levelOf(state string) int {
	switch state {
	case CapReached:
		return 100
	case CapWarning:
		return WarnPercent
	}
	return 0
}

// capState says where used stands against cap.
func capState(cap, used int64) (string, int) {
	if cap <= 0 {
		return CapNone, 0
	}
	pct := int(min(used*100/cap, 1_000_000))
	switch {
	case used >= cap:
		return CapReached, pct
	case used*100 >= cap*WarnPercent:
		return CapWarning, pct
	}
	return CapOK, pct
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) capStatus(ctx context.Context, q queryer) (CapStatus, string, int, error) {
	from, to := MonthBounds(s.Clock.Now(), s.location())
	st := CapStatus{Month: from.Format("2006-01"), ResetsAt: to}
	var month string
	var level int
	if err := q.QueryRowContext(ctx, `SELECT monthly_tokens, version, notified_month, notified_level FROM ai_cap WHERE id = 1`).
		Scan(&st.MonthlyTokens, &st.Version, &month, &level); err != nil {
		return st, "", 0, err
	}
	if err := q.QueryRowContext(ctx, `SELECT IFNULL(SUM(tokens_in + tokens_out), 0) FROM ai_calls WHERE at >= ? AND at < ?`,
		db.FormatTime(from), db.FormatTime(to)).Scan(&st.Used); err != nil {
		return st, "", 0, err
	}
	st.State, st.Percent = capState(st.MonthlyTokens, st.Used)
	return st, month, level, nil
}

// Cap is the cap against what this month has used.
func (s *Store) Cap(ctx context.Context) (CapStatus, error) {
	st, _, _, err := s.capStatus(ctx, s.DB.Read())
	return st, err
}

// SetCap sets the cap (0 removes it) at its current version. Raising or removing it re-arms the
// announcements: what is announced from here is only what use crosses afterwards.
func (s *Store) SetCap(ctx context.Context, tokens, version int64, by string) (CapStatus, error) {
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.SetCapTx(ctx, tx, tokens, version, by) }); err != nil {
		return CapStatus{}, err
	}
	return s.Cap(ctx)
}

// SetCapTx is SetCap inside the caller's transaction, for the configuration import.
func (s *Store) SetCapTx(ctx context.Context, tx *sql.Tx, tokens, version int64, by string) error {
	if tokens < 0 || tokens > MaxCap {
		return fieldErr("monthly_tokens", "out_of_range", map[string]any{"min": 0, "max": MaxCap})
	}
	var cur int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM ai_cap WHERE id = 1`).Scan(&cur); err != nil {
		return err
	}
	if cur != version {
		return ErrVersionConflict
	}
	_, err := tx.ExecContext(ctx, `UPDATE ai_cap SET monthly_tokens = ?, version = version + 1, updated_at = ?, updated_by = ? WHERE id = 1`,
		tokens, db.FormatTime(s.Clock.Now()), by)
	if err != nil {
		return err
	}
	st, _, _, err := s.capStatus(ctx, tx)
	if err != nil {
		return err
	}
	// Silent: the person who changed the cap is looking at where it stands.
	_, err = tx.ExecContext(ctx, `UPDATE ai_cap SET notified_month = ?, notified_level = ? WHERE id = 1`, st.Month, levelOf(st.State))
	return err
}

// CapCrossed returns the level (80 or 100) this month's use has newly reached, once per level and
// month, and 0 when there is nothing new to announce. It is called after every recorded call.
func (s *Store) CapCrossed(ctx context.Context) (int, CapStatus, error) {
	var level int
	var st CapStatus
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var month string
		var done int
		var err error
		if st, month, done, err = s.capStatus(ctx, tx); err != nil {
			return err
		}
		want := levelOf(st.State)
		if month != st.Month {
			done = 0 // a new month starts again
		}
		if want <= done {
			return nil
		}
		level = want
		_, err = tx.ExecContext(ctx, `UPDATE ai_cap SET notified_month = ?, notified_level = ? WHERE id = 1`, st.Month, want)
		return err
	})
	return level, st, err
}

// CapReachedNow reports whether the cap is set and used up; a failure to tell is "no", so a
// broken read never silences the features.
func (s *Store) CapReachedNow(ctx context.Context) bool {
	st, err := s.Cap(ctx)
	return err == nil && st.State == CapReached
}
