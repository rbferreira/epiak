// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
)

// Spec 053: the backtest estimates how many incidents a threshold's values would have opened over
// the last month, from the stored series, and sets the real count beside it.
const (
	BacktestWindow = 30 * 24 * time.Hour
	BacktestStep   = 5 * time.Minute
	BacktestSeries = 300 // series walked at most; a larger answer is truncated and says so
)

// Ranger runs a range query: query.Engine.
type Ranger interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
}

// Backtest is the estimate for one set of values, beside the incidents the threshold really opened
// in the same window.
type Backtest struct {
	From, To        time.Time
	Estimated       int  // incidents the values would have opened (an estimate)
	Real            int  // incidents rooted at the threshold, merged ones left out
	Series          int  // series walked for the estimate
	SeriesTruncated bool // more series than BacktestSeries
}

// Backtest estimates the incidents t's values (its Value, ForS and Margin as given) would have
// opened over BacktestWindow, and counts the real ones. It applies the evaluator's rules to the
// series it watches: host filtering, host overrides (an override's own values replace t's for its
// host, and a disabled host is not counted), and the margin and duration of ADR-0005.
func (ev *Evaluator) Backtest(ctx context.Context, t Threshold) (Backtest, error) {
	if ev.Range == nil {
		return Backtest{}, fmt.Errorf("thresholds: backtest: no range query")
	}
	now := ev.Clock.Now()
	out := Backtest{From: now.Add(-BacktestWindow), To: now}
	series, err := ev.Range.Matrix(ctx, t.Expr, out.From, now, BacktestStep)
	if err != nil {
		return Backtest{}, err
	}
	hosts := map[string]string{}
	if ev.HostOf != nil {
		hosts = ev.HostOf(ctx)
	}
	var pkgOf map[string][]string
	if ev.PackageOf != nil {
		pkgOf = ev.PackageOf(ctx)
	}
	overrides, err := ev.Store.Overrides(ctx)
	if err != nil {
		return Backtest{}, err
	}
	named := false // a package's threshold: its series must belong to a host with the package
	if ev.Describe != nil {
		named = ev.Describe(t.Package, t.Name) != nil
	}
	for _, s := range series {
		if out.Series == BacktestSeries {
			out.SeriesTruncated = true
			break
		}
		host := s.Labels["host"]
		if host == "" {
			host = hosts[s.Labels["job"]]
		}
		if host != "" && ev.Aliases.Current(host) != host {
			continue // the past of a renamed host
		}
		if named && (host == "" || (pkgOf != nil && !slices.Contains(pkgOf[host], t.Package))) {
			continue
		}
		eff := t
		if o, ok := overrides[t.ID][host]; ok && host != "" {
			if eff = o.Apply(t); !eff.Enabled {
				continue
			}
		}
		out.Series++
		out.Estimated += countRuns(s.Times, s.Values, eff, BacktestStep)
	}
	actual, err := ev.Store.countIncidents(ctx, t.ID, out.From, now)
	if err != nil {
		return Backtest{}, err
	}
	out.Real = actual
	return out, nil
}

// countRuns is how many incidents the evaluator would open over one series' samples (Once): a
// breach that holds for t.ForS opens one, and it stays open until the value is back past the
// margin. A sample missing for a whole step ends the breach, as a series without data does.
func countRuns(times []int64, values []float64, t Threshold, step time.Duration) int {
	forDur := time.Duration(t.ForS) * time.Second
	margin := t.EffectiveMargin()
	var pending time.Time // when the breach began; zero when none
	firing := false
	n := 0
	var last time.Time
	for i, ms := range times {
		now := time.UnixMilli(ms)
		if !last.IsZero() && now.Sub(last) > step {
			firing, pending = false, time.Time{}
		}
		last = now
		v := values[i]
		crossed, recovered := v > t.Value, v < t.Value-margin
		if t.Op == "<" {
			crossed, recovered = v < t.Value, v > t.Value+margin
		}
		if margin == 0 {
			recovered = !crossed // a condition of 0 or 1 closes when it is false again
		}
		switch {
		case firing && recovered:
			firing, pending = false, time.Time{}
		case firing:
		case crossed:
			if pending.IsZero() {
				pending = now
			}
			if now.Sub(pending) >= forDur {
				firing = true
				n++
			}
		default:
			pending = time.Time{}
		}
	}
	return n
}

// countIncidents counts the incidents rooted at a threshold's objects that opened in [from, to),
// merged ones left out: they count inside the incident they joined (spec 008, FR-013).
func (s *Store) countIncidents(ctx context.Context, id int64, from, to time.Time) (int, error) {
	prefix := fmt.Sprintf("threshold:%d/", id)
	var n int
	err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents
		WHERE substr(root, 1, ?) = ? AND opened_at >= ? AND opened_at < ? AND IFNULL(resolution, '') != 'merged'`,
		len(prefix), prefix, db.FormatTime(from), db.FormatTime(to)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("thresholds: incidents: %w", err)
	}
	return n, nil
}
