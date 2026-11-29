// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"testing"
	"time"
)

// TestAlive: the engine counts as running only while Run keeps finishing its ticks (spec 046).
func TestAlive(t *testing.T) {
	e := newEnv(t)
	if e.eng.Alive(e.clk.Now()) {
		t.Fatal("alive before the first tick")
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { e.eng.Run(ctx); close(done) }()
	for i := 0; i < 400 && !e.eng.Alive(e.clk.Now()); i++ {
		e.clk.Advance(5 * time.Second)
		time.Sleep(5 * time.Millisecond)
	}
	if !e.eng.Alive(e.clk.Now()) {
		t.Fatal("not alive after ticks")
	}
	cancel()
	<-done
	e.clk.Advance(aliveWithin + time.Second)
	if e.eng.Alive(e.clk.Now()) {
		t.Error("still alive 31 s after the loop stopped")
	}
}
