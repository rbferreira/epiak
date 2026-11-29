// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/store"
)

// Spec 075: a speed check writes one sample per interval, hours apart, so a plain selector (which
// looks back five minutes) draws almost nothing. The check's page holds each sample for the
// interval and one timeout with last_over_time, and that must draw an unbroken line even though
// runs come a little late. The interval here is 20 minutes and the timeout 40 s, as the page writes
// it (web/app/src/charts/speed.ts): [interval_s + timeout_s]s.
func TestSparseSamplesDrawWithLastOverTime(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	app := s.Appender(ctx)
	l := labels.FromStrings("__name__", "epiak_check_download_bits_per_second", "check", "isp1", "type", "speed")
	// Runs that come late: 25 s and 50 s after their time.
	for i, at := range []time.Duration{0, 20*time.Minute + 25*time.Second, 40*time.Minute + 50*time.Second} {
		if _, err := app.Append(0, l, base.Add(at).UnixMilli(), 480e6+float64(i)*1e6); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	e := New(s.Queryable(), func(context.Context) (Limits, error) { return normal, nil }, log)
	sel := `{check="isp1",host=""}`
	points := func(expr string) []point {
		r, err := e.Range(ctx, expr, base, base.Add(50*time.Minute), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		m := r.Result.([]matrixSeries)
		if len(m) != 1 {
			t.Fatalf("%s: %d series", expr, len(m))
		}
		return m[0].Values
	}
	plain := points("epiak_check_download_bits_per_second" + sel)
	exact := points("last_over_time(epiak_check_download_bits_per_second" + sel + "[1200s]) / 1e6")
	page := points("last_over_time(epiak_check_download_bits_per_second" + sel + "[1240s]) / 1e6")
	if len(plain) > 3*6 { // five minutes after each sample, at most
		t.Errorf("a plain selector gave %d points: the premise of the test is gone", len(plain))
	}
	if len(exact) >= 51 {
		t.Errorf("a window of exactly the interval gave %d points: late runs no longer leave gaps, so the extra timeout is not needed", len(exact))
	}
	if len(page) != 51 {
		t.Errorf("interval plus timeout: %d points over 50 minutes, want 51", len(page))
	}
	if last := page[len(page)-1]; last[1] != "482" {
		t.Errorf("last point %v, want 482 Mbit/s", last)
	}
}
