// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"

	"github.com/rbferreira/epiak/internal/clock"
)

// Synthetic history: a gauge and a counter every 15 s (rolled into buckets), and a gauge every
// 60 s (kept raw at level 0, ADR-0003).
var (
	gaugeL   = labels.FromStrings("__name__", "temp", "job", "lab")
	counterL = labels.FromStrings("__name__", "requests_total", "job", "lab")
	slowL    = labels.FromStrings("__name__", "slow", "job", "lab")
)

func gaugeAt(t int64) float64   { return float64((t/15_000)%97) - 40 }
func counterAt(t int64) float64 { return float64((t / 15_000) % 5000) } // resets every ~20 h
func slowAt(t int64) float64    { return float64((t / 60_000) % 13) }

// writeHistory writes raw samples for [from, to) into one block in dir.
func writeHistory(t *testing.T, dir string, from, to time.Time) {
	t.Helper()
	bw, err := tsdb.NewBlockWriter(quiet(), dir, to.Sub(from).Milliseconds()+1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bw.Close() }()
	app := bw.Appender(ctx)
	for ts := from.UnixMilli(); ts < to.UnixMilli(); ts += 15_000 {
		_, _ = app.Append(0, gaugeL, ts, gaugeAt(ts))
		_, _ = app.Append(0, counterL, ts, counterAt(ts))
		if ts%60_000 == 0 {
			_, _ = app.Append(0, slowL, ts, slowAt(ts))
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := bw.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	s          *Store
	clk        *clock.Fake
	rawDir     string
	archiveDir string
	now        time.Time
}

// newFixture writes 40 days of history in two raw blocks (old, and the last 15 days) and opens
// the store with D = 15 days and R = 5 years.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	f := &fixture{clk: clock.NewFake(now), rawDir: filepath.Join(dir, "raw"), archiveDir: filepath.Join(dir, "rollups"), now: now}
	if err := os.MkdirAll(f.rawDir, 0o700); err != nil {
		t.Fatal(err)
	}
	split := now.Add(-15 * day)
	writeHistory(t, f.rawDir, now.Add(-40*day), split)
	writeHistory(t, f.rawDir, split, now)
	f.open(t)
	return f
}

// rollAndReopen runs the rollups, then reopens the store: opening reloads the raw blocks, which
// applies the raw deletion rule, as the library's periodic reload does in production.
func (f *fixture) rollAndReopen(t *testing.T) {
	t.Helper()
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
}

func (f *fixture) open(t *testing.T) {
	t.Helper()
	s, err := Open(Config{RawDir: f.rawDir, ArchiveDir: f.archiveDir, Log: quiet(), Clock: f.clk})
	if err != nil {
		t.Fatal(err)
	}
	f.s = s
	t.Cleanup(func() { _ = s.Close() })
}

func TestRollupBuildsTheLadder(t *testing.T) {
	f := newFixture(t)
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	b := Boundaries(15)
	// Level 0: one window per day older than 15 days, for days not yet rolled further.
	// Level 1: one window per day older than b(1) ≈ 25.6 days; its level-0 sources are gone.
	for d := 16; d <= 40; d++ {
		ws := f.now.Add(-time.Duration(d) * day)
		has0, has1 := f.s.arch.Has(0, ws), f.s.arch.Has(1, ws)
		older1 := !ws.Add(day).After(f.now.Add(-b[1]))
		older2 := !ws.Add(day).After(f.now.Add(-b[2]))
		switch {
		case older2:
			t.Fatalf("day -%d is older than b(2) in a 40-day history: test setup is wrong", d)
		case older1 && (!has1 || has0):
			t.Errorf("day -%d: level 1 = %v, level 0 = %v; want level 1 only", d, has1, has0)
		case !older1 && (!has0 || has1):
			t.Errorf("day -%d: level 0 = %v, level 1 = %v; want level 0 only", d, has0, has1)
		}
	}
	// Idempotent: a second run builds nothing and keeps the same blocks.
	before := map[string]bool{}
	for _, blk := range f.s.arch.List(-1) {
		before[blk.dir] = true
	}
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, blk := range f.s.arch.List(-1) {
		if !before[blk.dir] {
			t.Errorf("second run rebuilt %s", blk.dir)
		}
	}
	if st := f.s.Status(); st.Backlog != 0 || st.LastSuccess == nil || st.LastError != "" {
		t.Errorf("status: %+v", st)
	}
}

func TestRawDeletionWaitsForLevelZero(t *testing.T) {
	f := newFixture(t)
	// The blocks are taken now: the library's own reload, about once a minute on the wall clock,
	// may delete the old one while the rollups run on a slow machine, and the rule is what is judged.
	blocks := f.s.raw.Blocks()
	old := blocks[0]
	if got := f.s.rawBlocksToDelete(blocks); len(got) != 0 {
		t.Fatalf("raw blocks deletable before any rollup: %v", got)
	}
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.s.rawBlocksToDelete(blocks)
	if _, ok := got[old.Meta().ULID]; !ok || len(got) != 1 {
		t.Fatalf("after rollups, want only the old raw block deletable, got %v", got)
	}
}

func TestArchiveDeletionWaitsForNextLevel(t *testing.T) {
	f := newFixture(t)
	ret := Retention{RawDays: 15, TotalDays: 1825}
	bounds := Boundaries(ret.RawDays)
	// Build level 0 only, then prune: nothing of level 0 may go, since level 1 does not exist.
	for _, ws := range f.s.pendingWindows(0, f.now, bounds, 1825*day) {
		if err := f.s.buildWindow(ctx, 0, ws); err != nil {
			t.Fatal(err)
		}
	}
	n0 := len(f.s.arch.List(0))
	f.s.pruneArchive(f.now, bounds, 1825*day)
	if len(f.s.arch.List(0)) != n0 {
		t.Fatalf("level-0 blocks deleted without their level-1 rollup: %d → %d", n0, len(f.s.arch.List(0)))
	}
	// Past the total retention, everything goes.
	f.s.pruneArchive(f.now, bounds, 10*day)
	if n := len(f.s.arch.List(-1)); n != 0 {
		t.Errorf("%d blocks left past the total retention", n)
	}
}

func TestInterruptedWritesAreDiscarded(t *testing.T) {
	f := newFixture(t)
	// The library reloads its blocks about once a minute on the wall clock, and applies the raw
	// deletion rule then. On a slow machine that can happen between the run below and the Close,
	// and the raw data of the windows just built is deleted, legitimately, since they are complete.
	// A crash in the middle of a write happens before its window is labelled, so the raw data it
	// is built from is still there: keep a copy of the raw directory as it was and put it back
	// after the Close, so the test does not depend on how long it takes.
	rawBefore := filepath.Join(t.TempDir(), "raw")
	if err := os.CopyFS(rawBefore, os.DirFS(f.rawDir)); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	n := len(f.s.arch.List(-1))
	victim := f.s.arch.List(0)[0]
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.rawDir); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(f.rawDir, os.DirFS(rawBefore)); err != nil {
		t.Fatal(err)
	}
	// A crash after the library wrote a block but before Epiak wrote its label, and a temporary
	// directory left by an interrupted flush.
	if err := os.Remove(filepath.Join(victim.dir, sidecarName)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.archiveDir, "01ABC.tmp-for-creation"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A power cut that left a side file empty (#369): the block is put aside, Epiak starts.
	damaged := f.s.arch.List(0)[1]
	if err := os.WriteFile(filepath.Join(damaged.dir, sidecarName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if got := len(f.s.arch.List(-1)); got != n-2 {
		t.Fatalf("after reopen: %d blocks, want %d", got, n-2)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.archiveDir), damagedDir, filepath.Base(damaged.dir))); err != nil {
		t.Errorf("the damaged block was not kept aside: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.archiveDir, "01ABC.tmp-for-creation")); !os.IsNotExist(err) {
		t.Error("temporary directory not removed")
	}
	if err := f.s.RollupOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(f.s.arch.List(-1)); got != n {
		t.Fatalf("after the next run: %d blocks, want %d (the lost windows rebuilt)", got, n)
	}
}

// selectValues runs one Select as PromQL would for fn, and returns the samples of the series.
func selectValues(t *testing.T, s *Store, l labels.Labels, fn string, mint, maxt int64) []Sample {
	t.Helper()
	q, err := s.Queryable().Querier(mint, maxt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	var ms []*labels.Matcher
	l.Range(func(x labels.Label) { ms = append(ms, labels.MustNewMatcher(labels.MatchEqual, x.Name, x.Value)) })
	set := q.Select(ctx, true, &storage.SelectHints{Start: mint, End: maxt, Func: fn}, ms...)
	var out []Sample
	for set.Next() {
		samples, err := readSamples(set.At().Iterator(nil))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, samples...)
	}
	if err := set.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReadsOverRollupsAreExact(t *testing.T) {
	f := newFixture(t)
	f.rollAndReopen(t)
	if n := len(f.s.raw.Blocks()); n != 1 {
		t.Fatalf("raw blocks after the deletion rule: %d, want 1 (the last 15 days)", n)
	}
	// A day well inside level 1 (5-minute buckets).
	from := f.now.Add(-35 * day)
	mint, maxt := from.UnixMilli(), from.Add(day).UnixMilli()-1
	res := (5 * time.Minute).Milliseconds()

	// max_over_time reads max: each 5-minute point is the true maximum of its bucket.
	maxes := selectValues(t, f.s, gaugeL, "max_over_time", mint, maxt)
	if len(maxes) != 288 {
		t.Fatalf("max points: %d, want 288", len(maxes))
	}
	for _, p := range maxes {
		want := math.Inf(-1)
		for ts := p.T - res + 1; ts <= p.T; ts++ {
			if ts%15_000 == 0 {
				want = math.Max(want, gaugeAt(ts))
			}
		}
		if p.V != want {
			t.Fatalf("max at %d = %v, want %v", p.T, p.V, want)
		}
	}
	// A plain read of a gauge is the bucket average.
	avg := selectValues(t, f.s, gaugeL, "", mint, maxt)
	sum, n := 0.0, 0.0
	for ts := avg[0].T - res + 1; ts <= avg[0].T; ts++ {
		if ts%15_000 == 0 {
			sum += gaugeAt(ts)
			n++
		}
	}
	if avg[0].V != sum/n {
		t.Errorf("average %v, want %v", avg[0].V, sum/n)
	}

	// increase over the day from the rebuilt counter equals the true increase, resets included.
	cum := selectValues(t, f.s, counterL, "increase", mint, maxt)
	got := cum[len(cum)-1].V - cum[0].V
	want := 0.0
	for ts := cum[0].T + 1; ts <= cum[len(cum)-1].T; ts++ {
		if ts%15_000 == 0 {
			want += counterDelta(counterAt(ts-15_000), counterAt(ts))
		}
	}
	if got != want {
		t.Errorf("increase over the day %v, want %v", got, want)
	}

	// The slow gauge kept its raw samples at level 0; at level 1 it is rolled up.
	if slow := selectValues(t, f.s, slowL, "", f.now.Add(-20*day).UnixMilli(), f.now.Add(-19*day).UnixMilli()-1); len(slow) != 1440 {
		t.Errorf("slow series at level 0: %d points, want its 1440 raw samples", len(slow))
	}

	// The response says which data answered.
	r := f.s.Resolutions(f.now.Add(-36*day).UnixMilli(), f.now.UnixMilli())
	var names []string
	for _, x := range r {
		names = append(names, x.Resolution)
	}
	if len(r) != 3 || names[0] != "5m" || names[1] != "1m" || names[2] != "raw" {
		t.Errorf("resolutions: %v", r)
	}
}

// TestCounterIncreaseAcrossBlocks: a counter rebuilt from its increases runs on from one block to
// the next and meets the raw data, so increase() over a window across midnight is the true growth
// even when the counter reset earlier in the day (#671). The synthetic counter resets every ~20 h.
func TestCounterIncreaseAcrossBlocks(t *testing.T) {
	f := newFixture(t)
	f.rollAndReopen(t)
	// increase as PromQL computes it over the samples of (from, to]: a drop is a reset.
	promIncrease := func(s []Sample, from, to int64) (float64, int64, int64) {
		got, first, last := 0.0, int64(-1), int64(-1)
		var prev *Sample
		for i := range s {
			if s[i].T <= from || s[i].T > to {
				continue
			}
			if prev != nil {
				got += counterDelta(prev.V, s[i].V)
			} else {
				first = s[i].T
			}
			prev, last = &s[i], s[i].T
		}
		return got, first, last
	}
	for _, c := range []struct {
		name     string
		midnight time.Time
	}{
		{"two day blocks", f.now.Add(-20 * day)},
		{"rollups to raw", f.now.Add(-15 * day)},
	} {
		samples := selectValues(t, f.s, counterL, "increase", c.midnight.Add(-2*day).UnixMilli(), c.midnight.Add(day).UnixMilli()-1)
		from, to := c.midnight.Add(-5*time.Minute).UnixMilli(), c.midnight.Add(5*time.Minute).UnixMilli()
		got, first, last := promIncrease(samples, from, to)
		want := 0.0
		for ts := first - first%15_000 + 15_000; ts <= last; ts += 15_000 {
			want += counterDelta(counterAt(ts-15_000), counterAt(ts))
		}
		if first < 0 || got != want {
			t.Errorf("%s: increase across midnight %v, want %v", c.name, got, want)
		}
	}
}

func TestApproximateFunctionsWarn(t *testing.T) {
	f := newFixture(t)
	f.rollAndReopen(t)
	q, _ := f.s.Queryable().Querier(f.now.Add(-30*day).UnixMilli(), f.now.UnixMilli())
	defer func() { _ = q.Close() }()
	set := q.Select(ctx, true, &storage.SelectHints{Func: "irate"}, labels.MustNewMatcher(labels.MatchEqual, "__name__", "requests_total"))
	for set.Next() {
	}
	if len(set.Warnings()) == 0 {
		t.Error("irate over rollups gave no warning")
	}
}

// TestReadCountAndSum checks the stats a rewritten count_over_time or avg_over_time reads
// (store.ReadLabel): over rollups each point is its bucket's true count or sum, over raw data each
// sample counts once, so summing them gives the same answer as reading every raw sample.
func TestReadCountAndSum(t *testing.T) {
	f := newFixture(t)
	f.rollAndReopen(t)
	read := func(stat string, from time.Time) []Sample {
		mint, maxt := from.UnixMilli(), from.Add(day).UnixMilli()-1
		q, err := f.s.Queryable().Querier(mint, maxt)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = q.Close() }()
		set := q.Select(ctx, true, &storage.SelectHints{Start: mint, End: maxt, Func: "sum_over_time"},
			labels.MustNewMatcher(labels.MatchEqual, "__name__", "temp"),
			labels.MustNewMatcher(labels.MatchEqual, ReadLabel, stat))
		var out []Sample
		for set.Next() {
			if got := set.At().Labels(); got.Has(ReadLabel) || got.Has(StatLabel) {
				t.Fatalf("labels leak: %v", got)
			}
			samples, err := readSamples(set.At().Iterator(nil))
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, samples...)
		}
		if err := set.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, c := range []struct {
		name string
		from time.Time
		res  int64 // bucket size in ms; 0 for raw
	}{
		{"5m rollups", f.now.Add(-35 * day), (5 * time.Minute).Milliseconds()},
		{"1m rollups", f.now.Add(-20 * day), time.Minute.Milliseconds()},
		{"raw", f.now.Add(-3 * day), 0},
	} {
		counts, sums := read(ReadCount, c.from), read(ReadSum, c.from)
		if len(counts) == 0 || len(counts) != len(sums) {
			t.Fatalf("%s: %d counts, %d sums", c.name, len(counts), len(sums))
		}
		// Every raw sample covered by the points returned: (first - bucket, last].
		lo, hi := counts[0].T-c.res, counts[len(counts)-1].T
		if c.res == 0 {
			lo--
		}
		wantN, wantSum := 0.0, 0.0
		for ts := lo + 1; ts <= hi; ts++ {
			if ts%15_000 == 0 {
				wantN++
				wantSum += gaugeAt(ts)
			}
		}
		gotN, gotSum := 0.0, 0.0
		for i := range counts {
			gotN += counts[i].V
			gotSum += sums[i].V
		}
		if gotN != wantN || gotSum != wantSum {
			t.Errorf("%s: count %v sum %v, want %v and %v", c.name, gotN, gotSum, wantN, wantSum)
		}
	}
}

// TestRolledUpReadsAreBounded: a read of rolled-up data that would hold more samples than the query
// limit is refused before it fills the memory (#377); within the limit it answers as before.
func TestRolledUpReadsAreBounded(t *testing.T) {
	f := newFixture(t)
	f.rollAndReopen(t)
	from := f.now.Add(-35 * day)
	mint, maxt := from.UnixMilli(), from.Add(day).UnixMilli()-1
	count := func() (int, error) {
		q, err := f.s.Queryable().Querier(mint, maxt)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = q.Close() }()
		set := q.Select(ctx, true, &storage.SelectHints{Start: mint, End: maxt, Func: "avg_over_time"},
			labels.MustNewMatcher(labels.MatchEqual, "__name__", "temp"))
		n := 0
		for set.Next() {
			samples, err := readSamples(set.At().Iterator(nil))
			if err != nil {
				t.Fatal(err)
			}
			n += len(samples)
		}
		return n, set.Err()
	}
	n, err := count()
	if err != nil || n == 0 {
		t.Fatalf("without a limit: %d samples, %v", n, err)
	}
	f.s.maxLoaded = func() int { return 10 }
	if _, err := count(); !errors.Is(err, ErrTooManyLoaded) {
		t.Errorf("over the limit: %v, want ErrTooManyLoaded", err)
	}
	f.s.maxLoaded = func() int { return 10_000_000 }
	if m, err := count(); err != nil || m != n {
		t.Errorf("within the limit: %d samples, %v; want %d", m, err, n)
	}
}

// TestADamagedBlockIsNeverDeleted: a damaged block that cannot be moved aside (here, a file stands
// where the folder for damaged blocks would go) is left in place and not read; nothing is deleted.
func TestADamagedBlockIsNeverDeleted(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "rollups")
	block := filepath.Join(archive, "01DAMAGED")
	if err := os.MkdirAll(block, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, sidecarName), []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, damagedDir), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := OpenArchive(archive, quiet())
	if err != nil {
		t.Fatalf("a damaged block stopped the start: %v", err)
	}
	if got := len(a.List(-1)); got != 0 {
		t.Errorf("the damaged block was read: %d blocks", got)
	}
	if _, err := os.Stat(filepath.Join(block, sidecarName)); err != nil {
		t.Errorf("the damaged block was deleted: %v", err)
	}
}
