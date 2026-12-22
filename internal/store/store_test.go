// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/clock"
)

var ctx = context.Background()

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// readAll returns every sample of every series matching name, as series label string → values.
func readAll(t *testing.T, s *Store, name string, mint, maxt int64) map[string][]float64 {
	t.Helper()
	q, err := s.Queryable().Querier(mint, maxt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	set := q.Select(ctx, true, nil, labels.MustNewMatcher(labels.MatchEqual, "__name__", name))
	out := map[string][]float64{}
	for set.Next() {
		series := set.At()
		it := series.Iterator(nil)
		for it.Next() != 0 {
			_, v := it.At()
			out[series.Labels().String()] = append(out[series.Labels().String()], v)
		}
	}
	if err := set.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAppendAndReadBack(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Hour).UnixMilli()
	a := s.Appender(ctx)
	l := labels.FromStrings("__name__", "node_load1", "job", "node-a", "instance", "192.0.2.10:9100")
	var ref uint64
	for i := range 10 {
		if ref, err = a.Append(ref, l, base+int64(i)*60_000, float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s, "node_load1", base, base+10*60_000)
	if vals := got[l.String()]; len(vals) != 10 || vals[9] != 9 {
		t.Fatalf("read back %v", got)
	}

	// The write-ahead log brings the samples back after a restart.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s2.Close() }()
	if vals := readAll(t, s2, "node_load1", base, base+10*60_000)[l.String()]; len(vals) != 10 {
		t.Fatalf("after reopen: %v", vals)
	}
}

func TestOutOfOrderWindow(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now().UnixMilli()
	l := labels.FromStrings("__name__", "m")
	a := s.Appender(ctx)
	if _, err := a.Append(0, l, now, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	// A sample two hours old, as an agent's buffer replays it while other hosts advance the head,
	// is accepted (spec 003, research R10)...
	other := labels.FromStrings("__name__", "m", "host", "other")
	a = s.Appender(ctx)
	if _, err := a.Append(0, other, now+60_000, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Append(0, l, now-120*60_000, 2); err != nil {
		t.Fatalf("2 h out of order: %v", err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	// ...one of three hours is not.
	a = s.Appender(ctx)
	if _, err := a.Append(0, l, now-180*60_000, 3); err == nil {
		t.Fatal("3 h out of order accepted")
	}
	_ = a.Rollback()
}

// TestClockBehindTheNewestSampleIsLogged: once the clock is more than the out-of-order window behind
// the newest stored sample (it ran ahead, then was corrected), the library refuses every new sample
// until the clock catches up; the start says so instead of staying silent (#682).
func TestClockBehindTheNewestSampleIsLogged(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	l := labels.FromStrings("__name__", "node_load1", "job", "lab")
	s, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet(), Clock: clock.NewFake(now)})
	if err != nil {
		t.Fatal(err)
	}
	a := s.Appender(ctx)
	if _, err := a.Append(0, l, now.Add(3*time.Hour).UnixMilli(), 1); err != nil { // the clock ran ahead
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	s, err = Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: slog.New(slog.NewTextHandler(&log, nil)), Clock: clock.NewFake(now)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	a = s.Appender(ctx)
	if _, err := a.Append(0, l, now.UnixMilli(), 2); err == nil {
		t.Error("a sample from now was taken: the library no longer refuses it")
	}
	_ = a.Rollback()
	if !strings.Contains(log.String(), "ahead of this machine's clock") {
		t.Errorf("nothing said at the start:\n%s", log.String())
	}
}

// TestClockBehindWhileRunning: the clock steps back while Epiak runs (it ran ahead, then was
// corrected): from then on every new sample is refused, and the store says how far behind it is,
// for Epiak to report it as its own problem; once samples are taken again it says nothing (#682).
func TestClockBehindWhileRunning(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Millisecond) // a sample's time is in milliseconds
	l := labels.FromStrings("__name__", "node_load1", "job", "lab")
	clk := clock.NewFake(now)
	s, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet(), Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got := s.ClockBehind(); got != 0 {
		t.Errorf("an empty store: %v behind", got)
	}
	a := s.Appender(ctx)
	if _, err := a.Append(0, l, now.Add(2*time.Hour).UnixMilli(), 1); err != nil { // within the window: taken
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := s.ClockBehind(); got != 0 {
		t.Errorf("two hours ahead, inside the window: %v behind", got)
	}
	a = s.Appender(ctx)
	if _, err := a.Append(0, l, now.Add(3*time.Hour).UnixMilli(), 2); err != nil { // the clock ran ahead
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := s.ClockBehind(); got != 3*time.Hour {
		t.Errorf("behind by %v, want 3h", got)
	}
	clk.Advance(time.Hour) // the clock catches up to inside the window
	if got := s.ClockBehind(); got != 0 {
		t.Errorf("back inside the window: %v behind", got)
	}
}
