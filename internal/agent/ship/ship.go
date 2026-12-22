// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package ship sends each collection to the server, or to the disk buffer when the server cannot
// take it, and replays the buffer oldest first once the server is back (spec 003, FR-008,
// research R10).
package ship

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/agent/buffer"
	"github.com/rbferreira/epiak/internal/agent/conn"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// Client is the part of conn.Client the shipper uses.
type Client interface {
	Write(ctx context.Context, batch []byte) error
	Results(ctx context.Context, res agentproto.Results) error
}

// Shipper owns the order of batches: while anything is buffered, new batches queue behind it.
type Shipper struct {
	Buffer *buffer.Buffer
	Client Client
	Log    *slog.Logger
	// MaxBackoff bounds the wait between replay attempts; tests shorten it.
	MaxBackoff time.Duration

	wake chan struct{}
}

// New returns a Shipper.
func New(b *buffer.Buffer, c Client, log *slog.Logger) *Shipper {
	return &Shipper{Buffer: b, Client: c, Log: log, MaxBackoff: agentproto.MaxBackoff, wake: make(chan struct{}, 1)}
}

// Send ships one collection. It never blocks on a server that is down for longer than one
// request's timeout.
func (s *Shipper) Send(ctx context.Context, rec buffer.Record) {
	if s.Buffer.Empty() {
		err := s.Client.Write(ctx, rec.Batch)
		if s.done(err) {
			if err == nil {
				// The buffer is empty and the data went live: nothing says it is unavailable now.
				s.Buffer.ClearFailed()
			}
			return
		}
	}
	if err := s.Buffer.Append(rec); err != nil {
		s.Log.Warn("cannot write to the buffer; sending live data only", "err", err)
		// Better out of order than lost: the server takes late samples within its window.
		if err := s.Client.Write(ctx, rec.Batch); err != nil && !s.done(err) {
			s.Log.Warn("batch lost: the server is unavailable and the buffer cannot be written", "samples", rec.Samples)
		}
		return
	}
	s.Kick()
}

// done reports whether a write ended the batch's life: stored, or refused for good.
func (s *Shipper) done(err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, conn.ErrRejected):
		s.Log.Warn("the server refused a batch; dropping it", "err", err)
		return true
	}
	return false
}

// Kick asks the replay loop to try now, after a connection or a new buffered batch.
func (s *Shipper) Kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run replays the buffer until ctx ends.
func (s *Shipper) Run(ctx context.Context) {
	backoff := time.Second
	for {
		wait := time.Duration(0)
		if !s.drain(ctx) {
			wait = backoff
			backoff = min(backoff*2, s.MaxBackoff)
		} else {
			backoff = time.Second
		}
		s.reportGaps(ctx)
		var timer <-chan time.Time
		if wait > 0 {
			timer = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-timer:
		}
	}
}

// drain sends buffered records oldest first; false when the server stopped taking them.
func (s *Shipper) drain(ctx context.Context) bool {
	sent := 0
	defer func() {
		if sent > 0 {
			s.Log.Info("sent buffered metrics", "batches", sent)
		}
	}()
	for ctx.Err() == nil {
		rec, ok, err := s.Buffer.Peek()
		if err != nil {
			s.Log.Warn("reading the buffer failed", "err", err)
			return false
		}
		if !ok {
			return true
		}
		if err := s.Client.Write(ctx, rec.Batch); !s.done(err) {
			return false
		}
		s.Buffer.Pop()
		sent++
	}
	return false
}

// maxGaps is the most gaps one report carries: a server keeps that many of a request and answers
// it as taken all the same (agentsrv's maxResultGaps).
const maxGaps = 100

// reportGaps tells the server what the buffer had to drop, maxGaps at a time.
func (s *Shipper) reportGaps(ctx context.Context) {
	for gaps := s.Buffer.Gaps(); len(gaps) > 0 && ctx.Err() == nil; gaps = s.Buffer.Gaps() {
		gaps = gaps[:min(len(gaps), maxGaps)]
		if err := s.Client.Results(ctx, agentproto.Results{Gaps: gaps}); err != nil {
			return
		}
		s.Buffer.GapsReported(gaps)
		for _, g := range gaps {
			s.Log.Warn("buffered metrics were dropped: the server was unreachable for longer than the buffer holds",
				"from", g.From, "to", g.To, "samples", g.Samples)
		}
	}
}
