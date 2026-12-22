// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/store"
)

// SlowEvery is how often the reader reads what a guest is configured with and its backups (R9).
const SlowEvery = 15 * time.Minute

// slowTimeout is the deadline of a slow read, apart from the fast read's: the many requests of a
// large cluster would use up the interval before the last guest and the backup listings.
const slowTimeout = 5 * time.Minute

// Key is the incident engine's object of a cluster's reader: down when its API does not answer.
func Key(cluster string) string { return "proxmox:" + cluster }

// Sink is where the reader writes: the raw storage.
type Sink interface {
	Appender(ctx context.Context) store.Appender
}

// Status is a reader's state, kept in memory and answered by the API.
type Status struct {
	Health         string     `json:"health"` // up, down or unknown
	LastReadAt     *time.Time `json:"last_read_at"`
	LastDurationMs int64      `json:"last_duration_ms"`
	LastError      string     `json:"last_error" i18n:"coded"`
	LastErrorCode  string     `json:"last_error_code,omitempty"` // the code of LastError, set by the API
	Version        string     `json:"version"`                   // Proxmox VE's
	Nodes          int        `json:"nodes"`
	Guests         int        `json:"guests"`
	Storages       int        `json:"storages"`
	Series         int        `json:"series"`
	SlowReadAt     *time.Time `json:"slow_read_at"`
	SlowErrors     []string   `json:"slow_errors" i18n:"external"` // requests of the last slow read that failed
}

// Hooks are what the reader asks of the rest of Epiak.
type Hooks struct {
	// HostOf names the Epiak host of a node or guest ("node/pve2", "qemu/104"), or "".
	HostOf func(cluster, id string) string
	// Sync brings the inventory in step with a read before its series are written (R10).
	Sync func(ctx context.Context, cluster string, s *Snapshot) error
	// Report tells the incident engine whether the cluster's API answers.
	Report func(key string, failing bool, reason string, at time.Time)
}

// reader reads one cluster until stopped.
type reader struct {
	name     string
	client   *Client
	interval time.Duration
	key      string // the stored cluster, to restart on a change
	m        *Manager
	cancel   context.CancelFunc
	done     chan struct{}

	mu     sync.Mutex
	status Status
	slow   *Slow
	prev   map[string][]string // the series of the last read, by key, for staleness
}

func (r *reader) stop() {
	r.cancel()
	<-r.done
}

func (r *reader) run(ctx context.Context) {
	defer close(r.done)
	t := r.m.clock.NewTicker(r.interval)
	defer t.Stop()
	for {
		r.read(ctx)
		select {
		case <-ctx.Done():
			r.markAllStale()
			return
		case <-t.C():
		}
	}
}

func (r *reader) read(ctx context.Context) {
	clk := r.m.clock
	start := clk.Now()
	rctx, cancel := context.WithTimeout(ctx, r.interval)
	defer cancel()
	snap, err := r.client.readFast(rctx, start)
	if ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	slow := r.slow
	r.mu.Unlock()
	if err == nil && (slow == nil || start.Sub(slow.At) >= SlowEvery) {
		sctx, scancel := context.WithTimeout(ctx, slowTimeout)
		slow = r.client.readSlow(sctx, snap, start, slow)
		scancel()
	}
	if err == nil {
		snap.Slow = slow
		if h := r.m.hooks.Sync; h != nil {
			if serr := h(ctx, r.name, snap); serr != nil {
				r.m.log.Error("proxmox: keeping the inventory in step failed", "cluster", r.name, "err", serr)
			}
		}
	}

	cur := map[string][]string{}
	app := r.m.sink.Appender(ctx)
	ts := start.UnixMilli()
	var series int
	if err == nil {
		hostOf := func(id string) string {
			if r.m.hooks.HostOf == nil {
				return ""
			}
			return r.m.hooks.HostOf(r.name, id)
		}
		for _, s := range snap.Series(r.name, hostOf) {
			if _, aerr := app.Append(0, store.Labels(s.Labels...), ts, s.Value); aerr != nil {
				r.m.log.Warn("proxmox: a series was refused", "cluster", r.name, "series", s.Key(), "err", aerr)
				continue
			}
			cur[s.Key()] = s.Labels
		}
		series = len(cur)
	}
	// While the API does not answer, the cluster's series end: "no data", not stale values (R10).
	r.mu.Lock()
	prev := r.prev
	r.mu.Unlock()
	for k, l := range prev {
		if _, ok := cur[k]; !ok {
			_, _ = app.Append(0, store.Labels(l...), ts, store.StaleNaN)
		}
	}
	if cerr := app.Commit(); cerr != nil && err == nil {
		r.m.log.Error("proxmox: storing the series failed", "cluster", r.name, "err", cerr)
	}

	dur := clk.Now().Sub(start)
	r.mu.Lock()
	r.prev = cur
	r.slow = slow
	at := start
	r.status = Status{Health: "up", LastReadAt: &at, LastDurationMs: dur.Milliseconds(), Series: series}
	if err != nil {
		r.status.Health, r.status.LastError = "down", failureReason(err)
	} else {
		r.status.Version = snap.Version.Version
		r.status.Nodes, r.status.Guests, r.status.Storages = len(snap.Nodes), len(snap.Guests), len(snap.Storages)
	}
	if slow != nil {
		sa := slow.At
		r.status.SlowReadAt = &sa
		r.status.SlowErrors = sortedKeys(slow.Errors)
	}
	r.mu.Unlock()

	if err != nil {
		r.m.log.Warn("proxmox: the cluster does not answer", "cluster", r.name, "err", err)
	}
	if rep := r.m.hooks.Report; rep != nil {
		reason := ""
		if err != nil {
			reason = failureReason(err)
		}
		rep(Key(r.name), err != nil, reason, start)
	}
}

// failureReason is the coded reason of a failed read ("@code|param|…", translated where it is
// read, see i18n.Coded): a known error has a message of its own, any other is the API's text as a
// parameter of "the Proxmox VE API does not answer".
func failureReason(err error) string {
	var tlsErr *TLSUnknownError
	var httpErr *HTTPError
	switch {
	case errors.As(err, &tlsErr):
		return i18n.Coded("proxmox_tls_unknown")
	case errors.Is(err, ErrTokenRefused):
		return i18n.Coded("proxmox_token_refused")
	case errors.Is(err, ErrNotReadOnly):
		return i18n.Coded("proxmox_token_not_read_only")
	case errors.Is(err, ErrUnreachable):
		return i18n.Coded("proxmox_unreachable") // the Go error chain, with the address in it, stays in the log
	case errors.As(err, &httpErr):
		return i18n.Coded("proxmox_http", strconv.Itoa(httpErr.Status))
	}
	return i18n.Coded("proxmox", err.Error())
}

func (r *reader) markAllStale() {
	r.mu.Lock()
	prev := r.prev
	r.prev = nil
	r.mu.Unlock()
	if len(prev) == 0 {
		return
	}
	app := r.m.sink.Appender(context.Background())
	ts := r.m.clock.Now().UnixMilli()
	for _, l := range prev {
		_, _ = app.Append(0, store.Labels(l...), ts, store.StaleNaN)
	}
	_ = app.Commit()
}

// Manager runs one reader per enabled cluster.
type Manager struct {
	clusters *Store
	sink     Sink
	clock    clock.Clock
	log      *slog.Logger
	hooks    Hooks

	mu      sync.Mutex
	base    context.Context
	readers map[string]*reader
}

// NewManager returns a Manager; Start begins reading.
func NewManager(clusters *Store, sink Sink, clk clock.Clock, log *slog.Logger, hooks Hooks) *Manager {
	return &Manager{clusters: clusters, sink: sink, clock: clk, log: log, hooks: hooks, readers: map[string]*reader{}}
}

// Start reads the enabled clusters until ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()
	return m.Reload(ctx)
}

// Reload starts, restarts or stops readers to match the stored clusters. Before Start it does
// nothing: readers live as long as the context given to Start.
func (m *Manager) Reload(ctx context.Context) error {
	m.mu.Lock()
	started := m.base != nil
	m.mu.Unlock()
	if !started {
		return nil
	}
	cs, err := m.clusters.Enabled(ctx)
	if err != nil {
		return err
	}
	want := map[string]Resolved{}
	for _, c := range cs {
		want[c.Name] = c
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, r := range m.readers {
		if c, ok := want[name]; !ok || resolvedKey(c) != r.key {
			r.stop()
			delete(m.readers, name)
		}
	}
	for name, c := range want {
		if _, running := m.readers[name]; running {
			continue
		}
		client, err := NewClient(c.Conn())
		if err != nil {
			m.log.Error("proxmox: cluster not read", "cluster", name, "err", err)
			continue
		}
		rctx, cancel := context.WithCancel(m.base)
		r := &reader{name: name, client: client, interval: time.Duration(c.IntervalS) * time.Second,
			key: resolvedKey(c), m: m, cancel: cancel, done: make(chan struct{})}
		r.status.Health = "unknown"
		m.readers[name] = r
		go r.run(rctx)
	}
	return nil
}

func resolvedKey(c Resolved) string {
	b, _ := json.Marshal(c) // the secret is not in the JSON; it is added so that a new token restarts the reader
	return string(b) + "\x00" + c.Secret
}

// Stop ends every reader, ending their series.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, r := range m.readers {
		r.stop()
		delete(m.readers, name)
	}
}

// Status returns a cluster's reader state.
func (m *Manager) Status(name string) Status {
	m.mu.Lock()
	r, ok := m.readers[name]
	m.mu.Unlock()
	if !ok {
		return Status{Health: "unknown"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}
