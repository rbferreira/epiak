// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"
	"time"
)

// TestLandingSoonAsksOncePerDelay: however often the checks say a landing changed, the engine is
// reloaded once per delay, and not at all before it.
func TestLandingSoonAsksOncePerDelay(t *testing.T) {
	old := landingDelay
	landingDelay = 50 * time.Millisecond
	t.Cleanup(func() { landingDelay = old })
	m := &monitoring{kick: make(chan struct{}, 1)}
	for range 5 {
		m.landingSoon()
	}
	select {
	case <-m.kick:
		t.Fatal("asked for an apply before the delay")
	default:
	}
	select {
	case <-m.kick:
	case <-time.After(2 * time.Second):
		t.Fatal("never asked for an apply")
	}
	time.Sleep(3 * landingDelay)
	select {
	case <-m.kick:
		t.Fatal("asked more than once for five changes")
	default:
	}
	// A later change is served again.
	m.landingSoon()
	select {
	case <-m.kick:
	case <-time.After(2 * time.Second):
		t.Fatal("a later change was not served")
	}
}
