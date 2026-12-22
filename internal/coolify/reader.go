// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package coolify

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

// Key is the incident engine's object of an instance's reader: down when its API does not answer.
func Key(instance string) string { return "coolify:" + instance }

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
	Version        string     `json:"version"`                   // Coolify's
	Servers        int        `json:"servers"`
	Resources      int        `json:"resources"`
	Skipped        int        `json:"skipped"` // entries of a type the reader does not know
	Series         int        `json:"series"`
}

// Hooks are what the reader asks of the rest of Epiak.
type Hooks struct {
	// HostOf names the Epiak host of a server or resource ("server/<uuid>", "application/<uuid>"), or "".
	HostOf func(instance, id string) string
	// Sync brings the inventory in step with a read before its series are written.
	Sync func(ctx context.Context, instance string, s *Snapshot) error
	// Report tells the incident engine whether the instance's API answers.
	Report func(key string, failing bool, reason string, at time.Time)
}

// reader reads one instance until stopped.
type reader struct {
	name     string
	client   *Client
	interval time.Duration
	key      string // the stored instance, to restart on a change
	m        *Manager
	cancel   context.CancelFunc
	done     chan struct{}

	mu     sync.Mutex
	status Status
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
	snap, err := r.client.Read(rctx, start)
	if ctx.Err() != nil {
		return
	}
	if err == nil {
		if h := r.m.hooks.Sync; h != nil {
			if serr := h(ctx, r.name, snap); serr != nil {
				r.m.log.Error("coolify: keeping the inventory in step failed", "instance", r.name, "err", serr)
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
				r.m.log.Warn("coolify: a series was refused", "instance", r.name, "series", s.Key(), "err", aerr)
				continue
			}
			cur[s.Key()] = s.Labels
		}
		series = len(cur)
	}
	// While the API does not answer, the instance's series end: "no data", not stale values.
	r.mu.Lock()
	prev := r.prev
	r.mu.Unlock()
	for k, l := range prev {
		if _, ok := cur[k]; !ok {
			_, _ = app.Append(0, store.Labels(l...), ts, store.StaleNaN)
		}
	}
	if cerr := app.Commit(); cerr != nil && err == nil {
		r.m.log.Error("coolify: storing the series failed", "instance", r.name, "err", cerr)
	}

	dur := clk.Now().Sub(start)
	r.mu.Lock()
	r.prev = cur
	at := start
	r.status = Status{Health: "up", LastReadAt: &at, LastDurationMs: dur.Milliseconds(), Series: series}
	if err != nil {
		r.status.Health, r.status.LastError = "down", failureReason(err)
	} else {
		r.status.Version = snap.Version
		r.status.Servers, r.status.Resources, r.status.Skipped = len(snap.Servers), len(snap.Resources), snap.Skipped
	}
	r.mu.Unlock()

	if err != nil {
		r.m.log.Warn("coolify: the instance does not answer", "instance", r.name, "err", err)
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
// parameter of "the Coolify API does not answer".
func failureReason(err error) string {
	var tlsErr *TLSUnknownError
	var httpErr *HTTPError
	switch {
	case errors.As(err, &tlsErr):
		return i18n.Coded("coolify_tls_unknown")
	case errors.Is(err, ErrTokenRefused):
		return i18n.Coded("coolify_token_refused")
	case errors.Is(err, ErrUnreachable):
		return i18n.Coded("coolify_unreachable") // the Go error chain, with the address in it, stays in the log
	case errors.As(err, &httpErr):
		return i18n.Coded("coolify_http", strconv.Itoa(httpErr.Status))
	}
	return i18n.Coded("coolify", err.Error())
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

// Manager runs one reader per enabled instance.
type Manager struct {
	instances *Store
	sink      Sink
	clock     clock.Clock
	log       *slog.Logger
	hooks     Hooks

	mu      sync.Mutex
	base    context.Context
	readers map[string]*reader
}

// NewManager returns a Manager; Start begins reading.
func NewManager(instances *Store, sink Sink, clk clock.Clock, log *slog.Logger, hooks Hooks) *Manager {
	return &Manager{instances: instances, sink: sink, clock: clk, log: log, hooks: hooks, readers: map[string]*reader{}}
}

// Start reads the enabled instances until ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()
	return m.Reload(ctx)
}

// Reload starts, restarts or stops readers to match the stored instances. Before Start it does
// nothing: readers live as long as the context given to Start.
func (m *Manager) Reload(ctx context.Context) error {
	m.mu.Lock()
	started := m.base != nil
	m.mu.Unlock()
	if !started {
		return nil
	}
	cs, err := m.instances.Enabled(ctx)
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
			m.log.Error("coolify: instance not read", "instance", name, "err", err)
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
	b, _ := json.Marshal(c) // the token is not in the JSON; it is added so that a new token restarts the reader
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

// Status returns an instance's reader state.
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
