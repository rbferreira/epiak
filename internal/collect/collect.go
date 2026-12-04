// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package collect pulls metrics from Prometheus-format exporters into the raw storage, one loop
// per target (spec 001, Story 2; research R5). It may import only the exposition parser and the
// label types from the Prometheus library.
package collect

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/keep"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/version"
)

// maxBody bounds an exporter response, so a broken exporter cannot exhaust memory.
const maxBody = 64 << 20

// BuiltinName is the target that collects Epiak's own metrics (spec assumption).
const BuiltinName = "epiak"

// Sink is where samples go: the raw storage.
type Sink interface {
	Appender(ctx context.Context) store.Appender
}

// Source lists the enabled targets: the targets store.
type Source interface {
	Enabled(ctx context.Context) ([]targets.Resolved, error)
}

// Status is a target's collection state, kept in memory and served by the API.
type Status struct {
	Health         string     `json:"health"` // up, down or unknown
	LastScrapeAt   *time.Time `json:"last_scrape_at"`
	LastDurationMs int64      `json:"last_duration_ms"`
	SeriesOffered  int        `json:"series_offered"`
	SeriesKept     int        `json:"series_kept"`
	LastError      string     `json:"last_error" i18n:"coded"`
	LastErrorCode  string     `json:"last_error_code,omitempty"` // the code of LastError, set by the API
}

// failure is an error Epiak words itself: Error is the English text for logs; reason is what the
// status keeps, "@code|param|…", translated where it is read (i18n.Coded).
type failure struct {
	text   string
	reason string
}

func (f *failure) Error() string { return f.text }

func fail(text, code string, params ...string) error {
	return &failure{text: text, reason: i18n.Coded(code, params...)}
}

// reasonOf is what a status shows for err: the coded reason when Epiak worded it, else its text.
// The text of a failed request quotes the whole URL, query included, which may carry a token and
// is shown to viewers and sent in notifications; only the error under it is kept (spec 082, E5).
func reasonOf(err error) string {
	var f *failure
	if errors.As(err, &f) {
		return f.reason
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}

// fetcher returns one exposition body and its content type.
type fetcher func(ctx context.Context) ([]byte, string, error)

// config is everything a loop needs; a change restarts the loop.
type config struct {
	name     string
	interval time.Duration
	timeout  time.Duration
	labels   labels.Labels
	filter   *filter
	limit    int
	fetch    fetcher
	key      string // fingerprint of the stored target, to detect changes
}

// Manager runs one collection loop per target.
type Manager struct {
	sink         Sink
	source       Source
	clock        clock.Clock
	log          *slog.Logger
	defaultLimit func(context.Context) int

	// OnResult, when set, receives every collection result of the targets, not the built-in one
	// (spec 002, research R15).
	OnResult func(target string, ok bool, reason string, at time.Time)

	keepFor func(host string) (set *keep.Set, version string) // the host's package; see SetKeepFor

	// reloadMu is held for the whole of Reload and Stop, so they never interleave. mu guards the
	// fields below and is never held while waiting for a loop to stop.
	reloadMu sync.Mutex
	mu       sync.Mutex
	base     context.Context // lifetime of the loops, set by Start
	loops    map[string]*loop
	builtin  *config
	metadata map[string]map[string]Metadata // target → family → metadata
}

// New returns a Manager. defaultLimit gives the series limit for targets without their own.
func New(sink Sink, source Source, clk clock.Clock, log *slog.Logger, defaultLimit func(context.Context) int) *Manager {
	return &Manager{sink: sink, source: source, clock: clk, log: log, defaultLimit: defaultLimit,
		loops: map[string]*loop{}, metadata: map[string]map[string]Metadata{}}
}

// SetKeepFor gives the package rules of a host's targets (spec 005, research R5): set nil keeps
// every series, and version changes when the package does. The next Reload applies it.
func (m *Manager) SetKeepFor(fn func(host string) (set *keep.Set, version string)) {
	m.mu.Lock()
	m.keepFor = fn
	m.mu.Unlock()
}

// AddBuiltin collects Epiak's own registry as the target "epiak" every interval.
func (m *Manager) AddBuiltin(g prometheus.Gatherer, interval time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.builtin = &config{
		name: BuiltinName, interval: interval, timeout: interval,
		labels: labels.FromStrings("job", BuiltinName, "instance", "localhost"),
		fetch: func(context.Context) ([]byte, string, error) {
			families, err := g.Gather()
			if err != nil {
				return nil, "", err
			}
			var buf bytes.Buffer
			enc := expfmt.NewEncoder(&buf, expfmt.NewFormat(expfmt.TypeTextPlain))
			for _, f := range families {
				if err := enc.Encode(f); err != nil {
					return nil, "", err
				}
			}
			return buf.Bytes(), "text/plain", nil
		},
		key: "builtin",
	}
}

// Start runs the loops until ctx ends, starting with the current targets.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()
	return m.Reload(ctx)
}

// Reload reads the enabled targets and starts, restarts or stops loops to match. ctx is used for
// reading the targets only; loops live until the context given to Start ends (or ctx, without
// Start).
func (m *Manager) Reload(ctx context.Context) error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	ts, err := m.source.Enabled(ctx)
	if err != nil {
		return fmt.Errorf("collect: %w", err)
	}
	limit := m.defaultLimit(ctx)
	m.mu.Lock()
	keepFor := m.keepFor
	m.mu.Unlock()
	want := map[string]config{}
	for _, t := range ts {
		c, err := targetConfig(t, limit)
		if err != nil {
			// One target that cannot start (a stored address or CA that no longer parses, after an
			// import or a restore) does not hold back the others, as with checks; one already
			// running keeps the configuration it had (#386).
			m.log.Error("collect: a target cannot start", "target", t.Name, "err", err)
			m.mu.Lock()
			if l := m.loops[t.Name]; l != nil {
				want[t.Name] = l.cfg
			}
			m.mu.Unlock()
			continue
		}
		// The host's package filters node_exporter's series; a change of package restarts the loop.
		if keepFor != nil && t.Host != "" {
			if set, version := keepFor(t.Host); set != nil {
				c.filter = newFilter(t.Filter.Mode, t.Filter.Patterns, set)
				c.key += "|package=" + version
			}
		}
		want[c.name] = c
	}
	m.mu.Lock()
	if m.builtin != nil {
		want[BuiltinName] = *m.builtin
	}
	stopping := map[string]*loop{}
	for name, l := range m.loops {
		if c, ok := want[name]; !ok || c.key != l.cfg.key {
			stopping[name] = l
			delete(m.loops, name)
		}
	}
	m.mu.Unlock()
	// A loop that is writing its results takes mu, so the loops stop without it held.
	for _, l := range stopping {
		l.stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name := range stopping {
		delete(m.metadata, name) // after the stop: the loop's last collection may still write it
	}
	for name, c := range want {
		if _, running := m.loops[name]; running {
			continue
		}
		l := &loop{cfg: c, m: m, done: make(chan struct{})}
		l.status.Health = "unknown"
		parent := m.base
		if parent == nil {
			parent = ctx
		}
		loopCtx, cancel := context.WithCancel(parent)
		l.cancel = cancel
		m.loops[name] = l
		go l.run(loopCtx)
	}
	return nil
}

// Stop ends every loop, marking their series stale.
func (m *Manager) Stop() {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	m.mu.Lock()
	loops := m.loops
	m.loops = map[string]*loop{}
	m.mu.Unlock()
	for _, l := range loops {
		l.stop()
	}
}

// Status returns a target's collection state.
func (m *Manager) Status(name string) (Status, bool) {
	m.mu.Lock()
	l, ok := m.loops[name]
	m.mu.Unlock()
	if !ok {
		return Status{Health: "unknown"}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.status, true
}

// Metadata returns the metadata of every metric family seen, by family name.
func (m *Manager) Metadata() map[string][]Metadata {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]Metadata{}
	for _, fams := range m.metadata {
		for name, md := range fams {
			if !containsMeta(out[name], md) {
				out[name] = append(out[name], md)
			}
		}
	}
	return out
}

// Type is the type an exporter declared for a metric family ("counter", "gauge", …), "" when no
// target declared it (#386: the rollups tell a counter from a gauge by it before guessing from the name).
func (m *Manager) Type(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Targets in a fixed order, so two that disagree give the same answer at every run.
	targets := make([]string, 0, len(m.metadata))
	for t := range m.metadata {
		targets = append(targets, t)
	}
	slices.Sort(targets)
	for _, t := range targets {
		if md, ok := m.metadata[t][name]; ok && md.Type != "" {
			return md.Type
		}
	}
	return ""
}

func containsMeta(list []Metadata, md Metadata) bool {
	for _, x := range list {
		if x == md {
			return true
		}
	}
	return false
}

func targetConfig(t targets.Resolved, defaultLimit int) (config, error) {
	key, _ := json.Marshal(t) // includes the secret, so a new password restarts the loop
	u, err := url.Parse(t.URL)
	if err != nil {
		return config{}, fmt.Errorf("collect: target %s: %w", t.Name, err)
	}
	b := labels.NewScratchBuilder(len(t.Labels) + 3)
	b.Add("job", t.Name)
	b.Add("instance", u.Host)
	// A host's series carry its name, as an agent's do, so one selector finds them however they
	// were collected (spec 004, research R6).
	if t.Host != "" {
		b.Add("host", t.Host)
	}
	for k, v := range t.Labels {
		b.Add(k, v)
	}
	b.Sort()
	limit := defaultLimit
	if t.SeriesLimit != nil {
		limit = int(*t.SeriesLimit)
	}
	client, err := httpClient(t)
	if err != nil {
		return config{}, fmt.Errorf("collect: target %s: %w", t.Name, err)
	}
	return config{
		name: t.Name, interval: t.Interval(), timeout: t.Timeout(), labels: b.Labels(),
		filter: newFilter(t.Filter.Mode, t.Filter.Patterns, nil), limit: limit,
		fetch: httpFetcher(client, t), key: string(key),
	}, nil
}

func httpClient(t targets.Resolved) (*http.Client, error) {
	// Skipping verification is an explicit, per-target choice of the administrator.
	tc := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: t.TLS.SkipVerify}
	if t.TLS.CAPEM != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(t.TLS.CAPEM)) {
			return nil, fmt.Errorf("invalid CA")
		}
		tc.RootCAs = pool
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	return &http.Client{Transport: tr}, nil
}

func httpFetcher(client *http.Client, t targets.Resolved) fetcher {
	return func(ctx context.Context) ([]byte, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("Accept", acceptHeader)
		req.Header.Set("User-Agent", "Epiak/"+version.Version)
		switch t.Auth.Kind {
		case "basic":
			req.SetBasicAuth(t.Auth.Username, t.Secret)
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+t.Secret)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fail("HTTP status "+resp.Status, "target_http_status", resp.Status)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			return nil, "", err
		}
		if len(body) > maxBody {
			return nil, "", fail(fmt.Sprintf("response larger than %d MiB", maxBody>>20), "target_too_large", strconv.Itoa(maxBody>>20))
		}
		return body, trimContentType(resp.Header.Get("Content-Type")), nil
	}
}

// loop collects one target until stopped.
type loop struct {
	cfg    config
	m      *Manager
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	status Status
	prev   map[string]labels.Labels // series written by the last collection, for staleness
}

func (l *loop) stop() {
	l.cancel()
	<-l.done
}

// offset spreads targets over the interval so they are not all collected at the same instant.
func offset(name string, interval time.Duration) time.Duration {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return time.Duration(h.Sum64() % uint64(interval))
}

func (l *loop) run(ctx context.Context) {
	defer close(l.done)
	clk := l.m.clock
	select {
	case <-ctx.Done():
		return
	case <-clk.After(offset(l.cfg.name, l.cfg.interval)):
	}
	t := clk.NewTicker(l.cfg.interval)
	defer t.Stop()
	for {
		l.collect(ctx)
		select {
		case <-ctx.Done():
			l.markAllStale()
			return
		case <-t.C():
		}
	}
}

func (l *loop) collect(ctx context.Context) {
	clk := l.m.clock
	start := clk.Now()
	ts := start.UnixMilli()
	fetchCtx, cancel := context.WithTimeout(ctx, l.cfg.timeout)
	body, contentType, err := l.cfg.fetch(fetchCtx)
	cancel()
	if ctx.Err() != nil {
		return // stopping; markAllStale handles the series
	}

	app := l.m.sink.Appender(ctx)
	cur := map[string]labels.Labels{}
	var res scrapeResult
	if err == nil {
		res, err = ingest(app, body, contentType, ts, l.cfg.labels, l.cfg.filter, l.cfg.limit, cur)
		if err != nil {
			// A body that stopped parsing half-way is a failed scrape: none of it is stored.
			_ = app.Rollback()
			app = l.m.sink.Appender(ctx)
			res = scrapeResult{}
		}
	}
	dur := clk.Now().Sub(start)
	if err != nil {
		cur = map[string]labels.Labels{} // a failed collection makes every series stale
	}
	markStale(app, l.prev, cur, ts)
	appendSynthetic(app, l.cfg.labels, ts, err == nil, dur, res)
	if cerr := app.Commit(); cerr != nil && err == nil {
		err = fmt.Errorf("store: %w", cerr)
	}
	if err == nil && res.limitHit {
		err = fail(fmt.Sprintf("series limit reached: %d offered, %d kept (limit %d)", res.offered, res.kept, l.cfg.limit),
			"target_series_limit", strconv.Itoa(res.offered), strconv.Itoa(res.kept), strconv.Itoa(l.cfg.limit))
	}

	l.mu.Lock()
	l.prev = cur
	at := start
	l.status = Status{Health: "up", LastScrapeAt: &at, LastDurationMs: dur.Milliseconds(),
		SeriesOffered: res.offered, SeriesKept: res.kept}
	if err != nil {
		l.status.LastError = reasonOf(err)
		if res.offered == 0 {
			l.status.Health = "down"
		}
	}
	l.mu.Unlock()

	if len(res.metadata) > 0 {
		l.m.mu.Lock()
		l.m.metadata[l.cfg.name] = maps.Clone(res.metadata)
		l.m.mu.Unlock()
	}
	if err != nil {
		l.m.log.Warn("collection problem", "target", l.cfg.name, "err", err)
	}
	if l.m.OnResult != nil && l.cfg.name != BuiltinName {
		reason := ""
		failed := err != nil && res.offered == 0 // a series limit hit still collects
		if failed {
			reason = reasonOf(err)
			if !strings.HasPrefix(reason, "@") { // not worded by Epiak: its text, inside a sentence of ours
				reason = i18n.Coded("error", reason)
			}
		}
		l.m.OnResult(l.cfg.name, !failed, reason, start)
	}
}

// markAllStale ends every series of a stopped target, so queries do not show it for five more
// minutes.
func (l *loop) markAllStale() {
	l.mu.Lock()
	prev := l.prev
	l.prev = nil
	l.mu.Unlock()
	if len(prev) == 0 {
		return
	}
	app := l.m.sink.Appender(context.Background())
	markStale(app, prev, nil, l.m.clock.Now().UnixMilli())
	_ = app.Commit()
}
