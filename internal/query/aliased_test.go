// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/store"
)

// aliasEngine has "web1" writing for the first 20 minutes and "web2" (the same host, renamed) for
// the next 10, and an unrelated host "db1" throughout.
func aliasEngine(t *testing.T, m *hostalias.Map) *Engine {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	app := s.Appender(ctx)
	for i := range 30 {
		ts := base.Add(time.Duration(i) * time.Minute).UnixMilli()
		host := "web1"
		if i >= 20 {
			host = "web2"
		}
		for h, v := range map[string]float64{host: float64(i), "db1": 100} {
			l := labels.FromStrings("__name__", "node_load1", "job", "node", "host", h)
			if _, err := app.Append(0, l, ts, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	return New(WithAliases(s.Queryable(), m), func(context.Context) (Limits, error) { return normal, nil }, log)
}

func renamed() *hostalias.Map {
	var m hostalias.Map
	m.Replace([]hostalias.Alias{{Name: "web1", Host: "web2", At: base.Add(20 * time.Minute)}})
	return &m
}

func TestAliasedHistoryIsOneSeries(t *testing.T) {
	e := aliasEngine(t, renamed())
	end := base.Add(29 * time.Minute)
	for _, name := range []string{"web2", "web1"} { // the new name and the old one read the same
		series, err := e.Matrix(ctx, `node_load1{host="`+name+`"}`, base, end, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if len(series) != 1 {
			t.Fatalf("host=%q: %d series, want 1 (the history under both names)", name, len(series))
		}
		s := series[0]
		if s.Labels["host"] != "web2" {
			t.Errorf("host=%q: reported as %q, want the current name", name, s.Labels["host"])
		}
		if len(s.Values) != 30 || s.Values[0] != 0 || s.Values[19] != 19 || s.Values[29] != 29 {
			t.Errorf("host=%q: values %v, want 0..29 continuous", name, s.Values)
		}
	}
}

func TestAliasedLeavesOthersAlone(t *testing.T) {
	e := aliasEngine(t, renamed())
	end := base.Add(29 * time.Minute)
	series, err := e.Matrix(ctx, `node_load1{host="db1"}`, base, end, time.Minute)
	if err != nil || len(series) != 1 || series[0].Labels["host"] != "db1" || len(series[0].Values) != 30 {
		t.Fatalf("db1: %v %v", series, err)
	}
	// Regular expressions and unscoped selectors: renamed hosts still read under one name.
	series, err = e.Matrix(ctx, `node_load1{host=~"web.*"}`, base, end, time.Minute)
	if err != nil || len(series) != 1 || series[0].Labels["host"] != "web2" {
		t.Fatalf("host=~web.*: %v %v", series, err)
	}
	// A selector with no host matcher is not touched: the old name stays a series of its own.
	series, err = e.Matrix(ctx, `node_load1`, base, end, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range series {
		names = append(names, s.Labels["host"])
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"db1", "web1", "web2"}) {
		t.Errorf("no host matcher: %v, want the stored names", names)
	}
}

func TestAliasedNothingRenamedChangesNothing(t *testing.T) {
	e := aliasEngine(t, &hostalias.Map{})
	series, err := e.Matrix(ctx, `node_load1{host="web1"}`, base, base.Add(29*time.Minute), time.Minute)
	// Without aliases web1 has only its own 20 samples (the lookback repeats the last one for a
	// while); nothing of web2.
	if err != nil || len(series) != 1 || slices.Max(series[0].Values) != 19 {
		t.Fatalf("without aliases, web1 has its own samples only: %v %v", series, err)
	}
}

func TestAliasedLabelValues(t *testing.T) {
	e := aliasEngine(t, renamed())
	vals, err := e.LabelValues(ctx, "host", nil, base, base.Add(29*time.Minute), 0)
	if err != nil || !slices.Equal(vals, []string{"db1", "web2"}) {
		t.Fatalf("host values %v %v, want each host once under its current name", vals, err)
	}
}

// A regular expression or a negative matcher on host reads the renamed host's history under every
// name, as an equality does: the history is not cut at the rename, and an exclusion does not leak
// the old name's series back in under the new one.
func TestAliasedRegexAndNegativeMatchers(t *testing.T) {
	e := aliasEngine(t, renamed())
	end := base.Add(29 * time.Minute)
	for _, c := range []struct {
		sel  string
		want map[string]int // host -> samples
	}{
		{`node_load1{host=~"web2"}`, map[string]int{"web2": 30}},
		{`node_load1{host=~"web1"}`, map[string]int{"web2": 30}},
		{`node_load1{host!="web1"}`, map[string]int{"db1": 30}},
		{`node_load1{host!="web2"}`, map[string]int{"db1": 30}},
		{`node_load1{host!~"web.*"}`, map[string]int{"db1": 30}},
		{`node_load1{host!~"db1"}`, map[string]int{"web2": 30}},
	} {
		series, err := e.Matrix(ctx, c.sel, base, end, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for _, s := range series {
			got[s.Labels["host"]] = len(s.Values)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, want %v", c.sel, got, c.want)
			continue
		}
		for h, n := range c.want {
			if got[h] != n {
				t.Errorf("%s: %v, want %v", c.sel, got, c.want)
			}
		}
	}
}
