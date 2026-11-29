// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"github.com/rbferreira/epiak/internal/clock"
)

// Spec 091: the shape that stopped production's rollups. Within one level-0 window, the series
// that sorts first by its labels starts late in the day (a host or a metric that appeared that
// afternoon), and a series that sorts after it has data from the morning. Series are rolled one at
// a time in label order, into one block writer, so the morning sample is appended after an
// afternoon one.
var (
	lateL  = labels.FromStrings("__name__", "a_new_metric", "job", "lab") // sorts first
	earlyL = labels.FromStrings("__name__", "b_old_metric", "job", "lab")
)

// stuckDay is the window production could not build.
var stuckDay = time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)

// writeSeries writes, into one raw block in dir, a sample every 15 s of each series over its own
// span.
func writeSeries(t *testing.T, dir string, spans map[string][2]time.Time, series map[string]labels.Labels) {
	t.Helper()
	lo, hi := int64(1<<62), int64(-1<<62)
	for _, s := range spans {
		lo, hi = min(lo, s[0].UnixMilli()), max(hi, s[1].UnixMilli())
	}
	bw, err := tsdb.NewBlockWriter(quiet(), dir, 2*(hi-lo)+1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bw.Close() }()
	app := bw.Appender(ctx)
	for name, s := range spans {
		for ts := s[0].UnixMilli(); ts < s[1].UnixMilli(); ts += 15_000 {
			if _, err := app.Append(0, series[name], ts, gaugeAt(ts)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := bw.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

// lateStartFixture holds days of raw data from stuckDay on, in which the series sorting first
// starts at 13:00 on stuckDay, and opens the store with D = 15 days, `days` days after stuckDay.
func lateStartFixture(t *testing.T, days int) *fixture {
	t.Helper()
	dir := t.TempDir()
	now := stuckDay.Add(time.Duration(days) * day)
	f := &fixture{clk: clock.NewFake(now), rawDir: filepath.Join(dir, "raw"), archiveDir: filepath.Join(dir, "rollups"), now: now}
	if err := os.MkdirAll(f.rawDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSeries(t, f.rawDir, map[string][2]time.Time{
		"late":  {stuckDay.Add(13 * time.Hour), now},
		"early": {stuckDay, now},
	}, map[string]labels.Labels{"late": lateL, "early": earlyL})
	f.open(t)
	return f
}

// TestLateFirstSeriesRollsUp reproduces production's "rollup run failed": before the fix,
// RollupOnce returned exactly
// "store: level 0 window 2026-11-13T00:00:00Z: store: rollup append: out of bounds".
func TestLateFirstSeriesRollsUp(t *testing.T) {
	f := lateStartFixture(t, 17)
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatalf("rollup run failed: %v", err)
	}
	if !f.s.arch.Has(0, stuckDay) {
		t.Fatal("the window of 2026-11-13 is not built")
	}
	// Both series are in the window, the morning one from its first minute.
	if got := blockPoints(t, f.s, 0, stuckDay, earlyL, StatMax); got != 1440 {
		t.Errorf("morning series: %d points, want 1440", got)
	}
	if got := blockPoints(t, f.s, 0, stuckDay, lateL, StatMax); got != 660 {
		t.Errorf("afternoon series: %d points, want 660", got)
	}
}

// blockPoints counts the samples of one stat of a series in the level-k block of window ws.
func blockPoints(t *testing.T, s *Store, k int, ws time.Time, base labels.Labels, stat string) int {
	t.Helper()
	b := s.arch.get(k, ws)
	if b == nil {
		t.Fatalf("no level-%d block for %s", k, ws)
	}
	q, err := b.querier(b.start(), b.end()-1)
	if err != nil || q == nil {
		t.Fatalf("block querier: %v", err)
	}
	defer func() { _ = q.Close() }()
	ms := []*labels.Matcher{labels.MustNewMatcher(labels.MatchEqual, StatLabel, stat)}
	base.Range(func(x labels.Label) { ms = append(ms, labels.MustNewMatcher(labels.MatchEqual, x.Name, x.Value)) })
	set := q.Select(ctx, false, nil, ms...)
	n := 0
	for set.Next() {
		samples, err := readSamples(set.At().Iterator(nil))
		if err != nil {
			t.Fatal(err)
		}
		n += len(samples)
	}
	if err := set.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestFailingWindowDoesNotBlockTheOthers: one window that cannot be built is recorded and skipped;
// the following windows of its level are built, the coarser window over it waits, the raw data
// under it is kept, and it is built once its retry is due and the cause is gone.
func TestFailingWindowDoesNotBlockTheOthers(t *testing.T) {
	f := newFixture(t)
	bad := f.now.Add(-30 * day) // old enough for level 1 too
	f.s.failBuild = func(k int, ws time.Time) error {
		if k == 0 && ws.Equal(bad) {
			return errors.New("disk on fire")
		}
		return nil
	}
	err := f.s.RollupOnce(ctx)
	if err == nil || !strings.Contains(err.Error(), "level 0 window "+bad.Format(time.RFC3339)) {
		t.Fatalf("run error %v, want one naming the failing window", err)
	}
	if f.s.arch.Has(0, bad) || f.s.arch.Has(1, bad) {
		t.Fatal("the failing window, or the coarser one over it, was built")
	}
	for _, d := range []int{16, 20, 29, 31, 35} { // after and before it, at levels 0 and 1
		ws := f.now.Add(-time.Duration(d) * day)
		if !f.s.arch.Has(0, ws) && !f.s.arch.Has(1, ws) {
			t.Errorf("day -%d not built behind the failing window", d)
		}
	}
	st := f.s.Status()
	if len(st.Failing) != 1 || st.Failing[0].Level != 0 || st.Failing[0].Resolution != "1m" || !st.Failing[0].WindowStart.Equal(bad) ||
		st.Failing[0].Attempts != 1 || st.Failing[0].Error != "disk on fire" || st.Backlog != 2 {
		t.Fatalf("status %+v", st)
	}
	// The raw block under the failing day stays, though older than the raw retention.
	if got := f.s.rawBlocksToDelete(f.s.raw.Blocks()); len(got) != 0 {
		t.Fatalf("raw blocks deletable while a window over them fails: %v", got)
	}

	// The next runs do not try it again before its retry is due.
	tries := 0
	f.s.failBuild = func(k int, ws time.Time) error {
		if k == 0 && ws.Equal(bad) {
			tries++
		}
		return nil
	}
	f.clk.Advance(10 * time.Minute)
	if err := f.s.RollupOnce(ctx); err == nil || tries != 0 {
		t.Fatalf("before the retry: err %v, %d tries", err, tries)
	}
	// Once it is due, the cause gone, the window and the one over it are built.
	f.clk.Advance(retryFirst)
	if err := f.s.RollupOnce(ctx); err != nil || tries != 1 {
		t.Fatalf("at the retry: err %v, %d tries", err, tries)
	}
	if !f.s.arch.Has(1, bad) {
		t.Error("the level-1 window over the healed one is not built")
	}
	if st := f.s.Status(); len(st.Failing) != 0 || st.LastError != "" || st.Backlog != 0 {
		t.Errorf("status after healing %+v", st)
	}
}

func TestRetryAfter(t *testing.T) {
	for _, c := range []struct {
		attempts int
		want     time.Duration
	}{{1, time.Hour}, {2, 2 * time.Hour}, {3, 4 * time.Hour}, {5, 16 * time.Hour}, {6, day}, {40, day}} {
		if got := retryAfter(c.attempts); got != c.want {
			t.Errorf("retryAfter(%d) = %v, want %v", c.attempts, got, c.want)
		}
	}
}
