// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package clock

import (
	"sort"
	"sync"
	"time"
)

// Fake is a Clock that only moves when the test moves it. It is safe for concurrent use.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	tickers []*fakeTicker
}

// NewFake returns a Fake clock set to start.
func NewFake(start time.Time) *Fake { return &Fake{now: start} }

// Now returns the current fake time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// After returns a channel that fires when the fake time reaches now+d.
func (f *Fake) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	if d <= 0 {
		f.mu.Lock()
		ch <- f.now
		f.mu.Unlock()
		return ch
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{deadline: f.now.Add(d), ch: ch}
	f.timers = append(f.timers, t)
	return ch
}

// NewTicker returns a ticker that fires every d of fake time. Panics if d <= 0.
func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive interval for NewTicker")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTicker{
		fake:   f,
		period: d,
		next:   f.now.Add(d),
		ch:     make(chan time.Time, 1),
	}
	f.tickers = append(f.tickers, t)
	return t
}

// Advance moves the clock forward by d and fires every timer and ticker that falls due
// within (now, now+d]. Channels have a buffer of 1 and a send that would block is dropped.
func (f *Fake) Advance(d time.Duration) {
	if d < 0 {
		panic("clock: negative Advance")
	}
	f.mu.Lock()
	end := f.now.Add(d)

	type event struct {
		at time.Time
		ch chan<- time.Time
	}
	var events []event

	// fire timers whose deadline <= end, remove them from the list
	remaining := f.timers[:0]
	for _, t := range f.timers {
		if !t.deadline.After(end) {
			events = append(events, event{at: t.deadline, ch: t.ch})
		} else {
			remaining = append(remaining, t)
		}
	}
	f.timers = remaining

	// fire tickers for each period in (now, end]; forget stopped ones
	active := f.tickers[:0]
	for _, t := range f.tickers {
		if t.stopped {
			continue
		}
		active = append(active, t)
		for !t.next.After(end) {
			events = append(events, event{at: t.next, ch: t.ch})
			t.next = t.next.Add(t.period)
		}
	}
	f.tickers = active
	f.now = end
	f.mu.Unlock()

	// deliver in time order across timers and tickers, as the documentation promises
	sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })

	// send outside the lock
	for _, e := range events {
		select {
		case e.ch <- e.at:
		default:
		}
	}
}

// Waiters returns how many timers and active tickers are pending.
func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.timers)
	for _, t := range f.tickers {
		if !t.stopped {
			n++
		}
	}
	return n
}

type fakeTimer struct {
	deadline time.Time
	ch       chan time.Time
}

type fakeTicker struct {
	fake    *Fake
	period  time.Duration
	next    time.Time
	ch      chan time.Time
	stopped bool
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }

// Stop prevents any further ticks. It is safe to call more than once.
func (t *fakeTicker) Stop() {
	t.fake.mu.Lock()
	defer t.fake.mu.Unlock()
	t.stopped = true
}
