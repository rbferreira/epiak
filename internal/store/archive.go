// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"
	"github.com/prometheus/prometheus/tsdb/chunkenc"
)

// sidecarName is Epiak's label on a rollup block (research R7). It is written after the block
// itself, so a block without it is a block whose writing was interrupted.
const sidecarName = "epiak.json"

// sidecar describes a rollup block.
type sidecar struct {
	Level       int       `json:"level"`
	ResolutionS int64     `json:"resolution_s"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	Source      string    `json:"source"`
	Empty       bool      `json:"empty,omitempty"` // the window had no data; nothing to query
}

type windowKey struct {
	level int
	start int64 // ms
}

// archBlock is one rollup block in the archive.
type archBlock struct {
	meta  sidecar
	dir   string
	block *tsdb.Block // nil for an empty window
}

func (b *archBlock) start() int64 { return b.meta.WindowStart.UnixMilli() }
func (b *archBlock) end() int64   { return b.meta.WindowEnd.UnixMilli() }

// Archive holds the rollup blocks of every level in one directory (ADR-0004). Nothing compacts
// or rewrites them; a rebuilt window replaces its block.
type Archive struct {
	dir string
	log *slog.Logger

	mu     sync.RWMutex
	blocks map[windowKey]*archBlock
}

// OpenArchive opens the archive in dir, discarding interrupted writes.
func OpenArchive(dir string, log *slog.Logger) (*Archive, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("store: archive: %w", err)
	}
	a := &Archive{dir: dir, log: log, blocks: map[windowKey]*archBlock{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("store: archive: %w", err)
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(filepath.Join(path, sidecarName))
		if !e.IsDir() || strings.Contains(e.Name(), ".tmp") || errors.Is(err, fs.ErrNotExist) {
			log.Warn("removing an incomplete rollup block", "dir", e.Name())
			if err := os.RemoveAll(path); err != nil {
				return nil, fmt.Errorf("store: archive: %w", err)
			}
			continue
		}
		if err != nil { // not readable now (permissions, too many open files): nothing is moved
			return nil, fmt.Errorf("store: archive: %s: %w", e.Name(), err)
		}
		var m sidecar
		if err := json.Unmarshal(raw, &m); err != nil {
			// A power cut can leave the side file empty or half written: the block is put aside, and
			// Epiak starts with that window missing rather than not at all (#369).
			a.setAside(path, e.Name(), err)
			continue
		}
		b := &archBlock{meta: m, dir: path}
		if !m.Empty {
			if b.block, err = tsdb.OpenBlock(log, path, chunkenc.NewPool(), tsdb.DefaultPostingsDecoderFactory); err != nil {
				if notNow(err) {
					return nil, fmt.Errorf("store: archive: %s: %w", e.Name(), err)
				}
				a.setAside(path, e.Name(), err)
				continue
			}
		}
		key := windowKey{m.Level, m.WindowStart.UnixMilli()}
		if old, dup := a.blocks[key]; dup {
			// A crash between writing a rebuilt block and removing the old one: keep one.
			a.closeAndRemove(old)
		}
		a.blocks[key] = b
	}
	return a, nil
}

// Close closes every block.
func (a *Archive) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	var errs []error
	for _, b := range a.blocks {
		if b.block != nil {
			errs = append(errs, b.block.Close())
		}
	}
	return errors.Join(errs...)
}

// Has reports whether the window of level starting at start is built.
func (a *Archive) Has(level int, start time.Time) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	_, ok := a.blocks[windowKey{level, start.UnixMilli()}]
	return ok
}

// get returns one block, or nil.
func (a *Archive) get(level int, start time.Time) *archBlock {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.blocks[windowKey{level, start.UnixMilli()}]
}

// List returns the blocks of level (all levels when level < 0), oldest first.
func (a *Archive) List(level int) []*archBlock {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var out []*archBlock
	for _, b := range a.blocks {
		if level < 0 || b.meta.Level == level {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(x, y *archBlock) int {
		if x.start() != y.start() {
			return int(x.start() - y.start())
		}
		return x.meta.Level - y.meta.Level
	})
	return out
}

// write builds the block for one window with fill, which appends its samples, then registers it,
// replacing any block already there for that window.
func (a *Archive) write(ctx context.Context, m sidecar, fill func(storage.Appender) (int, error)) error {
	w := m.WindowEnd.Sub(m.WindowStart).Milliseconds()
	// The writer's head refuses a sample older than its first one minus half its block size
	// (out of bounds). Series are written one at a time, so the first sample can be anywhere in
	// the window and a later series can start at the window's first millisecond: twice the window
	// keeps every sample of the window appendable (spec 091). The block is still one window long,
	// since it spans only the samples written.
	bw, err := tsdb.NewBlockWriter(a.log, a.dir, 2*w)
	if err != nil {
		return fmt.Errorf("store: rollup writer: %w", err)
	}
	defer func() { _ = bw.Close() }()
	app := bw.Appender(ctx)
	n, err := fill(app)
	if err != nil {
		_ = app.Rollback()
		return err
	}
	if err := app.Commit(); err != nil {
		return fmt.Errorf("store: rollup commit: %w", err)
	}
	var dir string
	if n == 0 {
		m.Empty = true
		dir = filepath.Join(a.dir, fmt.Sprintf("empty-L%d-%d", m.Level, m.WindowStart.UnixMilli()))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("store: rollup: %w", err)
		}
	} else {
		id, err := bw.Flush(ctx)
		if err != nil {
			return fmt.Errorf("store: rollup flush: %w", err)
		}
		dir = filepath.Join(a.dir, id.String())
	}
	if err := writeSidecar(dir, m); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	b := &archBlock{meta: m, dir: dir}
	if !m.Empty {
		if b.block, err = tsdb.OpenBlock(a.log, dir, chunkenc.NewPool(), tsdb.DefaultPostingsDecoderFactory); err != nil {
			return fmt.Errorf("store: rollup open: %w", err)
		}
	}
	key := windowKey{m.Level, m.WindowStart.UnixMilli()}
	a.mu.Lock()
	old := a.blocks[key]
	a.blocks[key] = b
	a.mu.Unlock()
	if old != nil {
		a.closeAndRemove(old)
	}
	return nil
}

// writeSidecar writes the side file through a temporary file that reaches the disk before it is
// renamed, so a power cut leaves the old one or the new one, not an empty one (#369).
func writeSidecar(dir string, m sidecar) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("store: sidecar: %w", err)
	}
	tmp := filepath.Join(dir, sidecarName+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("store: sidecar: %w", err)
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("store: sidecar: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, sidecarName)); err != nil {
		return fmt.Errorf("store: sidecar: %w", err)
	}
	// The rename itself reaches the disk with the directory (where the system allows syncing one).
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// damagedDir, beside the archive, keeps the blocks that could not be read, for a person to look at.
const damagedDir = "rollups-damaged"

// notNow says whether a block failed to open for a reason of the moment (permissions, too many
// open files), not because it is damaged: such a block is never moved, the start fails as before.
func notNow(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}

// setAside moves a block Epiak cannot read out of the archive and logs why. A block it cannot move
// is left where it is, not loaded: nothing is ever deleted here.
func (a *Archive) setAside(path, name string, why error) {
	to := filepath.Join(filepath.Dir(a.dir), damagedDir, name)
	err := os.MkdirAll(filepath.Dir(to), 0o700)
	if err == nil {
		if _, statErr := os.Stat(to); statErr == nil {
			to += "." + strconv.FormatInt(time.Now().UnixNano(), 36) // a block with that name was set aside before
		}
		err = os.Rename(path, to)
	}
	if err != nil {
		a.log.Error("a damaged rollup block could not be moved aside; it is left in place and not read", "dir", name, "err", err, "damage", why)
		return
	}
	a.log.Warn("a damaged rollup block was moved aside; its window is missing until rebuilt", "dir", name, "to", to, "err", why)
}

// remove deletes one block from disk and from the index.
func (a *Archive) remove(b *archBlock) {
	a.mu.Lock()
	key := windowKey{b.meta.Level, b.start()}
	if a.blocks[key] == b {
		delete(a.blocks, key)
	}
	a.mu.Unlock()
	a.closeAndRemove(b)
}

func (a *Archive) closeAndRemove(b *archBlock) {
	if b.block != nil {
		_ = b.block.Close()
	}
	if err := os.RemoveAll(b.dir); err != nil {
		a.log.Error("removing a rollup block", "dir", b.dir, "err", err)
	}
}

// querier reads one block between mint and maxt (inclusive), or returns nil for an empty one.
func (b *archBlock) querier(mint, maxt int64) (storage.Querier, error) {
	if b.block == nil {
		return nil, nil
	}
	return tsdb.NewBlockQuerier(b.block, mint, maxt)
}
