// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"
)

// RawBlock writes past samples straight into one new block of a raw TSDB directory, without the
// head: what a writer that puts a long history in before the store opens uses (the demo, spec 097).
// Written through the head, months arrive at once and its compaction into two-hour blocks, each
// pass over every series, costs minutes; written as one block a day, the store opens on the blocks
// a long-running server would have compacted, and reads them the same.
//
// The store must not be open on the directory, and the blocks written must not overlap each other
// or the data the store later appends.
type RawBlock struct {
	bw *tsdb.BlockWriter
	n  int
}

// NewRawBlock starts a block in dir (the store's raw directory) for samples spanning at most span.
func NewRawBlock(dir string, log *slog.Logger, span time.Duration) (*RawBlock, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	// Twice the span, as for the rollup blocks: the writer's head refuses a sample older than its
	// first minus half its range.
	bw, err := tsdb.NewBlockWriter(log, dir, 2*span.Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("store: block writer: %w", err)
	}
	return &RawBlock{bw: bw}, nil
}

// Appender starts a write transaction on the block. It never hands a series reference back: one
// the caller kept would name another series in the next block or in the store's head.
func (b *RawBlock) Appender(ctx context.Context) Appender {
	return blockAppender{a: b.bw.Appender(ctx), n: &b.n}
}

// Flush writes the block to disk and releases the writer; nothing is written when no sample was.
func (b *RawBlock) Flush(ctx context.Context) error {
	defer func() { _ = b.bw.Close() }()
	if b.n == 0 {
		return nil
	}
	if _, err := b.bw.Flush(ctx); err != nil && !errors.Is(err, tsdb.ErrNoSeriesAppended) {
		return fmt.Errorf("store: writing a block: %w", err)
	}
	return nil
}

// Close releases the writer without writing the block.
func (b *RawBlock) Close() error { return b.bw.Close() }

type blockAppender struct {
	a storage.Appender
	n *int
}

func (a blockAppender) Append(_ uint64, l labels.Labels, t int64, v float64) (uint64, error) {
	if _, err := a.a.Append(0, l, t, v); err != nil {
		return 0, err
	}
	*a.n++
	return 0, nil
}

func (a blockAppender) Commit() error   { return a.a.Commit() }
func (a blockAppender) Rollback() error { return a.a.Rollback() }
