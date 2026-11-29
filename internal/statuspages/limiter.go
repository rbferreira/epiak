// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package statuspages

import (
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
)

// Limit is how many requests one address may make to the public routes per Window (spec 055).
const (
	Limit  = 30
	Window = time.Minute
	// maxTracked bounds the memory: past it, windows that ended are dropped first.
	maxTracked = 10000
)

// Limiter counts requests per address in fixed windows.
type Limiter struct {
	Clock clock.Clock

	mu   sync.Mutex
	seen map[string]*window
}

type window struct {
	start time.Time
	n     int
}

// Allow counts a request from addr. When it is over the limit it says how long to wait.
func (l *Limiter) Allow(addr string) (ok bool, retryAfter time.Duration) {
	now := l.Clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string]*window{}
	}
	w := l.seen[addr]
	if w == nil || now.Sub(w.start) >= Window {
		if w == nil && len(l.seen) >= maxTracked {
			for k, v := range l.seen {
				if now.Sub(v.start) >= Window {
					delete(l.seen, k)
				}
			}
		}
		w = &window{start: now}
		l.seen[addr] = w
	}
	w.n++
	if w.n > Limit {
		return false, w.start.Add(Window).Sub(now)
	}
	return true, 0
}
