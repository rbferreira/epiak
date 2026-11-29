// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package events carries live changes to the clients of GET /events (spec 004, research R4): the
// incident engine and the API publish, each open stream subscribes. Publishing never waits for a
// client: a subscriber that falls behind is closed, and reconnects.
package events

import (
	"errors"
	"sync"
)

// Types of event.
const (
	State     = "state"     // an object's state changed
	Incident  = "incident"  // an incident opened, changed or resolved
	Config    = "config"    // hosts, checks, targets or maintenance changed: lists refetch
	Knowledge = "knowledge" // a knowledge entry was written: the queue and knowledge sections refetch
	Bye       = "bye"       // the server closes the stream
)

// Reasons a stream is closed by the server.
const (
	ReasonSlow     = "slow"
	ReasonRevoked  = "revoked"
	ReasonEnded    = "session_ended"
	ReasonShutdown = "shutdown"
)

// Event is one change. Data is encoded as JSON on the stream; it never holds a secret.
type Event struct {
	Type string
	Data any
}

// Buffer is how many events a subscriber may have waiting before it is closed as slow.
const Buffer = 256

// ErrTooMany refuses a subscriber past the hub's limit.
var ErrTooMany = errors.New("events: too many streams")

// Sub is one subscriber. Read C until Done is closed, then Reason says why.
type Sub struct {
	C     <-chan Event
	Done  <-chan struct{}
	Panel int64 // the panel access behind this stream, 0 for a user or a token

	c      chan Event
	done   chan struct{}
	once   sync.Once
	reason string
}

// Reason is why the stream was closed by the server; empty when it was not.
func (s *Sub) Reason() string {
	select {
	case <-s.done:
		return s.reason
	default:
		return ""
	}
}

func (s *Sub) close(reason string) {
	s.once.Do(func() {
		s.reason = reason
		close(s.done)
	})
}

// Hub fans events out to subscribers.
type Hub struct {
	max  int
	mu   sync.Mutex
	subs map[*Sub]struct{}
	gen  uint64 // events published so far
}

// Generation counts the events published so far: an answer built at one generation is still
// current while it has not changed.
func (h *Hub) Generation() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gen
}

// NewHub returns a hub that accepts at most max subscribers at once.
func NewHub(max int) *Hub { return &Hub{max: max, subs: map[*Sub]struct{}{}} }

// Subscribe adds a subscriber; panel is the panel access behind it, or 0.
func (h *Hub) Subscribe(panel int64) (*Sub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= h.max {
		return nil, ErrTooMany
	}
	c, done := make(chan Event, Buffer), make(chan struct{})
	s := &Sub{C: c, Done: done, Panel: panel, c: c, done: done}
	h.subs[s] = struct{}{}
	return s, nil
}

// Unsubscribe removes s; its stream has ended.
func (h *Hub) Unsubscribe(s *Sub) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
	s.close("")
}

// Publish sends e to every subscriber that keeps up, and closes the others.
func (h *Hub) Publish(e Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gen++
	for s := range h.subs {
		select {
		case s.c <- e:
		default:
			delete(h.subs, s)
			s.close(ReasonSlow)
		}
	}
}

// ClosePanel closes the streams of a panel access, which was revoked.
func (h *Hub) ClosePanel(id int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.Panel == id {
			delete(h.subs, s)
			s.close(ReasonRevoked)
		}
	}
}

// CloseAll closes every stream, for a shutdown.
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		delete(h.subs, s)
		s.close(ReasonShutdown)
	}
}

// Len is the number of open streams.
func (h *Hub) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
