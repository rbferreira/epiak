// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/store"
)

// downAt says whether the synthetic check is down at t: a few outages of different lengths.
func downAt(t int64) bool {
	m := (t / 60_000) % 1000 // minutes, repeating every 1000 minutes
	return m < 7 || (m >= 400 && m < 403)
}

// writeChecks writes a check's availability series every 30 s for [from, to) into a raw block,
// as the scheduler does: the interval goes to the series of the current state.
func writeChecks(t *testing.T, dir string, from, to time.Time) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bw, err := tsdb.NewBlockWriter(log, dir, to.Sub(from).Milliseconds()+1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bw.Close() }()
	app := bw.Appender(context.Background())
	up := labels.FromStrings("__name__", "epiak_check_seconds", "check", "ping", "host", "web1", "maintenance", "false", "state", "up")
	down := labels.FromStrings("__name__", "epiak_check_seconds", "check", "ping", "host", "web1", "maintenance", "false", "state", "down")
	for ts := from.UnixMilli(); ts < to.UnixMilli(); ts += 30_000 {
		l := up
		if downAt(ts) {
			l = down
		}
		if _, err := app.Append(0, l, ts, 30); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := bw.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestAvailabilityIsExactOverRollups is SC-006: availability over a period spanning raw data and
// two rollup levels equals the value computed from the original results.
func TestAvailabilityIsExactOverRollups(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	raw := filepath.Join(dir, "raw")
	if err := os.MkdirAll(raw, 0o700); err != nil {
		t.Fatal(err)
	}
	writeChecks(t, raw, now.Add(-40*day), now.Add(-15*day))
	writeChecks(t, raw, now.Add(-15*day), now)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	open := func() *store.Store {
		s, err := store.Open(store.Config{RawDir: raw, ArchiveDir: filepath.Join(dir, "rollups"), Log: log, Clock: clock.NewFake(now)})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if err := s.RollupOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open() // reopening applies the raw deletion rule
	defer func() { _ = s.Close() }()
	from := now.Add(-35 * day)
	var res []string
	for _, r := range s.Resolutions(from.UnixMilli(), now.UnixMilli()) {
		res = append(res, r.Resolution)
	}
	if len(res) < 3 {
		t.Fatalf("the period must span rollups and raw data: %v", res)
	}
	e := New(s.Queryable(), func(context.Context) (Limits, error) {
		return Limits{Timeout: 30 * time.Second, MaxSamples: 50_000_000, Concurrency: 2}, nil
	}, log)
	got, err := e.Vector(context.Background(),
		`sum by (state) (sum_over_time(epiak_check_seconds{host="web1",check="ping"}[35d]))`, now)
	if err != nil {
		t.Fatal(err)
	}
	var wantUp, wantDown float64
	// Rollup buckets cover [start, start + resolution): a period that starts on a bucket boundary
	// counts the sample at its start, so availability covers [from, now). The history stops
	// before now.
	for ts := from.UnixMilli(); ts < now.UnixMilli(); ts += 30_000 {
		if downAt(ts) {
			wantDown += 30
		} else {
			wantUp += 30
		}
	}
	values := map[string]float64{}
	for _, smp := range got {
		values[smp.Labels["state"]] = smp.Value
	}
	if values["up"] != wantUp || values["down"] != wantDown {
		t.Errorf("over %v: up %v down %v, want %v and %v (availability %.6f%% vs %.6f%%)", res,
			values["up"], values["down"], wantUp, wantDown,
			100*values["up"]/(values["up"]+values["down"]), 100*wantUp/(wantUp+wantDown))
	}
}
