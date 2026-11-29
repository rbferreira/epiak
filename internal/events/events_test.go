// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"errors"
	"testing"
)

func TestPublishReachesEverySubscriber(t *testing.T) {
	h := NewHub(4)
	a, _ := h.Subscribe(0)
	b, _ := h.Subscribe(7)
	h.Publish(Event{Type: State, Data: "x"})
	for _, s := range []*Sub{a, b} {
		if e := <-s.C; e.Type != State {
			t.Fatalf("got %+v", e)
		}
	}
}

// TestSlowSubscriberIsClosed: publishing never waits; a subscriber that does not read is dropped.
func TestSlowSubscriberIsClosed(t *testing.T) {
	h := NewHub(4)
	slow, _ := h.Subscribe(0)
	fast, _ := h.Subscribe(0)
	for i := range Buffer + 1 {
		h.Publish(Event{Type: State, Data: i})
		<-fast.C
	}
	select {
	case <-slow.Done:
	default:
		t.Fatal("slow subscriber still open")
	}
	if slow.Reason() != ReasonSlow || h.Len() != 1 || fast.Reason() != "" {
		t.Fatalf("reason %q, len %d", slow.Reason(), h.Len())
	}
}

func TestLimit(t *testing.T) {
	h := NewHub(2)
	a, _ := h.Subscribe(0)
	if _, err := h.Subscribe(0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Subscribe(0); !errors.Is(err, ErrTooMany) {
		t.Fatalf("third: %v", err)
	}
	h.Unsubscribe(a)
	if _, err := h.Subscribe(0); err != nil {
		t.Fatalf("after one left: %v", err)
	}
}

func TestClosePanelAndAll(t *testing.T) {
	h := NewHub(4)
	panel, _ := h.Subscribe(3)
	user, _ := h.Subscribe(0)
	h.ClosePanel(3)
	if panel.Reason() != ReasonRevoked || user.Reason() != "" {
		t.Fatalf("panel %q user %q", panel.Reason(), user.Reason())
	}
	h.CloseAll()
	if user.Reason() != ReasonShutdown || h.Len() != 0 {
		t.Fatalf("user %q len %d", user.Reason(), h.Len())
	}
}
