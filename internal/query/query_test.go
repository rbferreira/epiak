// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/store"
)

var ctx = context.Background()

// base is a minute boundary an hour ago, so samples sit at round times.
var base = time.Now().Add(-time.Hour).Truncate(time.Minute)

func newEngine(t *testing.T, lim Limits) *Engine {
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
		for _, inst := range []string{"192.0.2.10:9100", "192.0.2.11:9100"} {
			l := labels.FromStrings("__name__", "node_load1", "job", "node", "instance", inst)
			if _, err := app.Append(0, l, ts, float64(i)); err != nil {
				t.Fatal(err)
			}
		}
		c := labels.FromStrings("__name__", "requests_total", "job", "web", "instance", "192.0.2.20:80")
		if _, err := app.Append(0, c, ts, float64(i*60)); err != nil { // one request per second
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	return New(s.Queryable(), func(context.Context) (Limits, error) { return lim, nil }, log)
}

var normal = Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}

func TestInstantAndRange(t *testing.T) {
	e := newEngine(t, normal)
	at := base.Add(29 * time.Minute)
	r, err := e.Instant(ctx, `sum(node_load1)`, at)
	if err != nil {
		t.Fatal(err)
	}
	v := r.Result.([]vectorSample)
	if r.ResultType != "vector" || len(v) != 1 || v[0].Value[1] != "58" || v[0].Value[0] != float64(at.UnixMilli())/1000 {
		t.Fatalf("sum: %+v", r)
	}
	r, err = e.Instant(ctx, `rate(requests_total[5m])`, at)
	if err != nil || r.Result.([]vectorSample)[0].Value[1] != "1" {
		t.Fatalf("rate: %+v %v", r, err)
	}
	r, err = e.Range(ctx, `node_load1{instance="192.0.2.10:9100"}`, base, base.Add(10*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	m := r.Result.([]matrixSeries)
	if r.ResultType != "matrix" || len(m) != 1 || len(m[0].Values) != 11 || m[0].Values[10][1] != "10" {
		t.Fatalf("range: %+v", r)
	}
	r, err = e.Instant(ctx, `1 + 1`, at)
	if err != nil || r.ResultType != "scalar" || r.Result.(point)[1] != "2" {
		t.Fatalf("scalar: %+v %v", r, err)
	}
}

func kind(err error) string {
	var qe *Error
	if errors.As(err, &qe) {
		return qe.Kind
	}
	return "?"
}

func TestErrorsAndLimits(t *testing.T) {
	e := newEngine(t, normal)
	if _, err := e.Instant(ctx, `sum(`, base); kind(err) != KindBadData {
		t.Errorf("bad syntax: %v (%s)", err, kind(err))
	}
	if _, err := e.Range(ctx, `up`, base, base.Add(time.Hour), 0); kind(err) != KindBadData {
		t.Errorf("zero step: %v", err)
	}
	if _, err := e.Range(ctx, `up`, base, base.Add(24*time.Hour), time.Second); kind(err) != KindBadData {
		t.Errorf("too many points: %v", err)
	}

	small := newEngine(t, Limits{Timeout: 10 * time.Second, MaxSamples: 5, Concurrency: 2})
	if _, err := small.Range(ctx, `node_load1`, base, base.Add(29*time.Minute), time.Minute); kind(err) != KindExecution {
		t.Errorf("sample limit: %v (%s)", err, kind(err))
	}

	// A full queue fails with "unavailable" after the timeout instead of waiting forever.
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	if err := acquire(ctx, slots, 20*time.Millisecond); kind(err) != KindUnavailable {
		t.Errorf("full queue: %v", err)
	}
	<-slots
	if err := acquire(ctx, slots, time.Nanosecond); err != nil {
		t.Errorf("free slot with a tiny timeout: %v", err)
	}
}

func TestLimitsFollowSettings(t *testing.T) {
	e := newEngine(t, normal)
	lim := normal
	e.limits = func(context.Context) (Limits, error) { return lim, nil }
	if _, err := e.Range(ctx, `node_load1`, base, base.Add(29*time.Minute), time.Minute); err != nil {
		t.Fatal(err)
	}
	lim.MaxSamples = 5
	if _, err := e.Range(ctx, `node_load1`, base, base.Add(29*time.Minute), time.Minute); kind(err) != KindExecution {
		t.Errorf("a lowered limit was not applied: %v", err)
	}
}

func TestSeriesAndLabels(t *testing.T) {
	e := newEngine(t, normal)
	end := base.Add(time.Hour)
	series, err := e.Series(ctx, []string{`node_load1`, `{job="node"}`}, base, end, 0)
	if err != nil || len(series) != 2 {
		t.Fatalf("series: %v %v", series, err)
	}
	if _, err := e.Series(ctx, nil, base, end, 0); kind(err) != KindBadData {
		t.Errorf("series without match[]: %v", err)
	}
	names, err := e.LabelNames(ctx, nil, base, end, 0)
	if err != nil || !slices.Equal(names, []string{"__name__", "instance", "job"}) {
		t.Errorf("label names: %v %v", names, err)
	}
	vals, err := e.LabelValues(ctx, "instance", []string{`node_load1`}, base, end, 0)
	if err != nil || !slices.Equal(vals, []string{"192.0.2.10:9100", "192.0.2.11:9100"}) {
		t.Errorf("label values: %v %v", vals, err)
	}
	if vals, _ := e.LabelValues(ctx, "job", nil, base, end, 1); len(vals) != 1 {
		t.Errorf("limit: %v", vals)
	}
}

func TestFormatFloat(t *testing.T) {
	for v, want := range map[float64]string{1.5: "1.5", 100: "100", math.Inf(1): "+Inf", math.Inf(-1): "-Inf"} {
		if got := formatFloat(v); got != want {
			t.Errorf("%v → %s", v, got)
		}
	}
	if formatFloat(math.NaN()) != "NaN" {
		t.Error("NaN")
	}
}

func TestExactRewrite(t *testing.T) {
	e := newEngine(t, normal)
	for in, want := range map[string]string{
		`count_over_time(up[1h])`:                      `sum_over_time(up{__epiak_read__="count"}[1h])`,
		`avg_over_time(temp{job="lab"}[1d] offset 1d)`: `(sum_over_time(temp{__epiak_read__="sum",job="lab"}[1d] offset 1d) / sum_over_time(temp{__epiak_read__="count",job="lab"}[1d] offset 1d))`,
		`sum by (job) (count_over_time(up[5m]))`:       `sum by (job) (sum_over_time(up{__epiak_read__="count"}[5m]))`,
		`max_over_time(up[1h])`:                        `max_over_time(up[1h])`,
		`count_over_time(rate(x[5m])[1h:])`:            `count_over_time(rate(x[5m])[1h:])`,
	} {
		expr, err := e.parser.ParseExpr(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := exact(expr).String(); got != want {
			t.Errorf("%s\n got  %s\n want %s", in, got, want)
		}
	}
	// Over raw data the rewritten query answers like the original.
	at := base.Add(29 * time.Minute)
	for _, q := range []string{`count_over_time(node_load1[10m])`, `avg_over_time(node_load1[10m])`} {
		want, err := e.Instant(ctx, q, at)
		if err != nil {
			t.Fatal(err)
		}
		expr, _ := e.parser.ParseExpr(q)
		got, err := e.Instant(ctx, exact(expr).String(), at)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Result, want.Result) {
			t.Errorf("%s over raw: %v, want %v", q, got.Result, want.Result)
		}
	}
}

func TestVector(t *testing.T) {
	e := newEngine(t, normal)
	at := base.Add(29 * time.Minute)
	got, err := e.Vector(ctx, `node_load1 > 28`, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Value != 29 || got[0].Labels["job"] != "node" {
		t.Errorf("vector: %+v", got)
	}
	if got, err := e.Vector(ctx, `2 * 21`, at); err != nil || len(got) != 1 || got[0].Value != 42 {
		t.Errorf("scalar: %+v %v", got, err)
	}
	if _, err := e.Vector(ctx, `node_load1{`, at); err == nil {
		t.Error("a bad query gave no error")
	}
}

func TestObserveCountsEveryQuery(t *testing.T) {
	e := newEngine(t, normal)
	var seen []time.Duration
	e.Observe = func(d time.Duration) { seen = append(seen, d) }
	if _, err := e.Instant(ctx, "node_load1", base.Add(29*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Instant(ctx, "node_load1 +", base); err == nil { // a failed query is timed too
		t.Fatal("want an error")
	}
	if len(seen) != 2 || seen[0] < 0 || seen[1] < 0 {
		t.Errorf("observed %v, want one duration per query", seen)
	}
}
