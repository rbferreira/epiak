// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package report keeps the latest complete list an agent has read of something (its listening
// sockets, its firewall) until the server has taken it. Lists are sent when they change and after
// every connection; one that could not be sent stays pending, and a newer one replaces it.
package report

import (
	"context"
	"sync"
)

// Latest holds the current value and the one the server last took.
type Latest[T any] struct {
	// sendMu serialises the senders: one called while another is in flight returns at once, the
	// next round sends what is pending then, so a slow server never piles up senders or lets an
	// older list land after a newer.
	sendMu sync.Mutex

	mu   sync.Mutex
	cur  *T
	fp   string // what cur says, without the time it was read
	sent *T
}

// Set makes v the current value. fp is a fingerprint of what v says; a value with the fingerprint
// the current one has is not a change and is dropped.
func (l *Latest[T]) Set(v *T, fp string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur != nil && l.fp == fp {
		return
	}
	l.cur, l.fp = v, fp
}

// Pending is the current value when the server has not taken it, nil otherwise.
func (l *Latest[T]) Pending() *T {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur == nil || l.cur == l.sent {
		return nil
	}
	return l.cur
}

// MarkSent records that v reached the server. A value that is no longer the current one is not
// recorded: the newer one is still to be sent.
func (l *Latest[T]) MarkSent(v *T) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if v == l.cur {
		l.sent = v
	}
}

// Resend makes the current value pending again: after a connection the server may not have it.
func (l *Latest[T]) Resend() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = nil
}

// Report sends what is pending with send and marks it sent when that succeeds.
func (l *Latest[T]) Report(ctx context.Context, send func(context.Context, *T) error) {
	if !l.sendMu.TryLock() {
		return
	}
	defer l.sendMu.Unlock()
	if v := l.Pending(); v != nil && send(ctx, v) == nil {
		l.MarkSent(v)
	}
}

// Reconnected sends the current value again after a connection. It waits for a report in flight
// first, which would otherwise mark the value sent after the request to resend.
func (l *Latest[T]) Reconnected(ctx context.Context, send func(context.Context, *T) error) {
	l.sendMu.Lock()
	l.Resend()
	l.sendMu.Unlock()
	l.Report(ctx, send)
}
