// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/store"
)

type report struct {
	key     string
	failing bool
	at      time.Time
	reason  string
}

type fakeReporter struct {
	mu          sync.Mutex
	reports     []report
	maintenance bool
}

func (f *fakeReporter) Report(key string, failing bool, reason string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reports = append(f.reports, report{key, failing, at, reason})
}

func (f *fakeReporter) Excused(string, time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maintenance
}

func (f *fakeReporter) of(key string) []report {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []report
	for _, r := range f.reports {
		if r.key == key {
			out = append(out, r)
		}
	}
	return out
}

type sample struct {
	l labels.Labels
	v float64
}

type recSink struct {
	mu        sync.Mutex
	samples   []sample
	rollbacks int
}

func (s *recSink) Appender(context.Context) store.Appender { return &recApp{sink: s} }

func (s *recSink) find(name string) []sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []sample
	for _, x := range s.samples {
		if x.l.Get("__name__") == name {
			out = append(out, x)
		}
	}
	return out
}

type recApp struct {
	sink    *recSink
	pending []sample
}

func (a *recApp) Append(_ uint64, l labels.Labels, _ int64, v float64) (uint64, error) {
	a.pending = append(a.pending, sample{l, v})
	return 0, nil
}

func (a *recApp) Commit() error {
	a.sink.mu.Lock()
	defer a.sink.mu.Unlock()
	a.sink.samples = append(a.sink.samples, a.pending...)
	return nil
}

func (a *recApp) Rollback() error {
	a.sink.mu.Lock()
	defer a.sink.mu.Unlock()
	a.sink.rollbacks++
	return nil
}

type fakeSource struct{ list []inventory.Resolved }

func (f *fakeSource) Enabled(context.Context) ([]inventory.Resolved, error) { return f.list, nil }

// switchable is a prober whose result the test sets; it counts its runs.
type switchable struct {
	mu   sync.Mutex
	up   bool
	runs int
}

func (p *switchable) Run(context.Context) probe.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs++
	if p.up {
		return probe.Result{Up: true, Latency: 3 * time.Millisecond}
	}
	return probe.Result{Reason: "no reply"}
}

func (p *switchable) set(up bool) {
	p.mu.Lock()
	p.up = up
	p.mu.Unlock()
}

func (p *switchable) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs
}

type env struct {
	clk      *clock.Fake
	sched    *Scheduler
	rep      *fakeReporter
	sink     *recSink
	probers  map[int64]*switchable
	idle     chan int64
	loopsNum int
}

func newEnv(t *testing.T, cs ...inventory.Resolved) *env {
	t.Helper()
	return newEnvWith(t, nil, cs...)
}

// newEnvWith is newEnv with a chance to set the scheduler up before it starts.
func newEnvWith(t *testing.T, setup func(*Scheduler), cs ...inventory.Resolved) *env {
	t.Helper()
	e := &env{clk: clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)), rep: &fakeReporter{},
		sink: &recSink{}, probers: map[int64]*switchable{}, idle: make(chan int64, 100), loopsNum: len(cs)}
	for _, c := range cs {
		e.probers[c.ID] = &switchable{up: true}
	}
	e.sched = New(&fakeSource{list: cs}, e.sink, e.rep, e.clk, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(context.Context) time.Duration { return 10 * time.Second })
	e.sched.idle = e.idle
	if setup != nil {
		setup(e.sched)
	}
	e.sched.SetProber(func(c inventory.Check, _ string, _ func() time.Time) (probe.Prober, error) {
		return e.probers[c.ID], nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); e.sched.Stop() })
	if err := e.sched.Start(ctx); err != nil {
		t.Fatal(err)
	}
	e.settle(t)
	return e
}

// settle waits until every loop has finished what it was doing and waits on the clock again.
func (e *env) settle(t *testing.T) {
	t.Helper()
	for {
		select {
		case <-e.idle:
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

// advance moves the clock one second at a time, letting the loops run between steps.
func (e *env) advance(t *testing.T, d time.Duration) {
	t.Helper()
	for range int(d / time.Second) {
		e.clk.Advance(time.Second)
		e.settle(t)
	}
}

func check(id int64, host string, hostCheck bool) inventory.Resolved {
	return inventory.Resolved{IsHostCheck: hostCheck, Check: inventory.Check{ID: id, Host: host, Name: "c", Type: inventory.TypeTCP,
		IntervalS: 30, TimeoutS: 5, ConfirmS: 60, Enabled: true}}
}

func TestScheduleRetryAndSeries(t *testing.T) {
	e := newEnv(t, check(2, "web1", false))
	e.advance(t, offset(2, 30*time.Second)+time.Second)
	if n := len(e.rep.of("check:2")); n != 1 {
		t.Fatalf("one interval, %d results", n)
	}
	// Failing: retried every 10 s until the 60 s confirmation passes, then back to every 30 s.
	e.probers[2].set(false)
	e.advance(t, 30*time.Second) // the next scheduled run fails
	first := e.probers[2].count()
	e.advance(t, 60*time.Second)
	retried := e.probers[2].count() - first
	if retried < 5 || retried > 7 {
		t.Errorf("runs in the 60 s after a failure: %d, want about 6 (every 10 s)", retried)
	}
	before := e.probers[2].count()
	e.advance(t, 60*time.Second)
	if n := e.probers[2].count() - before; n != 2 {
		t.Errorf("runs in 60 s once confirmed: %d, want 2", n)
	}
	// Series are written for scheduled runs only.
	up := e.sink.find(MetricUp)
	secs := e.sink.find(MetricSeconds)
	if len(up) != 6 || len(secs) != 6 || len(e.sink.find(MetricLatency)) != 6 {
		t.Fatalf("samples: %d up, %d seconds", len(up), len(secs))
	}
	last := secs[len(secs)-1]
	if last.l.Get("state") != "down" || last.l.Get("maintenance") != "false" || last.v != 30 ||
		last.l.Get("host") != "web1" || last.l.Get("type") != "tcp" || up[len(up)-1].v != 0 {
		t.Errorf("last samples: %v=%v, up %v", last.l, last.v, up[len(up)-1].v)
	}
	e.rep.mu.Lock()
	e.rep.maintenance = true
	e.rep.mu.Unlock()
	e.advance(t, 30*time.Second)
	if secs := e.sink.find(MetricSeconds); secs[len(secs)-1].l.Get("maintenance") != "true" {
		t.Error("a run in maintenance is not marked")
	}
	// Stopping ends the graph series.
	e.sched.Stop()
	if up := e.sink.find(MetricUp); !isStale(up[len(up)-1].v) {
		t.Error("no stale marker after stop")
	}
}

func isStale(v float64) bool { return v != v } // the marker is a NaN

func TestServiceFailureRunsTheHostCheck(t *testing.T) {
	e := newEnv(t, check(1, "web1", true), check(2, "web1", false))
	e.advance(t, 30*time.Second)
	hostRuns := e.probers[1].count()
	if len(e.rep.of("host:web1")) == 0 || len(e.rep.of("check:1")) != 0 {
		t.Fatal("a host check must report as its host")
	}
	e.probers[1].set(false)
	e.probers[2].set(false)
	// Run the service at its next schedule; the host check must run at that moment too.
	for e.probers[2].count() == 1 {
		e.clk.Advance(time.Second)
		e.settle(t)
	}
	if e.probers[1].count() <= hostRuns {
		t.Error("the host check did not run when the service failed")
	}
	hostReports := e.rep.of("host:web1")
	svc := e.rep.of("check:2")
	if !hostReports[len(hostReports)-1].failing || !hostReports[len(hostReports)-1].at.Equal(svc[len(svc)-1].at) {
		t.Errorf("host result %+v, service %+v", hostReports[len(hostReports)-1], svc[len(svc)-1])
	}
}

// TestFailureRunsTheVantageHostChecks: a check of another host that begins to fail runs the host
// check of the host that is Epiak's path to the network at once, so the engine hears from it
// before it decides (spec 019, FR-004).
func TestFailureRunsTheVantageHostChecks(t *testing.T) {
	e := newEnvWith(t, func(s *Scheduler) {
		s.SetVantage(func(context.Context) []string { return []string{"gw"} })
	}, check(1, "gw", true), check(2, "web1", true), check(3, "web1", false))
	e.advance(t, 30*time.Second)
	gwRuns := e.probers[1].count()
	e.probers[3].set(false)
	for e.probers[3].count() == 1 {
		e.clk.Advance(time.Second)
		e.settle(t)
	}
	if e.probers[1].count() <= gwRuns {
		t.Error("the vantage host's check did not run when the service failed")
	}
	gw, svc := e.rep.of("host:gw"), e.rep.of("check:3")
	if !gw[len(gw)-1].at.Equal(svc[len(svc)-1].at) {
		t.Errorf("vantage host result %+v, service %+v", gw[len(gw)-1], svc[len(svc)-1])
	}
}

func TestTLSNotice(t *testing.T) {
	c := check(3, "web1", false)
	c.Type = inventory.TypeTLS
	e := newEnv(t)
	e.probers[3] = &switchable{}
	e.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result {
			return probe.Result{Up: true, NoticeDue: true, NotAfter: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)}
		}), nil
	})
	e.sched.source = &fakeSource{list: []inventory.Resolved{c}}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.advance(t, 30*time.Second)
	n := e.rep.of("check:3/notice")
	if len(n) == 0 || !n[0].failing {
		t.Errorf("notice: %+v", n)
	}
	// The expiry is a series, for dashboards that count the days left.
	if exp := e.sink.find(MetricTLSExpiry); len(exp) == 0 || exp[len(exp)-1].v != float64(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix()) {
		t.Errorf("expiry series: %+v", exp)
	}
}

type proberFunc func() probe.Result

func (f proberFunc) Run(context.Context) probe.Result { return f() }

// gatedProber is a host check that is slow to finish: it reports when its loop is cancelled, then
// returns only when the gate is closed.
type gatedProber struct {
	entered  chan<- struct{}
	stopping chan<- struct{}
	gate     <-chan struct{}
}

func (p gatedProber) Run(ctx context.Context) probe.Result {
	select {
	case p.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case p.stopping <- struct{}{}:
	default:
	}
	<-p.gate
	return probe.Result{Up: true}
}

// TestReloadWaitingForLoopDoesNotBlockServiceFailure: a service failure runs the host check, which
// takes the scheduler's lock. Reload must not hold that lock while it waits for a loop to stop
// (finding 2).
func TestReloadWaitingForLoopDoesNotBlockServiceFailure(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	idle := make(chan int64, 100)
	entered := make(chan struct{}, 1)
	stopping := make(chan struct{}, 1)
	gate := make(chan struct{})
	svc := &switchable{up: true}
	src := &fakeSource{list: []inventory.Resolved{check(1, "web1", true), check(2, "web1", false)}}
	s := New(src, &recSink{}, &fakeReporter{}, clk, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(context.Context) time.Duration { return 10 * time.Second })
	s.idle = idle
	s.SetProber(func(c inventory.Check, _ string, _ func() time.Time) (probe.Prober, error) {
		if c.ID == 1 {
			return gatedProber{entered: entered, stopping: stopping, gate: gate}, nil
		}
		return svc, nil
	})
	settle := func() {
		for {
			select {
			case <-idle:
			case <-time.After(50 * time.Millisecond):
				return
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	settle()
	clk.Advance(30 * time.Second) // both first runs: the host check blocks, the service is up
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the host check did not start")
	}
	settle()

	// The target edit restarts the host check only, so Reload waits for that loop while the
	// service loop keeps running.
	svc.set(false)
	src.list[0].IntervalS = 60
	done := make(chan error, 1)
	go func() { done <- s.Reload(ctx) }()
	select {
	case <-stopping:
	case <-time.After(5 * time.Second):
		t.Fatal("Reload did not cancel the host check")
	}
	clk.Advance(offset(2, 30*time.Second) + time.Second) // the service's next run fails
	select {
	case <-idle: // the service loop has finished handling its failure
	case <-time.After(time.Second):
		t.Fatal("the service check did not finish its failure while Reload waited for the host check")
	}
	close(gate)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Reload did not return")
	}
}

// TestSchedulerLag: a scheduled run that starts late reports how late; one on time reports zero.
func TestSchedulerLag(t *testing.T) {
	var mu sync.Mutex
	var lags []time.Duration
	e := newEnvWith(t, func(s *Scheduler) {
		s.SetLag(func(d time.Duration) { mu.Lock(); lags = append(lags, d); mu.Unlock() })
	}, check(2, "web1", false))
	first := offset(2, 30*time.Second)
	e.clk.Advance(first + 7*time.Second) // the clock jumps: the first run is 7 s late
	e.settle(t)
	e.advance(t, 30*time.Second) // the next ones are on time, a second at a time
	mu.Lock()
	defer mu.Unlock()
	if len(lags) < 2 || lags[0] != 7*time.Second {
		t.Fatalf("lags = %v, want the first to be 7s", lags)
	}
	if lags[1] > time.Second {
		t.Errorf("an on-time run reported %v", lags[1])
	}
}

// TestRecheckRunsTheFailingChecksOfOneHost: only the host's checks that are down run again, now,
// out of schedule; each says whether it is up, and the engine is told as for any other run.
func TestRecheckRunsTheFailingChecksOfOneHost(t *testing.T) {
	e := newEnv(t, check(1, "web1", true), check(2, "web1", false), check(3, "db1", false), check(4, "web1", false))
	e.advance(t, 31*time.Second)
	for _, id := range []int64{1, 2, 3} {
		e.probers[id].set(false)
	}
	e.advance(t, 31*time.Second) // all three are down now; check 4 stays up
	before := map[int64]int{}
	for id, p := range e.probers {
		before[id] = p.count()
	}
	e.probers[2].set(true) // the action fixed the service, not the host check

	got := e.sched.Recheck(context.Background(), "web1")
	if len(got) != 2 || got[0].Key != "host:web1" || got[0].Up || got[1].Key != "check:2" || !got[1].Up {
		t.Fatalf("recheck = %+v", got)
	}
	if got[0].Reason != "no reply" {
		t.Errorf("reason = %q", got[0].Reason)
	}
	for id, want := range map[int64]int{1: 1, 2: 1, 3: 0, 4: 0} {
		if n := e.probers[id].count() - before[id]; n < want || (want == 0 && n != 0) {
			t.Errorf("check %d ran %d times more, want %d", id, n, want)
		}
	}
	if last := e.rep.of("check:2"); last[len(last)-1].failing {
		t.Error("the engine was not told check 2 is up")
	}
	if none := e.sched.Recheck(context.Background(), "nowhere"); len(none) != 0 {
		t.Errorf("a host with no checks: %+v", none)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = e.sched.Recheck(ctx, "web1") // must return, not hang
}

// stopsTogether is a prober that, once canceled, waits until every run in flight was canceled too.
type stopsTogether struct {
	started  chan struct{}
	canceled *sync.WaitGroup
	alone    chan struct{} // closed when a run waited for the others in vain
	once     *sync.Once
}

func (p stopsTogether) Run(ctx context.Context) probe.Result {
	p.started <- struct{}{}
	<-ctx.Done()
	p.canceled.Done()
	all := make(chan struct{})
	go func() { p.canceled.Wait(); close(all) }()
	select {
	case <-all:
	case <-time.After(2 * time.Second):
		p.once.Do(func() { close(p.alone) })
	}
	return probe.Result{}
}

// The runs in flight are canceled together: one at a time, a stop with many hosts off took over a
// minute, while the engine called every agent silent.
func TestStopCancelsEveryRunAtOnce(t *testing.T) {
	const n = 3
	e := newEnv(t)
	p := stopsTogether{started: make(chan struct{}, n), canceled: &sync.WaitGroup{}, alone: make(chan struct{}), once: &sync.Once{}}
	p.canceled.Add(n)
	e.sched.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) { return p, nil })
	e.sched.source = &fakeSource{list: []inventory.Resolved{check(1, "a", false), check(2, "b", false), check(3, "c", false)}}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.advance(t, 30*time.Second)
	for range n {
		select {
		case <-p.started:
		case <-time.After(5 * time.Second):
			t.Fatal("a check did not start")
		}
	}
	e.sched.Stop()
	select {
	case <-p.alone:
		t.Error("a run was waited for before the others were canceled")
	default:
	}
}
