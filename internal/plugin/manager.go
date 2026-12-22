// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/store"
)

// Key is the incident engine's object of a plugin: down when its discovery fails or is too slow,
// as an unreachable Proxmox VE cluster is (spec 005, spec 012).
func Key(name string) string { return "plugin:" + name }

// Snapshot is one successful discovery of a plugin.
type Snapshot struct {
	At      time.Time
	Objects []Object
}

// Status is a plugin's reader state, kept in memory and answered by the API.
type Status struct {
	Health         string     `json:"health"` // up, down or unknown
	LastReadAt     *time.Time `json:"last_read_at"`
	LastDurationMs int64      `json:"last_duration_ms"`
	LastError      string     `json:"last_error" i18n:"coded"`
	LastErrorCode  string     `json:"last_error_code,omitempty"` // the code of LastError, set by the API
	Objects        int        `json:"objects"`
	Series         int        `json:"series"`         // series its last read wrote (spec 074)
	SeriesDropped  int        `json:"series_dropped"` // samples it left out: over the cap, another prefix, no host
}

// Hooks are what the manager asks of the rest of Epiak: the same two seams the Proxmox VE and
// Coolify readers use.
type Hooks struct {
	// Sync brings the inventory in step with a discovery and returns each object's host, by id.
	Sync func(ctx context.Context, name string, s *Snapshot) (map[string]string, error)
	// Report tells the incident engine whether the plugin works.
	Report func(key string, failing bool, reason string, at time.Time)
	// Sink stores the objects' metrics as series (spec 074); nil stores none.
	Sink Sink
}

// reader runs one active plugin until stopped.
type reader struct {
	cfg      Resolved
	interval time.Duration
	key      string
	m        *Manager
	cancel   context.CancelFunc
	done     chan struct{}
	module   *Module

	modMu   sync.Mutex // guards module and stopped: a discovery and a turn may ask for it at once
	stopped bool       // the reader ended: its module is closed and is not loaded again

	mu     sync.Mutex
	status Status
	prev   map[string][]string // the series the last read wrote, by key
}

// ended reports whether the reader's run is over.
func (r *reader) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *reader) stop() {
	r.cancel()
	<-r.done
	r.writeSeries(context.Background(), r.m.clock.Now(), nil) // a stopped plugin's series end
}

// writeSeries appends samples at the read's time and ends, with a stale marker, every series of
// the previous read that is not among them: an object that left, or all of them when the read
// failed, so that the screens show "no data", not old values.
func (r *reader) writeSeries(ctx context.Context, at time.Time, samples []Sample) {
	sink := r.m.hooks.Sink
	r.mu.Lock()
	prev := r.prev
	r.mu.Unlock()
	if sink == nil || (len(samples) == 0 && len(prev) == 0) {
		return
	}
	app := sink.Appender(ctx)
	ts := at.UnixMilli()
	cur := make(map[string][]string, len(samples))
	for _, s := range samples {
		if _, err := app.Append(0, store.Labels(s.Labels...), ts, s.Value); err != nil {
			r.m.log.Warn("plugin: a series was refused", "plugin", r.cfg.Name, "series", s.Key(), "err", err)
			continue
		}
		cur[s.Key()] = s.Labels
	}
	for k, l := range prev {
		if _, ok := cur[k]; !ok {
			_, _ = app.Append(0, store.Labels(l...), ts, store.StaleNaN)
		}
	}
	if err := app.Commit(); err != nil {
		r.m.log.Error("plugin: storing the series failed", "plugin", r.cfg.Name, "err", err)
	}
	r.mu.Lock()
	r.prev = cur
	r.mu.Unlock()
}

func (r *reader) run(ctx context.Context) {
	defer close(r.done)
	defer func() {
		r.modMu.Lock()
		mod := r.module
		r.module, r.stopped = nil, true
		r.modMu.Unlock()
		if mod != nil {
			mod.Close()
		}
	}()
	t := r.m.clock.NewTicker(r.interval)
	defer t.Stop()
	for {
		r.read(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

func (r *reader) discover(ctx context.Context) ([]Object, error) {
	mod, err := r.loadModule(ctx)
	if err != nil {
		return nil, err
	}
	return mod.Discover(ctx, r.cfg.AllSettings(), r.cfg.Env())
}

// loadModule returns the reader's module, compiling it once. A discovery and an agent turn may ask
// for it at the same time.
func (r *reader) loadModule(ctx context.Context) (*Module, error) {
	r.modMu.Lock()
	defer r.modMu.Unlock()
	if r.stopped {
		// A handle kept from before the plugin was turned off: nothing is compiled for it again.
		return nil, ErrStopped
	}
	if r.module == nil {
		mod, err := Load(ctx, r.cfg.Name, r.cfg.Module, r.cfg.Limits, r.m.log)
		if err != nil {
			return nil, err
		}
		r.module = mod
	}
	return r.module, nil
}

func (r *reader) read(ctx context.Context) {
	clk := r.m.clock
	start := clk.Now()
	objs, err := r.discover(ctx)
	if ctx.Err() != nil {
		return
	}
	var series SeriesResult
	syncFailed := false
	if err == nil {
		var hosts map[string]string
		if h := r.m.hooks.Sync; h != nil {
			var serr error
			if hosts, serr = h(ctx, r.cfg.Name, &Snapshot{At: start, Objects: objs}); serr != nil {
				if ctx.Err() != nil {
					return // a stop cancelled it: not a failure to report
				}
				r.m.log.Error("plugin: keeping the inventory in step failed", "plugin", r.cfg.Name, "err", serr)
				syncFailed = true
			}
		}
		series = SeriesOf(r.cfg.Name, objs, hosts, MaxSeries)
	}
	r.writeSeries(ctx, start, series.Samples)
	dur := clk.Now().Sub(start)
	r.mu.Lock()
	at := start
	r.status = Status{Health: "up", LastReadAt: &at, LastDurationMs: dur.Milliseconds(), Objects: len(objs),
		Series: len(series.Samples), SeriesDropped: series.Dropped}
	if err != nil {
		r.status.Health, r.status.LastError, r.status.Objects = "down", FailureReason(err), 0
	} else if syncFailed {
		// Its series go without their hosts: working is not what the screens may say.
		r.status.Health, r.status.LastError = "down", i18n.Coded("plugin_sync_failed")
	}
	r.mu.Unlock()
	if err != nil {
		r.m.log.Warn("plugin: discovery failed", "plugin", r.cfg.Name, "err", err)
	}
	if rep := r.m.hooks.Report; rep != nil {
		reason := ""
		if err != nil {
			reason = FailureReason(err)
		} else if syncFailed {
			reason = i18n.Coded("plugin_sync_failed")
		}
		rep(Key(r.cfg.Name), err != nil || syncFailed, reason, start)
	}
}

// FailureReason is the coded reason of a failed discovery ("@code|param|…", translated where it
// is read, see i18n.Coded): a known failure has a message of its own; any other is the plugin's
// own text as a parameter of "the plugin reports a problem".
func FailureReason(err error) string {
	code, detail := FailureCode(err)
	switch code {
	case FailTimeout, FailMemory, FailTooLarge:
		return i18n.Coded(code)
	case HTTPRefusedHost:
		return i18n.Coded("plugin_host_not_approved", detail)
	}
	if detail == "" {
		detail = err.Error()
	}
	return i18n.Coded("plugin", code+": "+detail)
}

// Manager runs one reader per active plugin.
type Manager struct {
	store *Store
	clock clock.Clock
	log   *slog.Logger
	hooks Hooks

	// life lets one Reload or Stop run at a time: a reader one of them took out is stopped before
	// the other looks, so Stop never returns while a reader still runs, and a new reader never
	// overlaps the one it replaces.
	life sync.Mutex

	mu      sync.Mutex
	base    context.Context
	readers map[string]*reader
}

// NewManager returns a Manager; Start begins reading.
func NewManager(store *Store, clk clock.Clock, log *slog.Logger, hooks Hooks) *Manager {
	return &Manager{store: store, clock: clk, log: log, hooks: hooks, readers: map[string]*reader{}}
}

// Start runs the active plugins until ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()
	return m.Reload(ctx)
}

// Reload starts, restarts or stops readers to match the stored plugins. Before Start it does
// nothing.
func (m *Manager) Reload(ctx context.Context) error {
	m.life.Lock()
	defer m.life.Unlock()
	m.mu.Lock()
	started := m.base != nil
	m.mu.Unlock()
	if !started {
		return nil
	}
	cs, err := m.store.Active(ctx)
	if err != nil {
		return err
	}
	want := map[string]Resolved{}
	for _, c := range cs {
		if c.Unrunnable != nil {
			// Active in the database but not runnable (its file was replaced, or is gone): the source
			// must not just fall silent. The Plugins screen's scan deactivates it with its notice.
			if rep := m.hooks.Report; rep != nil {
				rep(Key(c.Name), true, i18n.Coded("plugin_module_changed"), m.clock.Now())
			}
			continue
		}
		want[c.Name] = c
	}
	// Readers that no longer match, or whose run ended, are taken out under the lock and stopped
	// outside it, so that Status is not held up by a read that is ending.
	m.mu.Lock()
	var stale []*reader
	for name, r := range m.readers {
		if c, ok := want[name]; !ok || resolvedKey(c) != r.key || r.ended() {
			stale = append(stale, r)
			delete(m.readers, name)
		}
	}
	m.mu.Unlock()
	for _, r := range stale {
		r.stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.base == nil || m.base.Err() != nil {
		return nil // stopped meanwhile, or the context the readers run under has ended
	}
	for name, c := range want {
		if _, running := m.readers[name]; running {
			continue
		}
		rctx, cancel := context.WithCancel(m.base)
		r := &reader{cfg: c, interval: time.Duration(c.Limits.IntervalS) * time.Second, key: resolvedKey(c),
			m: m, cancel: cancel, done: make(chan struct{})}
		r.status.Health = "unknown"
		m.readers[name] = r
		go r.run(rctx)
	}
	return nil
}

// resolvedKey changes whenever something the reader was started with changes, secrets and module
// included, so that it restarts.
func resolvedKey(c Resolved) string {
	b, _ := json.Marshal(struct {
		Config
		Describe Describe
		Settings map[string]any
		Secrets  map[string]string
	}{c.Config, c.Describe, c.Settings, c.Secrets})
	return string(b)
}

// Stop ends every reader.
func (m *Manager) Stop() {
	m.life.Lock()
	defer m.life.Unlock()
	m.mu.Lock()
	m.base = nil // sticky: a Reload after Stop starts nothing, as before Start
	stale := make([]*reader, 0, len(m.readers))
	for name, r := range m.readers {
		stale = append(stale, r)
		delete(m.readers, name)
	}
	m.mu.Unlock()
	for _, r := range stale {
		r.stop()
	}
}

// Status returns a plugin's reader state.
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

// Agent returns the active plugin that provides an agent, if any (spec 109). At most one is
// active: activating a second is refused where activation is written (store.go).
func (m *Manager) Agent(ctx context.Context) (*Agent, bool) {
	m.mu.Lock()
	var found *reader
	for _, r := range m.readers {
		// At most one is on; were there ever two, the same one answers every time.
		if r.cfg.Describe.Provides == ProvidesAgent && r.cfg.Describe.Agent != nil && (found == nil || r.cfg.Name < found.cfg.Name) {
			found = r
		}
	}
	m.mu.Unlock()
	if found == nil {
		return nil, false
	}
	return &Agent{r: found}, true
}

// TestOnce runs the plugin's test once on a runtime of its own, with its stored settings and
// approved hosts, whether or not it is active. Nothing is changed.
func (s *Store) TestOnce(ctx context.Context, name string, log *slog.Logger) (Resolved, TestResult, error) {
	r, err := s.Resolve(ctx, name)
	if err != nil {
		return r, TestResult{}, err
	}
	mod, err := Load(ctx, name, r.Module, r.Limits, log)
	if err != nil {
		return r, TestResult{}, err
	}
	defer mod.Close()
	return r, mod.Test(ctx, r.AllSettings(), r.Env()), nil
}
