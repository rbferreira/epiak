// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// The kernel announces a neighbor every time its state changes: one already looked at lately costs
// no query, so a busy segment does not load the database from the listener's own thread.
func TestPassiveDiscoveryAsksNothingAgainAboutANeighborItQueued(t *testing.T) {
	fx := newFixture(t)
	d, queries, err := db.OpenCounting(bg, filepath.Join(t.TempDir(), "counting.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	fx.store.DB = d
	fx.addRange(t, "lab", "192.0.2.0/29")
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	nb := Neighbor{IP: netip.MustParseAddr("192.0.2.4"), MAC: iana}
	if !fx.mgr.HandleNeighbor(bg, nb) {
		t.Fatal("a neighbor in the range was not queued")
	}
	queries.Reset()
	for range 1000 {
		fx.mgr.HandleNeighbor(bg, nb)
	}
	if n := queries.Count(); n != 0 {
		t.Errorf("%d queries for 1000 notifications of one neighbor", n)
	}
}

// A listener that fails for a reason that may pass is started again after a pause; one that cannot
// run here (ErrPassiveUnsupported) is not.
func TestPassiveWatcherIsStartedAgainAfterAnError(t *testing.T) {
	fx := newFixture(t)
	started := make(chan struct{}, 4)
	var calls atomic.Int64
	fx.mgr.Watch = func(ctx context.Context, _ func(Neighbor)) error {
		started <- struct{}{}
		if calls.Add(1) == 1 {
			return errors.New("the netlink socket was closed")
		}
		<-ctx.Done()
		return nil
	}
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	expect := func(n int, what string) {
		t.Helper()
		time.Sleep(50 * time.Millisecond)
		if got := len(started); got != n {
			t.Fatalf("%s: %d starts, want %d", what, got, n)
		}
	}
	fx.mgr.Sync(bg)
	expect(1, "first start")
	fx.mgr.Sync(bg)
	expect(1, "at once after the error")
	fx.clk.Advance(watchRetry + time.Second)
	fx.mgr.Sync(bg)
	expect(2, "after the pause")
}

// The neighbors remembered for the cooldown are forgotten when it is over.
func TestPassiveForgetsNeighborsAfterTheCooldown(t *testing.T) {
	fx := newFixture(t)
	fx.addRange(t, "lab", "192.0.2.0/29")
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	for _, ip := range []string{"192.0.2.1", "192.0.2.2"} {
		if !fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr(ip), MAC: iana}) {
			t.Fatalf("%s was not queued", ip)
		}
	}
	fx.clk.Advance(passiveCooldown + time.Second)
	if !fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("192.0.2.3"), MAC: iana}) {
		t.Fatal("192.0.2.3 was not queued")
	}
	fx.mgr.mu.Lock()
	n := len(fx.mgr.lastPassive)
	fx.mgr.mu.Unlock()
	if n != 1 {
		t.Errorf("%d neighbors remembered, want only the last one", n)
	}
}
