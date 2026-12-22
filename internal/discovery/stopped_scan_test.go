// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// cancelNet stops the server (cancels the context) at the first probe of a scan.
type cancelNet struct {
	*fakeNet
	once   sync.Once
	cancel context.CancelFunc
}

func (c *cancelNet) Ping(ctx context.Context, ip netip.Addr, wait time.Duration) bool {
	c.once.Do(c.cancel)
	return c.fakeNet.Ping(ctx, ip, wait)
}

// A scan the server's stop cut short is not a scan done: the range is due again at the next start,
// not one interval later.
func TestAScanStoppedByShutdownIsNotRecordedAsDone(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}})
	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	fx.mgr.Scanner = &Scanner{Net: &cancelNet{fakeNet: fx.net, cancel: cancel}, Clock: fx.clk}
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	set, err := fx.store.GetSettings(bg)
	if err != nil {
		t.Fatal(err)
	}
	pace, _ := PaceByName(set.Pace)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.mgr.RunNext(ctx)
	}()
	drive(fx.clk, fx.net, pace, done)
	got, err := fx.store.GetRange(bg, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastScanAt != nil {
		t.Errorf("a scan the stop cut short was recorded at %v", got.LastScanAt)
	}
}
