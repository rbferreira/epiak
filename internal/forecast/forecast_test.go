// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package forecast

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/query"
)

// fakeQuery answers Matrix with fixed series, or an error.
type fakeQuery struct {
	series []query.Series
	err    error
	calls  int
}

func (f *fakeQuery) Matrix(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]query.Series, error) {
	f.calls++
	return f.series, f.err
}

// risingSeries returns a series of one filesystem from 80 % rising 2 points a day, sampled over the
// window ending at now.
func risingSeries(now time.Time, labels map[string]string) query.Series {
	start := now.Add(-Window)
	var s query.Series
	s.Labels = labels
	for at := start; !at.After(now); at = at.Add(Step) {
		h := at.Sub(start).Hours()
		s.Times = append(s.Times, at.UnixMilli())
		s.Values = append(s.Values, 80+h/12)
	}
	return s
}

func newForecaster(q Querier, clk clock.Clock) *Forecaster {
	return &Forecaster{
		Query: q,
		Clock: clk,
		Log:   slog.New(slog.DiscardHandler),
		Watches: func(context.Context) ([]Watch, error) {
			return []Watch{{Package: "linux", Name: "filesystem_used", Expr: "x", Limit: 90, Labels: []string{"mountpoint"}}}, nil
		},
	}
}

func TestOnceKeepsSoundForecastsOnly(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(now)
	rising := risingSeries(now, map[string]string{"host": "web1", "mountpoint": "/"})
	noisy := query.Series{Labels: map[string]string{"host": "web2", "mountpoint": "/var"}}
	for at := now.Add(-Window); !at.After(now); at = at.Add(Step) {
		v := 60.0
		if at.Minute() == 0 && at.Hour()%2 == 0 {
			v = 85
		}
		noisy.Times = append(noisy.Times, at.UnixMilli())
		noisy.Values = append(noisy.Values, v)
	}
	q := &fakeQuery{series: []query.Series{rising, noisy}}
	f := newForecaster(q, clk)
	f.Eligible = func(context.Context) func(string, string) bool {
		return func(_, host string) bool { return host != "off" }
	}
	f.Once(context.Background())

	got := f.List("")
	if len(got) != 1 {
		t.Fatalf("got %d forecasts, want 1: %+v", len(got), got)
	}
	fc := got[0]
	if fc.Host != "web1" || fc.Mountpoint != "/" || fc.Threshold != "linux filesystem_used" {
		t.Errorf("forecast %+v", fc)
	}
	if d := fc.CrossesAt.Sub(now); d < 95*time.Hour || d > 97*time.Hour {
		t.Errorf("crosses in %v, want about 96 h", d)
	}
	if len(f.List("web2")) != 0 || len(f.List("web1")) != 1 {
		t.Error("host filter wrong")
	}
}

func TestEligibilityAndQueryErrorDropForecasts(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(now)
	q := &fakeQuery{series: []query.Series{risingSeries(now, map[string]string{"host": "off", "mountpoint": "/"})}}
	f := newForecaster(q, clk)
	f.Eligible = func(context.Context) func(string, string) bool {
		return func(_, host string) bool { return host != "off" }
	}
	f.Once(context.Background())
	if n := len(f.List("")); n != 0 {
		t.Fatalf("disabled host forecast: %d", n)
	}

	// A failing query leaves nothing behind, even after a good run.
	q.series = []query.Series{risingSeries(now, map[string]string{"host": "web1", "mountpoint": "/"})}
	f.Eligible = nil
	f.Once(context.Background())
	if len(f.List("")) != 1 {
		t.Fatal("expected one forecast")
	}
	q.err = errors.New("boom")
	f.Once(context.Background())
	if n := len(f.List("")); n != 0 {
		t.Fatalf("stale forecast kept after an error: %d", n)
	}
}

func TestHostOfMapsJobsToHosts(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	q := &fakeQuery{series: []query.Series{risingSeries(now, map[string]string{"job": "target-a", "mountpoint": "/"})}}
	f := newForecaster(q, clock.NewFake(now))
	f.HostOf = func(context.Context) map[string]string { return map[string]string{"target-a": "db1"} }
	f.Once(context.Background())
	if len(f.List("db1")) != 1 {
		t.Fatal("job not mapped to its host")
	}
}

// TestNoIncidentOrNotifier asserts spec 056 SC-002: the forecast package cannot open an incident
// or send a notification, so it does not import the packages that do.
func TestNoIncidentOrNotifier(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Clean(e.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.Contains(path, "/internal/incident") || strings.Contains(path, "/internal/notify") {
				t.Errorf("%s imports %s", e.Name(), path)
			}
		}
	}
}

// A watch list that cannot be read leaves no forecast behind: a stale prediction is worse than none.
func TestUnreadableWatchListDropsForecasts(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	q := &fakeQuery{series: []query.Series{risingSeries(now, map[string]string{"host": "web1", "mountpoint": "/"})}}
	f := newForecaster(q, clock.NewFake(now))
	f.Once(context.Background())
	if len(f.List("")) != 1 {
		t.Fatal("expected one forecast")
	}
	f.Watches = func(context.Context) ([]Watch, error) { return nil, errors.New("database is locked") }
	f.Once(context.Background())
	if n := len(f.List("")); n != 0 {
		t.Fatalf("stale forecast kept after the thresholds could not be read: %d", n)
	}
}
