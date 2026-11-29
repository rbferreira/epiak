// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"context"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
)

// pacer hands out probe slots one interval apart, to every worker of a scan: however many wait at
// once, any rate+1 consecutive probes are at least a second apart. An idle pacer does not save up
// slots, so there is no burst after a pause. A slot is reserved first (so workers queue in order),
// and the release itself is also kept one interval after the previous release: a worker that woke
// late from its slot cannot be followed by one that wakes on time, closer than the interval.
type pacer struct {
	mu       sync.Mutex
	clock    clock.Clock
	interval time.Duration
	next     time.Time // the next free slot
	last     time.Time // the last release; zero before the first
}

func newPacer(clk clock.Clock, rate int) *pacer {
	return &pacer{clock: clk, interval: time.Second / time.Duration(rate)}
}

// reserve takes the next slot and says how long until it.
func (p *pacer) reserve() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	if p.next.Before(now) {
		p.next = now
	}
	d := p.next.Sub(now)
	p.next = p.next.Add(p.interval)
	return d
}

// release lets the caller go when at least one interval has passed since the previous release,
// and otherwise says how much longer to wait.
func (p *pacer) release() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	if !p.last.IsZero() {
		if d := p.last.Add(p.interval).Sub(now); d > 0 {
			return d
		}
	}
	p.last = now
	return 0
}

// wait blocks until the caller may send one probe, or ctx ends.
func (p *pacer) wait(ctx context.Context) error {
	d := p.reserve()
	for {
		if d > 0 {
			select {
			case <-p.clock.After(d):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d = p.release(); d <= 0 {
			return nil
		}
	}
}
