// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
)

// rangeFake answers the backtest's range query with fixed series.
type rangeFake struct {
	series []query.Series
	calls  int
}

func (f *rangeFake) Matrix(_ context.Context, _ string, _, _ time.Time, _ time.Duration) ([]query.Series, error) {
	f.calls++
	return f.series, nil
}

// seriesOf is a series with the given labels whose samples run every step from start.
func seriesOf(labels map[string]string, start time.Time, values ...float64) query.Series {
	s := query.Series{Labels: labels}
	for i, v := range values {
		s.Times = append(s.Times, start.Add(time.Duration(i)*BacktestStep).UnixMilli())
		s.Values = append(s.Values, v)
	}
	return s
}

func TestCountRuns(t *testing.T) {
	zero := 0.0
	cases := []struct {
		name   string
		values []float64
		thr    Threshold
		want   int
	}{
		{"a breach that lasts the duration opens one", []float64{95, 95, 95}, Threshold{Value: 90, Op: ">", ForS: 600, Unit: Percent}, 1},
		{"a breach shorter than the duration opens none", []float64{95, 95, 95}, Threshold{Value: 90, Op: ">", ForS: 1200, Unit: Percent}, 0},
		{"two breaches past the margin open two", []float64{95, 95, 80, 95, 95}, Threshold{Value: 90, Op: ">", Unit: Percent}, 2},
		{"a dip inside the margin keeps the incident open", []float64{95, 89, 95}, Threshold{Value: 90, Op: ">", Unit: Percent}, 1},
		{"a dip below the value resets the duration", []float64{95, 89, 95}, Threshold{Value: 90, Op: ">", ForS: 600, Unit: Percent}, 0},
		{"the less-than comparison with its margin", []float64{5, 5, 11, 13, 5}, Threshold{Value: 10, Op: "<", Unit: Percent}, 2},
		{"no margin: a condition of 0 closes when false again", []float64{1, 0, 1}, Threshold{Value: 0, Op: ">", Margin: &zero}, 2},
	}
	start := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := seriesOf(nil, start, c.values...)
			if got := countRuns(s.Times, s.Values, c.thr, BacktestStep); got != c.want {
				t.Errorf("countRuns = %d, want %d", got, c.want)
			}
		})
	}
}

// A missing step (no sample for a whole step) ends the breach, so the same breach on both sides of
// the gap is two incidents, as a series without data closes one in the evaluator.
func TestCountRunsGap(t *testing.T) {
	start := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	times := []int64{start.UnixMilli(), start.Add(2 * BacktestStep).UnixMilli()}
	if got := countRuns(times, []float64{95, 95}, Threshold{Value: 90, Op: ">", Unit: Percent}, BacktestStep); got != 2 {
		t.Errorf("countRuns across a gap = %d, want 2", got)
	}
}

// backtestEnv is the evaluator of newEnv with a range query and the hosts of two packages.
func backtestEnv(t *testing.T) (*Evaluator, Threshold) {
	t.Helper()
	ev, _, _, _ := newEnv(t)
	ev.Range = &rangeFake{}
	ev.HostOf = func(context.Context) map[string]string {
		return map[string]string{"node-web1": "web1", "node-web2": "web2"}
	}
	ev.PackageOf = func(context.Context) map[string][]string {
		return map[string][]string{"web1": {"linux"}, "web2": {"windows"}}
	}
	ev.Describe = func(string, string) []string { return []string{} }
	ts, err := ev.Store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range ts {
		if th.Name == "Disk usage" {
			return ev, th
		}
	}
	t.Fatal("no Disk usage threshold")
	return nil, Threshold{}
}

func TestBacktestCountsThePackagesHosts(t *testing.T) {
	ev, th := backtestEnv(t)
	now := ev.Clock.Now()
	start := now.Add(-BacktestWindow)
	rf := ev.Range.(*rangeFake)
	rf.series = []query.Series{
		seriesOf(map[string]string{"job": "node-web1"}, start, 95, 95, 95, 95, 95, 95), // web1 has linux: counted, one run
		seriesOf(map[string]string{"job": "node-web2"}, start, 95, 95, 95, 95, 95, 95), // web2 has no linux: not counted
		seriesOf(map[string]string{"host": "web9"}, start, 95, 95, 95, 95, 95, 95),     // no package at all: not counted
	}
	got, err := ev.Backtest(ctx, th)
	if err != nil {
		t.Fatal(err)
	}
	if got.Series != 1 || got.Estimated != 1 {
		t.Errorf("series %d estimated %d, want 1 and 1", got.Series, got.Estimated)
	}
	if got.SeriesTruncated {
		t.Error("not truncated below the series limit")
	}
	if !got.From.Equal(start) || !got.To.Equal(now) {
		t.Errorf("window %v..%v, want %v..%v", got.From, got.To, start, now)
	}
}

func TestBacktestTruncatesAtTheSeriesLimit(t *testing.T) {
	ev, th := backtestEnv(t)
	ev.Describe = nil // no package filter: every series is walked, up to the limit
	start := ev.Clock.Now().Add(-BacktestWindow)
	rf := ev.Range.(*rangeFake)
	for i := range BacktestSeries + 1 {
		rf.series = append(rf.series, seriesOf(map[string]string{"host": fmt.Sprint("h", i)}, start, 95, 95))
	}
	got, err := ev.Backtest(ctx, th)
	if err != nil {
		t.Fatal(err)
	}
	if got.Series != BacktestSeries || !got.SeriesTruncated {
		t.Errorf("series %d truncated %v, want %d and true", got.Series, got.SeriesTruncated, BacktestSeries)
	}
}

func TestBacktestRealIncidents(t *testing.T) {
	ev, th := backtestEnv(t)
	now := ev.Clock.Now()
	rows := []struct {
		root, resolution string
		opened           time.Time
	}{
		{fmt.Sprintf("threshold:%d/aaaa", th.ID), "", now.Add(-24 * time.Hour)},         // counted
		{fmt.Sprintf("threshold:%d/bbbb", th.ID), "resolved", now.Add(-48 * time.Hour)}, // counted
		{fmt.Sprintf("threshold:%d/cccc", th.ID), "merged", now.Add(-72 * time.Hour)},   // merged: not counted
		{fmt.Sprintf("threshold:%d/dddd", th.ID), "", now.Add(-40 * 24 * time.Hour)},    // before the window
		{fmt.Sprintf("threshold:%d/eeee", th.ID+100), "", now.Add(-24 * time.Hour)},     // another threshold
	}
	if err := ev.Store.db.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT INTO incidents (root, root_name, severity, state, opened_at, resolution)
				VALUES (?, 'x', 'high', 'resolved', ?, NULLIF(?, ''))`, r.root, db.FormatTime(r.opened), r.resolution); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := ev.Backtest(ctx, th)
	if err != nil {
		t.Fatal(err)
	}
	if got.Real != 2 {
		t.Errorf("real incidents %d, want 2", got.Real)
	}
}
