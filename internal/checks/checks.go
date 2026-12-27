// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package checks runs every enabled check at its interval (spec 002, Story 1; research R4, R5).
// After a failure it re-runs the check at a short retry interval until it recovers or the
// confirmation time passes, and the first failure of a host's check runs the host check at once
// (clarification of 2026-10-14). Every result goes to the incident engine; each scheduled run also
// writes the check's series.
package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/store"
)

// Series names (research R5).
const (
	MetricUp      = "epiak_check_up"
	MetricLatency = "epiak_check_latency_seconds"
	MetricSeconds = "epiak_check_seconds"
	// MetricTLSExpiry is when a TLS check's certificate expires, in Unix seconds, as Blackbox's
	// probe_ssl_earliest_cert_expiry: dashboards subtract time() from it.
	MetricTLSExpiry = "epiak_check_tls_expiry_timestamp_seconds"
	// MetricDownload and MetricUpload are what a speed check measured, in bits per second
	// (spec 075).
	MetricDownload = "epiak_check_download_bits_per_second"
	MetricUpload   = "epiak_check_upload_bits_per_second"
	// MetricLocalValue is the number a local check printed (spec 003, FR-013).
	MetricLocalValue = "epiak_local_check_value"
)

// Reporter receives every result: the incident engine.
type Reporter interface {
	Report(key string, failing bool, reason string, at time.Time)
	// Excused says that key is in maintenance or an on-demand machine that is off: the time is then
	// written as maintenance, and availability leaves it out.
	Excused(key string, at time.Time) bool
}

// Source lists the enabled checks: the inventory.
type Source interface {
	Enabled(ctx context.Context) ([]inventory.Resolved, error)
}

// Sink is where samples go: the raw storage.
type Sink interface {
	Appender(ctx context.Context) store.Appender
}

// Status is a check's last result, kept in memory and served by the API.
type Status struct {
	State        string     `json:"state"` // up, down or unknown
	LastResultAt *time.Time `json:"last_result_at"`
	LatencyMs    *float64   `json:"latency_ms"`
	LastError    string     `json:"last_error" i18n:"coded"`
	// Speed checks only: the last measurement, in Mbit/s.
	DownloadMbps *float64 `json:"download_mbps,omitempty"`
	UploadMbps   *float64 `json:"upload_mbps,omitempty"`
	// Vantages is the last round of each vantage, for a check that runs from more than the server
	// (spec 092); absent otherwise.
	Vantages []VantageStatus `json:"vantage_status,omitempty"`
}

// ProberFunc builds the prober for a check; probe.New, or a fake in tests.
type ProberFunc func(c inventory.Check, secret string, now func() time.Time) (probe.Prober, error)

// Scheduler runs one loop per enabled check.
type Scheduler struct {
	source   Source
	sink     Sink
	reporter Reporter
	clock    clock.Clock
	log      *slog.Logger
	retry    func(context.Context) time.Duration
	prober   ProberFunc
	startAt  func(c inventory.Check, interval time.Duration) time.Duration // nil: startOffset
	// speedSlot lets one speed run go at a time: two tests at once measure each other, and on two
	// links they would stay locked together (spec 075).
	speedSlot chan struct{}

	// reloadMu is held for the whole of Reload and Stop, so they never interleave. mu guards the
	// fields below and is never held while waiting for a loop to stop.
	reloadMu sync.Mutex
	mu       sync.Mutex
	base     context.Context
	loops    map[int64]*loop
	hosts    map[string]int64  // host name → id of its host check, for the trigger
	vantage  []string          // hosts that are Epiak's own path to the network (spec 019)
	external map[int64]*Status // local checks: run by agents, recorded here

	vantageOf func(context.Context) []string // who the vantage hosts are; nil: none

	lag func(time.Duration) // told how late each scheduled run started; nil: not told

	landingChanged func()       // told when a check's landing is set, changes or is dropped; nil: not told
	landingStore   LandingStore // keeps the landings across a restart; nil: memory only

	probes ProbeSender  // sends runs to agents (spec 092); nil: every agent vantage is unknown
	jobs   atomic.Int64 // the last run number sent to an agent

	idle chan<- int64 // tests: each loop sends its id when it starts waiting
}

// New returns a Scheduler. retry gives the retry interval after a failure (setting check_retry_s).
func New(source Source, sink Sink, reporter Reporter, clk clock.Clock, log *slog.Logger, retry func(context.Context) time.Duration) *Scheduler {
	s := &Scheduler{source: source, sink: sink, reporter: reporter, clock: clk, log: log, retry: retry,
		prober: newProber, speedSlot: make(chan struct{}, 1), loops: map[int64]*loop{}, hosts: map[string]int64{}, external: map[int64]*Status{}}
	s.jobs.Store(time.Now().UnixNano()) // run numbers do not repeat across restarts: an old answer matches nothing
	return s
}

// SetLag sets who is told how long after its due time each scheduled run started. Call it
// before Start.
func (s *Scheduler) SetLag(f func(time.Duration)) { s.lag = f }

// SetVantage sets where to read the hosts that are Epiak's own path to the network. When a check
// run from here starts to fail, their host checks run at once, so the engine knows whether the
// network is the cause before it decides (spec 019, FR-004). Call it before Start.
func (s *Scheduler) SetVantage(f func(context.Context) []string) { s.vantageOf = f }

// newProber builds a check's prober as the server runs it: with the system's resolver and dialer.
func newProber(c inventory.Check, secret string, now func() time.Time) (probe.Prober, error) {
	return probe.New(c.Type, c.Params, secret, now)
}

// SetProber replaces how probers are built, for tests.
func (s *Scheduler) SetProber(f ProberFunc) { s.prober = f }

// SetStartOffset replaces when each check first runs after it starts (by default spread over its
// interval, so a large installation does not run everything at once). `epiak demo` uses it so that
// every check has a state from the first seconds. Call it before Start.
func (s *Scheduler) SetStartOffset(f func(c inventory.Check, interval time.Duration) time.Duration) {
	s.startAt = f
}

// Start runs the loops until ctx ends. Each check starts from where it landed before the server's
// restart, kept by the landing store (#649).
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	s.base = ctx
	s.mu.Unlock()
	var stored map[int64]string
	if s.landingStore != nil {
		var err error
		if stored, err = s.landingStore.Landings(ctx); err != nil {
			s.log.Error("reading where the checks land failed", "err", err)
		}
	}
	return s.reload(ctx, stored)
}

// Reload reads the enabled checks and starts, restarts or stops loops to match.
func (s *Scheduler) Reload(ctx context.Context) error { return s.reload(ctx, nil) }

// reload is Reload; stored gives, by check id, where each check landed before a restart.
func (s *Scheduler) reload(ctx context.Context, stored map[int64]string) error {
	// dropped: a stopped check had a landing, forgotten with the check (spec 116); or the start
	// brought stored ones, which the engine learns at its next apply.
	dropped := len(stored) > 0
	var forget []int64 // the landings dropped, forgotten in the store too
	defer func() {
		if dropped && s.landingChanged != nil {
			s.landingChanged() // registered first: it runs once the locks below are released
		}
	}()
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	cs, err := s.source.Enabled(ctx)
	if err != nil {
		return fmt.Errorf("checks: %w", err)
	}
	want := map[int64]inventory.Resolved{}
	hosts := map[string]int64{}
	locals := map[int64]bool{}
	for _, c := range cs {
		if c.Type == inventory.TypeLocal {
			locals[c.ID] = true
			continue // the host's agent runs it; Record takes its results
		}
		if !runsAnywhere(c.Check) {
			continue // its agents' hosts were removed: it runs nowhere until it is edited (spec 092)
		}
		want[c.ID] = c
		if c.IsHostCheck {
			hosts[c.Host] = c.ID
		}
	}
	var vantage []string
	if s.vantageOf != nil {
		vantage = s.vantageOf(ctx)
	}
	s.mu.Lock()
	s.hosts = hosts
	s.vantage = vantage
	for id := range s.external {
		if !locals[id] {
			delete(s.external, id) // removed or disabled
		}
	}
	stopping := map[int64]*loop{}
	for id, l := range s.loops {
		if c, ok := want[id]; !ok || fingerprint(c) != l.key {
			stopping[id] = l
			delete(s.loops, id)
		}
	}
	s.mu.Unlock()
	// A loop that fails a check takes mu in triggerHost, so the loops stop without it held. A check
	// changed in what it does not test (its name, its interval) keeps where it lands: its new loop
	// starts from it, as FR-030 keeps it while the check fails (#649).
	kept := map[int64]landing{}
	for id, addr := range stored {
		kept[id] = landing{addr: addr}
	}
	for id, l := range stopping {
		l.stop()
		l.mu.Lock()
		if c, ok := want[id]; ok && reflect.DeepEqual(c.Params, l.c.Params) {
			kept[id] = l.land
		} else if l.land.addr != "" {
			dropped, forget = true, append(forget, id)
		}
		l.mu.Unlock()
	}
	for id := range stored {
		if _, ok := want[id]; !ok {
			dropped, forget = true, append(forget, id)
		}
	}
	s.mu.Lock()
	for id, c := range want {
		if _, running := s.loops[id]; running {
			continue
		}
		p, err := s.prober(c.Check, c.Secret, s.clock.Now)
		if err != nil {
			s.log.Error("check cannot run", "check", c.DisplayName(), "err", err)
			if kept[id].addr != "" {
				dropped, forget = true, append(forget, id)
			}
			continue
		}
		l := &loop{c: c, key: fingerprint(c), s: s, prober: p, trigger: make(chan struct{}, 1), recheck: make(chan chan Recheck), done: make(chan struct{}),
			land: kept[id]}
		l.status.State = "unknown"
		parent := s.base
		if parent == nil {
			parent = ctx
		}
		loopCtx, cancel := context.WithCancel(parent)
		l.cancel = cancel
		s.loops[id] = l
		go l.run(loopCtx)
	}
	s.mu.Unlock()
	if s.landingStore != nil {
		for _, id := range forget {
			if err := s.landingStore.SetLanding(ctx, id, ""); err != nil {
				s.log.Error("forgetting where a check lands failed", "check", id, "err", err)
			}
		}
	}
	return nil
}

// Stop ends every loop, ending their series.
func (s *Scheduler) Stop() {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	s.mu.Lock()
	loops := s.loops
	s.loops = map[int64]*loop{}
	s.mu.Unlock()
	for _, l := range loops {
		l.cancel() // all before waiting for any: one at a time, the runs in flight add up
	}
	for _, l := range loops {
		<-l.done
	}
}

// Status returns a check's last result.
func (s *Scheduler) Status(id int64) Status {
	s.mu.Lock()
	l, ok := s.loops[id]
	ext := s.external[id]
	s.mu.Unlock()
	if ext != nil {
		return *ext
	}
	if !ok {
		return Status{State: "unknown"}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status
}

// Recheck is the result of running a failing check again on request.
type Recheck struct {
	Key    string // the object the check reports for
	Name   string
	Up     bool
	Reason string `i18n:"coded"` // why it still fails, as the check words it
}

// Recheck runs the checks of host that Epiak runs and whose last result is down, once, now and out
// of schedule, and returns what each said (spec 045). Each result is reported to the incident
// engine as any other. Checks the host's agent runs are not here: they report by themselves.
// A check that does not answer before ctx ends is left out.
func (s *Scheduler) Recheck(ctx context.Context, host string) []Recheck {
	s.mu.Lock()
	var failing []*loop
	for _, l := range s.loops {
		if l.c.Host != host {
			continue
		}
		l.mu.Lock()
		down := l.status.State == "down"
		l.mu.Unlock()
		if down {
			failing = append(failing, l)
		}
	}
	s.mu.Unlock()
	slices.SortFunc(failing, func(a, b *loop) int { return int(a.c.ID - b.c.ID) })
	replies := make([]chan Recheck, len(failing))
	for i, l := range failing {
		replies[i] = make(chan Recheck, 1)
		go func() {
			select {
			case l.recheck <- replies[i]:
			case <-ctx.Done():
				close(replies[i])
			case <-l.done:
				close(replies[i])
			}
		}()
	}
	out := make([]Recheck, 0, len(failing))
	for _, ch := range replies {
		select {
		case r, ok := <-ch:
			if ok {
				out = append(out, r)
			}
		case <-ctx.Done():
		}
	}
	return out
}

// triggerVantage runs the host checks of the vantage hosts now, for a check of another host that
// has just begun to fail.
func (s *Scheduler) triggerVantage(c inventory.Check) {
	s.mu.Lock()
	vantage := s.vantage
	s.mu.Unlock()
	if slices.Contains(vantage, c.Host) {
		return // the vantage host's own checks say nothing about the path
	}
	for _, h := range vantage {
		s.triggerHost(h)
	}
}

// triggerHost runs the host check of host now, out of schedule.
func (s *Scheduler) triggerHost(host string) {
	s.mu.Lock()
	l := s.loops[s.hosts[host]]
	s.mu.Unlock()
	if l == nil {
		return
	}
	select {
	case l.trigger <- struct{}{}:
	default:
	}
}

func fingerprint(c inventory.Resolved) string {
	b, _ := json.Marshal(c) // includes the secret, so a new password restarts the loop
	return string(b) + fmt.Sprint(c.IsHostCheck)
}

// offset spreads checks over their interval so they do not all run at the same instant.
func offset(id int64, interval time.Duration) time.Duration {
	h := fnv.New64a()
	_, _ = fmt.Fprint(h, id)
	return time.Duration(h.Sum64() % uint64(interval))
}

// A speed check is spread over minutes, not over its interval: with one run every six hours, a
// restart or an edit would otherwise leave it unmeasured for up to six hours (spec 075).
const (
	speedStartSpread = 5 * time.Minute
	// speedRetryFloor is the wait after the first failure of a speed check. A run moves hundreds of
	// megabytes and is itself heavy on a link that is struggling, so the 10 s a light check retries at
	// would be back-to-back tests; a few minutes still ends an incident that was only congestion. Each
	// further failure doubles the wait (5, 10, 20, 40 minutes...) up to the interval, so a server that
	// refuses the test is not asked 288 times a day; a pass starts over.
	speedRetryFloor = 5 * time.Minute
)

// speedRetryWait is the wait before the next run of a speed check that has failed fails times in a row.
func speedRetryWait(retry time.Duration, fails int, interval time.Duration) time.Duration {
	wait := speedRetryFloor << min(max(fails-1, 0), 16)
	return min(max(wait, retry), interval)
}

// startOffset is when a check first runs, after it starts.
func startOffset(c inventory.Check, interval time.Duration) time.Duration {
	if c.Type == inventory.TypeSpeed {
		return offset(c.ID, min(interval, speedStartSpread))
	}
	return offset(c.ID, interval)
}

type loop struct {
	c       inventory.Resolved
	key     string
	s       *Scheduler
	prober  probe.Prober
	trigger chan struct{}
	recheck chan chan Recheck // asks the loop to run once now and answer (Scheduler.Recheck)
	cancel  context.CancelFunc
	done    chan struct{}

	mu     sync.Mutex
	status Status
	land   landing // where the check's runs connect (landing.go)

	failingSince time.Time // first failure of the current failure, or zero
	speedFails   int       // speed checks: failed runs in a row
	written      bool      // whether series were written, so stopping ends them
	tlsExpiry    bool      // whether the certificate expiry series was written
	speedSeries  bool      // whether the download and upload series were written

	vantageSeries map[string]bool // the vantages whose series were written (spec 092)
}

func (l *loop) stop() {
	l.cancel()
	<-l.done
}

func (l *loop) run(ctx context.Context) {
	defer close(l.done)
	clk := l.s.clock
	interval := l.c.Interval()
	off := startOffset(l.c.Check, interval)
	if l.s.startAt != nil {
		off = l.s.startAt(l.c.Check, interval)
	}
	next := clk.Now().Add(off)
	var retryAt time.Time
	for {
		due := next
		if !retryAt.IsZero() && retryAt.Before(due) {
			due = retryAt
		}
		scheduled := false
		timer := clk.After(due.Sub(clk.Now()))
		if l.s.idle != nil {
			l.s.idle <- l.c.ID
		}
		var reply chan Recheck
		select {
		case <-ctx.Done():
			l.endSeries()
			return
		case reply = <-l.recheck:
		case <-timer:
			now := clk.Now()
			if !now.Before(next) {
				scheduled = true
				if l.s.lag != nil {
					l.s.lag(now.Sub(next))
				}
				for !next.After(now) {
					next = next.Add(interval)
				}
			}
		case <-l.trigger:
		}
		failing := l.runOnce(ctx, scheduled)
		if reply != nil {
			l.mu.Lock()
			st := l.status
			l.mu.Unlock()
			reply <- Recheck{Key: l.c.ReportKey(), Name: l.c.DisplayName(), Up: !failing, Reason: st.LastError}
		}
		retryAt = time.Time{}
		speed := l.c.Type == inventory.TypeSpeed
		if speed {
			if failing {
				l.speedFails++
			} else {
				l.speedFails = 0
			}
		}
		if failing && (speed || clk.Now().Sub(l.failingSince) < l.c.Confirm()) {
			// A failing speed check keeps testing, ever less often, until it passes: the next scheduled
			// run may be hours away, and a brief congestion must not stay an incident that long.
			wait := min(l.s.retry(ctx), interval)
			if speed {
				wait = speedRetryWait(wait, l.speedFails, interval)
			}
			retryAt = clk.Now().Add(wait)
		}
	}
}

// runOnce runs the check, reports the result, and on a scheduled run writes the series. It
// returns whether the check failed. A check that runs from agents runs a round (spec 092).
func (l *loop) runOnce(ctx context.Context, scheduled bool) bool {
	if !l.c.ServerOnly() {
		return l.runRound(ctx, scheduled)
	}
	if l.c.Type == inventory.TypeSpeed {
		select {
		case l.s.speedSlot <- struct{}{}:
			defer func() { <-l.s.speedSlot }()
		case <-ctx.Done():
			return false
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, l.c.Timeout())
	r := l.prober.Run(runCtx)
	cancel()
	if ctx.Err() != nil {
		return false
	}
	l.noteLanding(ctx, r.Remote)
	return l.apply(ctx, r, scheduled)
}

// apply reports one result, the run's or a round's, keeps it as the check's status, and on a
// scheduled run writes the series. It returns whether the check failed.
func (l *loop) apply(ctx context.Context, r probe.Result, scheduled bool) bool {
	clk := l.s.clock
	now := clk.Now()
	key := l.c.ReportKey()
	wasOK := l.failingSince.IsZero()
	switch {
	case !r.Up && wasOK:
		l.failingSince = now
		if !l.c.IsHostCheck && l.c.Host != "" {
			l.s.triggerHost(l.c.Host) // know the host's state before the service's (FR-012a)
		}
		if l.c.FromServer() {
			l.s.triggerVantage(l.c.Check) // and the network's, before an incident of its own (spec 019)
		}
	case r.Up:
		l.failingSince = time.Time{}
	}
	l.s.reporter.Report(key, !r.Up, r.Reason, now)
	if l.c.Type == inventory.TypeTLS {
		notice := ""
		if r.NoticeDue {
			notice = "@tls_notice|" + r.NotAfter.UTC().Format(time.DateOnly)
		}
		l.s.reporter.Report(inventory.NoticeKey(l.c.Key()), r.Up && r.NoticeDue, notice, now)
	}

	l.mu.Lock()
	at := now
	lat := float64(r.Latency.Microseconds()) / 1000
	l.status = Status{State: "up", LastResultAt: &at, LatencyMs: &lat, LastError: r.Reason, Vantages: l.status.Vantages}
	if !r.Up {
		l.status.State = "down"
	}
	if r.DownloadBps > 0 {
		down := r.DownloadBps / 1e6
		l.status.DownloadMbps = &down
	}
	if r.UploadBps > 0 {
		up := r.UploadBps / 1e6
		l.status.UploadMbps = &up
	}
	l.mu.Unlock()

	// A speed check writes every run: its retries are rare, and a passing one must replace on the
	// chart the figure that failed. Only a scheduled run says how long the state lasted.
	if scheduled || l.c.Type == inventory.TypeSpeed {
		l.write(ctx, r, now, l.s.reporter.Excused(key, now), scheduled)
	}
	return !r.Up
}

func (l *loop) labels(name string, extra ...string) []string {
	return labelsOf(l.c.Check, name, extra...)
}

func labelsOf(c inventory.Check, name string, extra ...string) []string {
	pairs := []string{"__name__", name, "check", c.Name, "type", c.Type}
	if c.Host != "" { // a standalone check has no host label; an empty label is no label
		pairs = append(pairs, "host", c.Host)
	}
	return append(pairs, extra...)
}

// write appends the samples of one scheduled run (research R5).
func (l *loop) write(ctx context.Context, r probe.Result, at time.Time, maintenance, scheduled bool) {
	ts := at.UnixMilli()
	up, state := 0.0, "down"
	if r.Up {
		up, state = 1, "up"
	}
	app := l.s.sink.Appender(ctx)
	_, _ = app.Append(0, store.Labels(l.labels(MetricUp)...), ts, up)
	_, _ = app.Append(0, store.Labels(l.labels(MetricLatency)...), ts, r.Latency.Seconds())
	if scheduled {
		_, _ = app.Append(0, store.Labels(l.labels(MetricSeconds, "maintenance", fmt.Sprint(maintenance), "state", state)...),
			ts, l.c.Interval().Seconds())
	}
	if !r.NotAfter.IsZero() {
		_, _ = app.Append(0, store.Labels(l.labels(MetricTLSExpiry)...), ts, float64(r.NotAfter.Unix()))
		l.tlsExpiry = true
	}
	if r.DownloadBps > 0 {
		_, _ = app.Append(0, store.Labels(l.labels(MetricDownload)...), ts, r.DownloadBps)
		l.speedSeries = true
	}
	if r.UploadBps > 0 {
		_, _ = app.Append(0, store.Labels(l.labels(MetricUpload)...), ts, r.UploadBps)
		l.speedSeries = true
	}
	if err := app.Commit(); err != nil {
		l.s.log.Warn("writing check results failed", "check", l.c.DisplayName(), "err", err)
		return
	}
	l.written = true
}

// endSeries marks the graph series of a stopped check stale, so they end now. The availability
// series need no marker: their samples are only ever summed.
func (l *loop) endSeries() {
	if !l.written {
		return
	}
	ts := l.s.clock.Now().UnixMilli()
	app := l.s.sink.Appender(context.Background())
	_, _ = app.Append(0, store.Labels(l.labels(MetricUp)...), ts, store.StaleNaN)
	_, _ = app.Append(0, store.Labels(l.labels(MetricLatency)...), ts, store.StaleNaN)
	if l.tlsExpiry {
		_, _ = app.Append(0, store.Labels(l.labels(MetricTLSExpiry)...), ts, store.StaleNaN)
	}
	if l.speedSeries {
		_, _ = app.Append(0, store.Labels(l.labels(MetricDownload)...), ts, store.StaleNaN)
		_, _ = app.Append(0, store.Labels(l.labels(MetricUpload)...), ts, store.StaleNaN)
	}
	l.endVantageSeries(app, ts)
	_ = app.Commit()
}
