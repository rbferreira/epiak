// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package store is Epiak's time-series storage (ADR-0004): one Prometheus TSDB instance for raw
// samples and an archive of rollup blocks for the ladder of ADR-0003. It is one of the packages
// allowed to import the Prometheus library; everything else goes through the types here.
package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"

	"github.com/rbferreira/epiak/internal/clock"
)

// Raw TSDB settings (research R6).
const (
	minBlock = 2 * time.Hour
	maxBlock = 24 * time.Hour
	// Spec 003, research R10: an agent replays up to two hours of buffered data while other hosts
	// keep the head moving; ten minutes more for the time the replay itself takes.
	outOfOrderWindow = 2*time.Hour + 10*time.Minute
)

// Retention is the two numbers a user configures (ADR-0003).
type Retention struct {
	RawDays   int
	TotalDays int
}

// Config opens a Store. Zero values get defaults.
type Config struct {
	RawDir     string
	ArchiveDir string
	Log        *slog.Logger
	Registerer prometheus.Registerer
	Clock      clock.Clock
	// Retention returns the current settings; it is read at every rollup run.
	Retention func(context.Context) (Retention, error)
	// Kind tells a counter from a gauge by metric name; KindFromName when nil.
	Kind func(name string) Kind
	// MaxLoaded is the most samples one read of rolled-up data may hold in memory: the query
	// limit of the settings (#377). Nil or 0: no limit.
	MaxLoaded func() int
}

// Store owns the raw TSDB and the rollup archive.
type Store struct {
	raw   *tsdb.DB
	arch  *Archive
	log   *slog.Logger
	clock clock.Clock
	kind  func(string) Kind
	// maxLoaded is Config.MaxLoaded.
	maxLoaded func() int

	retention func(context.Context) (Retention, error)
	current   atomic.Pointer[Retention] // last retention read, used by the raw deletion hook

	mu     sync.Mutex
	status RollupStatus
	failed map[windowKey]*FailingWindow // windows whose last build failed (spec 091)

	failBuild func(k int, ws time.Time) error // tests: makes a window's build fail
}

// RollupStatus is shown by the status endpoint (FR-019).
type RollupStatus struct {
	LastRun     *time.Time `json:"last_run"`
	LastSuccess *time.Time `json:"last_success"`
	LastError   string     `json:"last_error,omitempty" i18n:"external"`
	Backlog     int        `json:"backlog"` // windows old enough to roll up but not built yet
	// Failing lists the windows whose last build failed, oldest first. The others go on without
	// them; a coarser window over one of them waits (spec 091).
	Failing []FailingWindow `json:"failing,omitempty"`
}

// FailingWindow is one rollup window that could not be built.
type FailingWindow struct {
	Level       int       `json:"level"`
	Resolution  string    `json:"resolution"` // of the level: "1m", "5m", … "1d"
	WindowStart time.Time `json:"window_start"`
	Error       string    `json:"error" i18n:"external"`
	Attempts    int       `json:"attempts"`
	Since       time.Time `json:"since"`    // first failure
	NextTry     time.Time `json:"next_try"` // not built again before this
}

// Retrying a failed window: an hour after the first failure, then twice as long each time, up to a
// day. A transient failure (a full disk) heals within the hour; a failure that repeats costs one
// read of its window a day, not one every run. A restart tries again at once.
const (
	retryFirst = time.Hour
	retryMax   = day
)

func retryAfter(attempts int) time.Duration {
	d := retryFirst
	for i := 1; i < attempts && d < retryMax; i++ {
		d *= 2
	}
	return min(d, retryMax)
}

// Open opens or creates the storage.
func Open(cfg Config) (*Store, error) {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.Real()
	}
	if cfg.Kind == nil {
		cfg.Kind = KindFromName
	}
	if cfg.Retention == nil {
		cfg.Retention = func(context.Context) (Retention, error) { return Retention{RawDays: 15, TotalDays: 1825}, nil }
	}
	s := &Store{log: cfg.Log, clock: cfg.Clock, kind: cfg.Kind, retention: cfg.Retention, maxLoaded: cfg.MaxLoaded, failed: map[windowKey]*FailingWindow{}}
	ret, err := cfg.Retention(context.Background())
	if err != nil {
		return nil, fmt.Errorf("store: retention: %w", err)
	}
	s.current.Store(&ret)

	if s.arch, err = OpenArchive(cfg.ArchiveDir, cfg.Log.With("component", "rollups")); err != nil {
		return nil, err
	}
	opts := tsdb.DefaultOptions()
	opts.MinBlockDuration = minBlock.Milliseconds()
	opts.MaxBlockDuration = maxBlock.Milliseconds()
	opts.OutOfOrderTimeWindow = outOfOrderWindow.Milliseconds()
	// Epiak decides what to delete (ADR-0004), never the library's own retention.
	opts.RetentionDuration = 0
	opts.BlocksToDelete = s.rawBlocksToDelete
	if s.raw, err = tsdb.Open(cfg.RawDir, cfg.Log.With("component", "tsdb"), cfg.Registerer, opts, nil); err != nil {
		_ = s.arch.Close()
		return nil, fmt.Errorf("store: open %s: %w", cfg.RawDir, err)
	}
	// The library refuses any sample older than its newest one minus the out-of-order window: after
	// the clock stepped back that far, nothing new is stored until the clock catches up (#682).
	if ahead := s.ClockBehind(); ahead > 0 {
		cfg.Log.Error("the newest stored sample is ahead of this machine's clock: new samples are refused until the clock reaches it",
			"ahead", ahead.Round(time.Second))
	}
	if cfg.Registerer != nil {
		// Epiak's own view of its rollups (spec 091), next to the library's metrics.
		cfg.Registerer.MustRegister(
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Name: "epiak_rollup_backlog_windows",
				Help: "Rollup windows old enough to build and not built yet.",
			}, func() float64 { return float64(s.Status().Backlog) }),
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Name: "epiak_rollup_failing_windows",
				Help: "Rollup windows whose last build failed.",
			}, func() float64 { return float64(len(s.Status().Failing)) }),
		)
	}
	return s, nil
}

// Close flushes and closes the storage.
func (s *Store) Close() error {
	return errors.Join(s.raw.Close(), s.arch.Close())
}

// Appender adds samples in one transaction. It hides the library's types from callers outside
// the allowed packages.
type Appender interface {
	// Append adds a sample. ref is a hint from a previous Append for the same series, or 0.
	Append(ref uint64, l labels.Labels, t int64, v float64) (uint64, error)
	Commit() error
	Rollback() error
}

type appender struct{ a storage.Appender }

func (a appender) Append(ref uint64, l labels.Labels, t int64, v float64) (uint64, error) {
	r, err := a.a.Append(storage.SeriesRef(ref), l, t, v)
	return uint64(r), err
}

func (a appender) Commit() error   { return a.a.Commit() }
func (a appender) Rollback() error { return a.a.Rollback() }

// Appender starts a write transaction on the raw TSDB.
func (s *Store) Appender(ctx context.Context) Appender { return appender{s.raw.Appender(ctx)} }

// Labels builds a label set from name and value pairs, for writers outside the packages allowed to
// import the Prometheus library (checks).
func Labels(pairs ...string) labels.Labels { return labels.FromStrings(pairs...) }

// LabelSet is the type Labels returns, for writers that keep label sets between appends (the demo
// generator) without importing the Prometheus library.
type LabelSet = labels.Labels

// StaleNaN, appended to a series, ends it at once instead of five minutes later, as in Prometheus.
var StaleNaN = math.Float64frombits(value.StaleNaN)

// RunRollups builds pending rollups and applies the deletion rule every interval until ctx ends,
// starting at once.
func (s *Store) RunRollups(ctx context.Context, interval time.Duration) {
	t := s.clock.NewTicker(interval)
	defer t.Stop()
	for {
		if err := s.RollupOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("rollup run failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

// Settle writes to blocks, now, what the head holds that is old enough for a block, instead of
// leaving it to the background compactor. A writer that has just put a long history in (the demo)
// calls it before RollupOnce, so the rollups do not race the compactor over the same data.
func (s *Store) Settle(ctx context.Context) error { return s.raw.Compact(ctx) }

// RollupOnce reads the retention, builds every pending window level by level, oldest first, and
// deletes what the rule allows. One window is in memory at a time.
//
// A window that fails is recorded and skipped: the windows after it are still built, and it is
// tried again later (retryAfter). A coarser window that would read it waits for it, and so does
// the deletion of the data it is built from, so nothing is lost while it fails (spec 091). The
// error returned names the failing windows; the run itself went on.
func (s *Store) RollupOnce(ctx context.Context) (err error) {
	now := s.clock.Now()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.status.LastRun = &now
		if err == nil {
			s.status.LastSuccess, s.status.LastError = &now, ""
		} else {
			s.status.LastError = err.Error()
		}
	}()
	ret, err := s.retention(ctx)
	if err != nil {
		return fmt.Errorf("store: retention: %w", err)
	}
	s.current.Store(&ret)
	bounds := Boundaries(ret.RawDays)
	total := time.Duration(ret.TotalDays) * day
	backlog := 0
	for k := range Levels {
		backlog += len(s.pendingWindows(k, now, bounds, total))
	}
	s.mu.Lock()
	s.status.Backlog = backlog
	s.mu.Unlock()
	pending := map[windowKey]bool{}
	var missing []windowKey // pending windows of the previous level left unbuilt in this run
	unbuilt := 0
	for k := range Levels {
		var left []windowKey
		for _, ws := range s.pendingWindows(k, now, bounds, total) {
			if err := ctx.Err(); err != nil {
				return err
			}
			key := windowKey{k, ws.UnixMilli()}
			pending[key] = true
			if waitsFor(missing, ws, Levels[k].Window) || s.waitsForRetry(key, now) {
				left = append(left, key)
				continue
			}
			if err := s.buildWindow(ctx, k, ws); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				s.recordFailure(key, ws, err, now)
				left = append(left, key)
				continue
			}
			s.mu.Lock()
			delete(s.failed, key)
			s.status.Backlog = max(0, s.status.Backlog-1) // the estimate misses coarser windows
			s.mu.Unlock()
		}
		missing = left
		unbuilt += len(left)
	}
	s.mu.Lock()
	s.status.Backlog = unbuilt
	s.mu.Unlock()
	s.pruneArchive(now, bounds, total)
	// Raw blocks are deleted by the library's reload, through rawBlocksToDelete.
	return s.settleFailures(pending)
}

// waitsFor reports whether the window [ws, ws+w) holds one of the finer windows in missing: built
// without it, it would lose that window's data for good.
func waitsFor(missing []windowKey, ws time.Time, w time.Duration) bool {
	from, to := ws.UnixMilli(), ws.Add(w).UnixMilli()
	for _, m := range missing {
		if m.start >= from && m.start < to {
			return true
		}
	}
	return false
}

// waitsForRetry reports whether a failed window is not to be tried again yet.
func (s *Store) waitsForRetry(key windowKey, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.failed[key]
	return ok && now.Before(f.NextTry)
}

// recordFailure notes a failed build and when to try it again, and says so in the log.
func (s *Store) recordFailure(key windowKey, ws time.Time, err error, now time.Time) {
	s.mu.Lock()
	f, ok := s.failed[key]
	if !ok {
		f = &FailingWindow{Level: key.level, Resolution: model.Duration(Levels[key.level].Resolution).String(),
			WindowStart: ws, Since: now}
		s.failed[key] = f
	}
	f.Attempts++
	f.Error = err.Error()
	f.NextTry = now.Add(retryAfter(f.Attempts))
	attempts, next := f.Attempts, f.NextTry
	s.mu.Unlock()
	s.log.Warn("rollup window failed; the following windows go on without it", "level", key.level,
		"window", ws.Format(time.RFC3339), "attempts", attempts, "next_try", next.Format(time.RFC3339), "err", err)
}

// settleFailures forgets the failures of windows no longer pending (built, or past the total
// retention), publishes the others in the status, and returns them as the run's error.
func (s *Store) settleFailures(pending map[windowKey]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []FailingWindow
	for key, f := range s.failed {
		if !pending[key] {
			delete(s.failed, key)
			continue
		}
		list = append(list, *f)
	}
	slices.SortFunc(list, func(a, b FailingWindow) int {
		if c := a.WindowStart.Compare(b.WindowStart); c != 0 {
			return c
		}
		return a.Level - b.Level
	})
	s.status.Failing = list
	if len(list) == 0 {
		return nil
	}
	f := list[0]
	return fmt.Errorf("store: rollup windows failing: %d, the others are built; first: level %d window %s: %s",
		len(list), f.Level, f.WindowStart.Format(time.RFC3339), f.Error)
}

// ClockBehind is how far this machine's clock is behind the newest stored sample, when that is more
// than the out-of-order window: the library then refuses every new sample until the clock reaches
// it (#682). 0: new samples are taken.
func (s *Store) ClockBehind() time.Duration {
	if ahead := time.UnixMilli(s.raw.Head().MaxTime()).Sub(s.clock.Now()); ahead > outOfOrderWindow {
		return ahead
	}
	return 0
}

// Status returns the rollup state.
func (s *Store) Status() RollupStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Failing = slices.Clone(st.Failing)
	return st
}

// rawBlocksToDelete is the deletion rule for raw blocks (ADR-0004): a block is deleted once it
// is older than the raw retention and every level-0 window it overlaps exists, or once it is
// older than the total retention.
func (s *Store) rawBlocksToDelete(blocks []*tsdb.Block) map[ulid.ULID]struct{} {
	ret := s.current.Load()
	now := s.clock.Now()
	rawCut := now.Add(-time.Duration(ret.RawDays) * day).UnixMilli()
	totalCut := now.Add(-time.Duration(ret.TotalDays) * day).UnixMilli()
	out := map[ulid.ULID]struct{}{}
	for _, b := range blocks {
		maxT := b.MaxTime() // exclusive
		switch {
		case maxT <= totalCut:
			out[b.Meta().ULID] = struct{}{}
		case maxT <= rawCut && s.levelZeroCovers(b.MinTime(), maxT):
			out[b.Meta().ULID] = struct{}{}
		}
	}
	return out
}

// levelZeroCovers reports whether every level-0 window overlapping [mint, maxt) is rolled up,
// at level 0 or at any coarser level it was already promoted to.
func (s *Store) levelZeroCovers(mint, maxt int64) bool {
	w := Levels[0].Window
	for ws := windowStart(time.UnixMilli(mint), w); ws.UnixMilli() < maxt; ws = ws.Add(w) {
		if !s.coveredFrom(0, ws) {
			return false
		}
	}
	return true
}

// coveredFrom reports whether the window of level k starting at ws exists at level k or at any
// coarser level. Checking only the next level would strand a block whose next level was itself
// promoted in the same run.
func (s *Store) coveredFrom(k int, ws time.Time) bool {
	for j := k; j < len(Levels); j++ {
		if s.arch.Has(j, windowStart(ws, Levels[j].Window)) {
			return true
		}
	}
	return false
}

// pruneArchive applies the deletion rule to rollup blocks: a block goes once it is older than
// its level's upper boundary and a coarser level holds its window; any block goes once it is
// older than the total retention.
func (s *Store) pruneArchive(now time.Time, bounds []time.Duration, total time.Duration) {
	totalCut := now.Add(-total)
	for _, b := range s.arch.List(-1) {
		k := b.meta.Level
		end := b.meta.WindowEnd
		switch {
		case !end.After(totalCut):
			s.arch.remove(b)
		case k+1 < len(Levels) && !end.After(now.Add(-bounds[k+1])) && s.coveredFrom(k+1, b.meta.WindowStart):
			s.arch.remove(b)
		}
	}
}

// Overview describes the storage for the status endpoint (FR-019).
type Overview struct {
	DiskBytes int64          `json:"disk_bytes"`
	RawOldest *time.Time     `json:"raw_oldest"`
	Levels    []LevelSummary `json:"levels"`
	Rollups   RollupStatus   `json:"rollups"`
}

// LevelSummary is what one rollup level holds.
type LevelSummary struct {
	Resolution string     `json:"resolution"`
	Blocks     int        `json:"blocks"`
	Oldest     *time.Time `json:"oldest"`
	Newest     *time.Time `json:"newest"`
}

// Overview summarizes disk use, data age per resolution, and the rollup job.
func (s *Store) Overview() Overview {
	o := Overview{Rollups: s.Status()}
	if minT := s.rawMinTime(); minT != math.MaxInt64 {
		t := time.UnixMilli(minT).UTC()
		o.RawOldest = &t
	}
	for k, l := range Levels {
		sum := LevelSummary{Resolution: model.Duration(l.Resolution).String()}
		for _, b := range s.arch.List(k) {
			sum.Blocks++
			if sum.Oldest == nil {
				start := b.meta.WindowStart
				sum.Oldest = &start
			}
			end := b.meta.WindowEnd
			sum.Newest = &end
		}
		o.Levels = append(o.Levels, sum)
	}
	o.DiskBytes = dirSize(s.raw.Dir()) + dirSize(s.arch.dir)
	return o
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

// Snapshot writes a consistent copy of the time-series data into dir, while Epiak runs: a TSDB
// snapshot of the raw part (head included) in dir/tsdb, and the rollup blocks in dir/rollups.
// Files are hard-linked where possible; blocks never change, so links are safe.
func (s *Store) Snapshot(dir string) error {
	if err := s.raw.Snapshot(filepath.Join(dir, "tsdb"), true); err != nil {
		return fmt.Errorf("store: snapshot: %w", err)
	}
	s.arch.mu.RLock() // no block is removed while it is being copied
	defer s.arch.mu.RUnlock()
	for _, b := range s.arch.blocks {
		if err := copyTree(b.dir, filepath.Join(dir, "rollups", filepath.Base(b.dir))); err != nil {
			return fmt.Errorf("store: snapshot: %w", err)
		}
	}
	return nil
}

// copyTree copies a directory, hard-linking files when the file system allows it.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if err := os.Link(path, target); err == nil {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}
