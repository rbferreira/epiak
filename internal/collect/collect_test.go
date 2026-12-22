// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/keep"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/targets"
)

type sample struct {
	l  labels.Labels
	ts int64
	v  float64
}

// recSink records committed samples.
type recSink struct {
	mu      sync.Mutex
	samples []sample
}

type recApp struct {
	s   *recSink
	buf []sample
}

func (s *recSink) Appender(context.Context) store.Appender { return &recApp{s: s} }
func (a *recApp) Append(_ uint64, l labels.Labels, ts int64, v float64) (uint64, error) {
	a.buf = append(a.buf, sample{l, ts, v})
	return 0, nil
}
func (a *recApp) Commit() error {
	a.s.mu.Lock()
	a.s.samples = append(a.s.samples, a.buf...)
	a.s.mu.Unlock()
	return nil
}
func (a *recApp) Rollback() error { return nil }

// find returns the samples of a metric name, in order.
func (s *recSink) find(name string) []sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sample
	for _, x := range s.samples {
		if x.l.Get(model.MetricNameLabel) == name {
			out = append(out, x)
		}
	}
	return out
}

const body = `# HELP node_load1 1m load average.
# TYPE node_load1 gauge
node_load1 0.5
# TYPE node_systemd_unit_state gauge
node_systemd_unit_state{name="ssh.service",state="active"} 1
node_systemd_unit_state{name="ssh.service",state="failed"} 0
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle",job="exporter-own"} 123.5
node_load1 0.7
`

func TestIngest(t *testing.T) {
	sink := &recSink{}
	app := sink.Appender(context.Background())
	target := labels.FromStrings("instance", "192.0.2.10:9100", "job", "node-a", "site", "lab")
	seen := map[string]labels.Labels{}
	res, err := ingest(app, []byte(body), "text/plain; version=0.0.4", 1000, target,
		newFilter("drop", []string{"node_systemd_*"}, nil), 0, seen)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.Commit()
	if res.offered != 5 || res.kept != 2 {
		t.Errorf("offered %d kept %d, want 5 and 2 (systemd dropped, repeated node_load1 skipped)", res.offered, res.kept)
	}
	load := sink.find("node_load1")
	if len(load) != 1 || load[0].v != 0.5 || load[0].ts != 1000 || load[0].l.Get("site") != "lab" || load[0].l.Get("job") != "node-a" {
		t.Errorf("node_load1: %+v", load)
	}
	cpu := sink.find("node_cpu_seconds_total")
	if len(cpu) != 1 || cpu[0].l.Get("job") != "node-a" || cpu[0].l.Get("exported_job") != "exporter-own" {
		t.Errorf("label conflict: %+v", cpu)
	}
	if len(sink.find("node_systemd_unit_state")) != 0 {
		t.Error("dropped series stored")
	}
	if md := res.metadata["node_load1"]; md.Type != "gauge" || md.Help != "1m load average." {
		t.Errorf("metadata: %+v", res.metadata)
	}
	if res.metadata["node_cpu_seconds_total"].Type != "counter" {
		t.Errorf("counter metadata: %+v", res.metadata)
	}
}

func TestIngestKeepListAndLimit(t *testing.T) {
	sink := &recSink{}
	app := sink.Appender(context.Background())
	res, err := ingest(app, []byte(body), "text/plain", 1, labels.FromStrings("job", "x"),
		newFilter("keep", []string{"node_systemd_*", "node_cpu*"}, nil), 2, map[string]labels.Labels{})
	if err != nil {
		t.Fatal(err)
	}
	_ = app.Commit()
	if res.kept != 2 || !res.limitHit || len(sink.find("node_load1")) != 0 {
		t.Errorf("keep+limit: %+v", res)
	}
}

// refusingApp refuses the samples of one metric, as the storage refuses one out of its window.
type refusingApp struct {
	recApp
	name string
}

func (a *refusingApp) Append(ref uint64, l labels.Labels, ts int64, v float64) (uint64, error) {
	if l.Get(model.MetricNameLabel) == a.name {
		return 0, errors.New("out of bounds")
	}
	return a.recApp.Append(ref, l, ts, v)
}

// A sample the storage refuses is not counted as kept (#707).
func TestIngestCountsWhatWasStored(t *testing.T) {
	app := &refusingApp{recApp: recApp{s: &recSink{}}, name: "node_load1"}
	res, err := ingest(app, []byte(body), "text/plain", 1, labels.FromStrings("job", "x"), nil, 0, map[string]labels.Labels{})
	if err != nil || res.offered != 5 || res.kept != 3 {
		t.Errorf("offered %d kept %d (%v), want 5 and 3", res.offered, res.kept, err)
	}
}

func TestIngestOpenMetrics(t *testing.T) {
	om := "# TYPE requests counter\nrequests_total 7\n# EOF\n"
	sink := &recSink{}
	app := sink.Appender(context.Background())
	res, err := ingest(app, []byte(om), "application/openmetrics-text; version=1.0.0", 5, labels.FromStrings("job", "x"), nil, 0, map[string]labels.Labels{})
	if err != nil || res.kept != 1 {
		t.Fatalf("openmetrics: %+v, %v", res, err)
	}
}

func TestFilterPatterns(t *testing.T) {
	f := newFilter("drop", []string{"node_network_*", "go_*"}, nil)
	for name, want := range map[string]bool{"node_network_up": false, "go_goroutines": false, "node_load1": true} {
		if f.allows(name) != want {
			t.Errorf("drop %s = %v", name, !want)
		}
	}
	if (*filter)(nil).allows("anything") != true {
		t.Error("no filter must keep everything")
	}
}

// A target's host package filters node_exporter's series, label by label, after the target's own
// filter; the exporter's other families answer only to the target (spec 005, research R5).
func TestFilterWithPackage(t *testing.T) {
	set, err := keep.Compile([]keep.Rule{
		{Name: "node_network_receive_bytes_total", Drop: map[string]string{"device": "lo|veth.*"}},
		{Name: "node_load1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		f      *filter
		series labels.Labels
		want   bool
	}{
		{newFilter("", nil, set), labels.FromStrings("__name__", "node_network_receive_bytes_total", "device", "eth0"), true},
		{newFilter("", nil, set), labels.FromStrings("__name__", "node_network_receive_bytes_total", "device", "veth1a"), false},
		{newFilter("", nil, set), labels.FromStrings("__name__", "node_load5"), false},
		{newFilter("", nil, set), labels.FromStrings("__name__", "go_goroutines"), true},                   // not node_exporter's family
		{newFilter("drop", []string{"go_*"}, set), labels.FromStrings("__name__", "go_goroutines"), false}, // the target's own filter
		{newFilter("drop", []string{"node_load*"}, set), labels.FromStrings("__name__", "node_load1"), false},
	} {
		if got := tc.f.allowsSeries(tc.series); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.series, got, tc.want)
		}
	}
	if newFilter("", nil, nil) != nil {
		t.Error("no target filter and no package must be no filter")
	}
}

// fakeTargets is a Source with a fixed list.
type fakeTargets struct{ list []targets.Resolved }

func (f *fakeTargets) Enabled(context.Context) ([]targets.Resolved, error) { return f.list, nil }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestManagerCollectsAndMarksStale(t *testing.T) {
	var mu sync.Mutex
	failing := false
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer exporter-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if failing {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "node_load1 0.5\n")
	}))
	defer exporter.Close()

	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	sink := &recSink{}
	src := &fakeTargets{list: []targets.Resolved{{
		Target: targets.Target{Name: "node-a", URL: exporter.URL + "/metrics", IntervalS: 15, TimeoutS: 5,
			Auth: targets.Auth{Kind: "bearer"}, Enabled: true},
		Secret: "exporter-token",
	}}}
	m := New(sink, src, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 10000 })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the loop to wait", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second) // past the start offset
	waitFor(t, "a first collection", func() bool { s, _ := m.Status("node-a"); return s.Health == "up" })
	st, _ := m.Status("node-a")
	if st.SeriesOffered != 1 || st.SeriesKept != 1 || st.LastError != "" {
		t.Errorf("status: %+v", st)
	}
	// The start offset may be zero, so there can already be more than one collection.
	up := sink.find("up")
	if len(up) == 0 || up[len(up)-1].v != 1 || up[0].l.Get("instance") != strings.TrimPrefix(exporter.URL, "http://") {
		t.Errorf("up: %+v", up)
	}

	mu.Lock()
	failing = true
	mu.Unlock()
	waitFor(t, "the ticker", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second)
	waitFor(t, "a failed collection", func() bool { s, _ := m.Status("node-a"); return s.Health == "down" })
	st, _ = m.Status("node-a")
	if !strings.Contains(st.LastError, "500") {
		t.Errorf("error: %q", st.LastError)
	}
	load := sink.find("node_load1")
	if n := len(load); n < 2 || load[n-2].v != 0.5 || !value.IsStaleNaN(load[n-1].v) {
		t.Errorf("node_load1 after a failure should end with a stale marker: %+v", load)
	}
	if up := sink.find("up"); up[len(up)-1].v != 0 {
		t.Errorf("up after a failure: %+v", up)
	}

	// Removing the target stops its loop.
	src.list = nil
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Status("node-a"); ok {
		t.Error("removed target still has a loop")
	}
}

func TestBuiltinTarget(t *testing.T) {
	reg := prometheus.NewRegistry()
	g := prometheus.NewGauge(prometheus.GaugeOpts{Name: "epiak_test_gauge", Help: "test"})
	g.Set(42)
	reg.MustRegister(g)
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	sink := &recSink{}
	m := New(sink, &fakeTargets{}, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 0 })
	m.AddBuiltin(reg, 15*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the loop to wait", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second)
	waitFor(t, "a collection", func() bool { return len(sink.find("epiak_test_gauge")) == 1 })
	got := sink.find("epiak_test_gauge")[0]
	if got.v != 42 || got.l.Get("job") != BuiltinName {
		t.Errorf("builtin sample: %+v", got)
	}
	if math.IsNaN(got.v) {
		t.Error("NaN")
	}
}

// TestHostLabel: the series of a target attached to a host carry the host's name (spec 004).
func TestHostLabel(t *testing.T) {
	for host, want := range map[string]string{"web1": "web1", "": ""} {
		cfg, err := targetConfig(targets.Resolved{Target: targets.Target{Name: "node", URL: "http://192.0.2.10:9100/metrics",
			Host: host, Labels: map[string]string{"site": "a"}}}, 100)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.labels.Get("host"); got != want || cfg.labels.Get("site") != "a" || cfg.labels.Get("job") != "node" {
			t.Errorf("host %q: labels %v", host, cfg.labels)
		}
	}
	// The exporter's own host label is kept as exported_host, as for job and instance.
	got := withTargetLabels(labels.FromStrings("__name__", "x", "host", "inner"), labels.FromStrings("host", "web1"))
	if got.Get("host") != "web1" || got.Get("exported_host") != "inner" {
		t.Errorf("merged: %v", got)
	}
}

// blockingSink holds the first collection of a loop at its first write, until the loop has been
// stopped and then released.
type blockingSink struct {
	recSink
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingSink) Appender(ctx context.Context) store.Appender {
	s.once.Do(func() {
		close(s.entered)
		<-ctx.Done()
		<-s.release
	})
	return s.recSink.Appender(ctx)
}

// TestReloadReturnsWhileLoopIsWriting: a loop that has passed its stop check and is writing its
// results must not deadlock a Reload that is waiting for that loop to stop (finding 1).
func TestReloadReturnsWhileLoopIsWriting(t *testing.T) {
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "# TYPE node_load1 gauge\nnode_load1 0.5\n")
	}))
	defer exporter.Close()

	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	sink := &blockingSink{entered: make(chan struct{}), release: make(chan struct{})}
	src := &fakeTargets{list: []targets.Resolved{{
		Target: targets.Target{Name: "node-a", URL: exporter.URL + "/metrics", IntervalS: 15, TimeoutS: 5, Enabled: true},
	}}}
	m := New(sink, src, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 10000 })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the loop to wait", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second)
	select {
	case <-sink.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no collection reached the sink")
	}

	// A target edit restarts the loop. The sink releases the loop only after Reload has cancelled
	// it, so the loop reaches its metadata update while Reload waits for it.
	src.list[0].IntervalS = 30
	done := make(chan error, 1)
	go func() { done <- m.Reload(ctx) }()
	close(sink.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Reload did not return")
	}
}

// A body that stops parsing half-way is a failed scrape: nothing of it is stored, its series go
// stale and the result is reported as a failure.
func TestParseErrorIsAFailedScrape(t *testing.T) {
	var mu sync.Mutex
	broken := false
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			_, _ = io.WriteString(w, "node_load1 0.9\nnode_other 1\nthis is { not valid\n")
			return
		}
		_, _ = io.WriteString(w, "node_load1 0.5\n")
	}))
	defer exporter.Close()

	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	sink := &recSink{}
	src := &fakeTargets{list: []targets.Resolved{{
		Target: targets.Target{Name: "node-a", URL: exporter.URL + "/metrics", IntervalS: 15, TimeoutS: 5, Enabled: true},
	}}}
	m := New(sink, src, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 10000 })
	var rmu sync.Mutex
	var results []bool
	m.OnResult = func(_ string, ok bool, _ string, _ time.Time) {
		rmu.Lock()
		results = append(results, ok)
		rmu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the loop to wait", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second)
	waitFor(t, "a first collection", func() bool { s, _ := m.Status("node-a"); return s.Health == "up" })

	mu.Lock()
	broken = true
	mu.Unlock()
	waitFor(t, "the ticker", func() bool { return clk.Waiters() > 0 })
	clk.Advance(15 * time.Second)
	waitFor(t, "the failed collection", func() bool { s, _ := m.Status("node-a"); return s.Health == "down" })

	for _, x := range sink.find("node_load1") {
		if x.v == 0.9 {
			t.Errorf("a sample of the broken body was stored: %+v", sink.find("node_load1"))
		}
	}
	if len(sink.find("node_other")) != 0 {
		t.Errorf("a sample of the broken body was stored: %+v", sink.find("node_other"))
	}
	load := sink.find("node_load1")
	if n := len(load); n == 0 || !value.IsStaleNaN(load[n-1].v) {
		t.Errorf("node_load1 should end with a stale marker: %+v", load)
	}
	if up := sink.find("up"); up[len(up)-1].v != 0 {
		t.Errorf("up after a parse error: %+v", up)
	}
	rmu.Lock()
	defer rmu.Unlock()
	if n := len(results); n < 2 || results[n-1] {
		t.Errorf("results = %v, want the last to be a failure", results)
	}
}

// TestOneBrokenTargetDoesNotHoldBackTheOthers: a stored target that cannot start (an address that
// no longer parses, after an import or a restore) is skipped; the others start (#386).
func TestOneBrokenTargetDoesNotHoldBackTheOthers(t *testing.T) {
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "# TYPE node_load1 gauge\nnode_load1 0.5\n")
	}))
	defer exporter.Close()
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	src := &fakeTargets{list: []targets.Resolved{
		{Target: targets.Target{Name: "broken", URL: "http://[::1", IntervalS: 15, TimeoutS: 5, Enabled: true}},
		{Target: targets.Target{Name: "node-a", URL: exporter.URL + "/metrics", IntervalS: 15, TimeoutS: 5, Enabled: true}},
	}}
	m := New(&recSink{}, src, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 10000 })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := m.Reload(ctx); err != nil {
		t.Fatalf("a broken target stopped the reload: %v", err)
	}
	waitFor(t, "the good target's loop", func() bool { return clk.Waiters() > 0 })
	// What the exporter declared is known by family, for the rollups (#386).
	clk.Advance(15 * time.Second)
	waitFor(t, "the declared type", func() bool { return m.Type("node_load1") == "gauge" })
	if m.Type("not_collected") != "" {
		t.Error("a family no target declared has a type")
	}
	// A running target whose stored configuration breaks keeps collecting with the one it had.
	src.list[1].URL = "http://[::1"
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	_, running := m.loops["node-a"]
	m.mu.Unlock()
	if !running {
		t.Error("a running target that broke was stopped")
	}
	m.Stop()
}
