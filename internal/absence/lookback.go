// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package absence

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
)

// The look back (spec 111, User Story 1.4): while Epiak runs, every scheduled check run writes a
// sample of its seconds series, so a stretch in which no check has a sample is a stretch Epiak was
// away. The first start with this version walks the raw data once and records those stretches.
const (
	// MinStretch is the shortest stretch recorded: a check's own spacing and the scheduler's
	// jitter stay under it.
	MinStretch = 2 * time.Minute
	// LookBackLimit bounds the whole walk; at the limit it records what it found.
	LookBackLimit = 2 * time.Minute
	// window is the raw data read by one query: a few hours at most, as query.Engine.Samples asks.
	window = 2 * time.Hour
)

// Span is the stretch between two consecutive samples, in Unix milliseconds.
type Span struct{ Start, End int64 }

// Gaps returns the stretches between consecutive times that are an absence: longer than minGap, and
// longer than twice the spacing of the samples on either side of it, so the ordinary spacing of a
// sparse series (one check an hour) is never taken for one whatever minGap says. times must be
// sorted; repeats are allowed. Nothing before the first time or after the last is a gap: before the
// first sample the installation may not have existed.
func Gaps(times []int64, minGap time.Duration) []Span {
	times = slices.Compact(slices.Clone(times))
	var out []Span
	for i := 1; i < len(times); i++ {
		gap := times[i] - times[i-1]
		if gap <= minGap.Milliseconds() {
			continue
		}
		var around int64 // the widest spacing next to the gap
		if i >= 2 {
			around = times[i-1] - times[i-2]
		}
		if i+1 < len(times) {
			around = max(around, times[i+1]-times[i])
		}
		if gap > 2*around {
			out = append(out, Span{times[i-1], times[i]})
		}
	}
	return out
}

// Sampler reads the raw samples a range selector names: query.Engine.
type Sampler interface {
	Samples(ctx context.Context, selector string, ts time.Time) ([]query.Series, error)
}

// LookBack finds the absences of before this version in the check series, once.
type LookBack struct {
	DB      *db.DB
	Samples Sampler
	// Oldest is the time of the oldest raw sample; false when there is none. Only raw data is read:
	// rollups have one point per bucket, which would look like gaps.
	Oldest func() (time.Time, bool)
	Limit  time.Duration // LookBackLimit when zero
}

// Outcome is what one look back did.
type Outcome struct {
	Ran      bool // false: it had run before
	Found    int  // absences recorded
	Queries  int
	Took     time.Duration
	Complete bool // it reached now before its time ran out
}

// Run looks back from the oldest raw sample to now, unless it ran before. It marks itself done when
// it reaches now or runs out of time (recording what it found until then); a failure, or a stop of
// Epiak while it runs, marks nothing, and the next start looks again.
func (l *LookBack) Run(ctx context.Context, now time.Time) (Outcome, error) {
	began := time.Now()
	var out Outcome
	var done int
	err := l.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM absence_lookback`).Scan(&done)
	if err != nil || done > 0 {
		return out, err
	}
	out.Ran = true
	// The checks the server schedules: an agent's local checks may reach it late.
	var shortest sql.NullInt64
	if err := l.DB.Read().QueryRowContext(ctx, `SELECT MIN(c.interval_s) FROM checks c LEFT JOIN hosts h ON h.id = c.host_id
		WHERE c.enabled = 1 AND IFNULL(h.disabled, 0) = 0 AND c.type != 'local'`).Scan(&shortest); err != nil {
		return out, fmt.Errorf("absence: %w", err)
	}
	oldest, ok := l.Oldest()
	if !shortest.Valid || !ok || !oldest.Before(now) {
		out.Complete = true
		return out, l.markDone(ctx, 0)
	}
	minGap := max(MinStretch, 2*time.Duration(shortest.Int64)*time.Second)
	limit := l.Limit
	if limit <= 0 {
		limit = LookBackLimit
	}
	walk, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	sel := fmt.Sprintf(`%s{type!="local"}[%ds]`, checks.MetricSeconds, int64(window.Seconds()))
	var spans []Span
	var last, before int64 // the last sample seen and the one before it; 0 before the first
	var walkErr error
	for end := oldest.Add(window - time.Millisecond); ; end = end.Add(window) {
		if end.After(now) {
			end = now
		}
		series, err := l.Samples.Samples(walk, sel, end)
		out.Queries++
		if err != nil {
			walkErr = err
			break
		}
		var times []int64
		if before != 0 {
			times = append(times, before) // the spacing before a gap that starts at the window's edge
		}
		if last != 0 {
			times = append(times, last)
		}
		for _, s := range series {
			for _, t := range s.Times {
				if t > last {
					times = append(times, t)
				}
			}
		}
		slices.Sort(times)
		spans = append(spans, Gaps(times, minGap)...)
		if n := len(times); n > 0 {
			if n > 1 && times[n-2] != times[n-1] {
				before = times[n-2]
			}
			last = times[n-1]
		}
		if !end.Before(now) {
			out.Complete = true
			break
		}
	}
	out.Took = time.Since(began)
	switch {
	case ctx.Err() != nil: // Epiak is stopping: the next start looks again
		return out, ctx.Err()
	case walkErr != nil && walk.Err() == nil:
		// A failure, not the time running out: nothing is recorded and nothing is marked, so the
		// next start looks again (the walk is cheap, and a store still opening is a passing thing).
		return out, fmt.Errorf("absence: looking back: %w", walkErr)
	}
	n, err := l.record(ctx, spans, oldest, now)
	if err != nil {
		return out, err
	}
	out.Found = n
	return out, l.markDone(ctx, n)
}

// record stores the spans as found absences, leaving out any that overlaps an absence already
// recorded (the one this start recorded, which covers its own stretch better).
func (l *LookBack) record(ctx context.Context, spans []Span, from, to time.Time) (int, error) {
	have, err := List(ctx, l.DB, from, to, 100_000)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range spans {
		a := Absence{Start: time.UnixMilli(s.Start).UTC(), End: time.UnixMilli(s.End).UTC(), How: Found}
		if slices.ContainsFunc(have, func(h Absence) bool { return a.Start.Before(h.End) && a.End.After(h.Start) }) {
			continue
		}
		if err := Record(ctx, l.DB, a); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (l *LookBack) markDone(ctx context.Context, found int) error {
	err := l.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO absence_lookback (id, done_at, found) VALUES (1, ?, ?) ON CONFLICT (id) DO NOTHING`,
			db.FormatTime(time.Now()), found)
		return err
	})
	if err != nil {
		return fmt.Errorf("absence: %w", err)
	}
	return nil
}
