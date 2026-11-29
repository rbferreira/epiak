// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
	"github.com/rbferreira/epiak/internal/netscan/netscantest"
)

func addresses(from string, n int) []netip.Addr {
	a := netip.MustParseAddr(from)
	var out []netip.Addr
	for range n {
		out = append(out, a)
		a = a.Next()
	}
	return out
}

// The scanner never sends more than the pace's rate, whatever the number of workers, and finds what
// answers: the same guarantee ADR-0018 gives the server, now where the agent runs it too.
func TestScannerRateNeverExceedsThePace(t *testing.T) {
	for _, pace := range []netscan.Pace{netscan.Quiet, netscan.Normal, netscan.Fast} {
		t.Run(pace.Name, func(t *testing.T) {
			clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
			fn := netscantest.New(clk)
			fn.Add("192.0.2.1", netscantest.Host{Ping: true, Open: []int{22}, MAC: "aa:bb:cc:00:00:01"})
			done := make(chan struct{})
			var found []netscan.Found
			go func() {
				defer close(done)
				found, _ = (&netscan.Scanner{Net: fn, Clock: clk}).Scan(context.Background(), addresses("192.0.2.0", 8), []int{22, 80, 443}, pace, nil)
			}()
			netscantest.Drive(clk, fn, pace, done)
			if want := 8*(1+3) + 2; fn.Probes() != want { // and two name lookups for the one device found
				t.Fatalf("%d probes, want %d", fn.Probes(), want)
			}
			if got := fn.MaxPerSecond(); got > pace.Rate {
				t.Fatalf("%d probes within one second, over the pace's %d", got, pace.Rate)
			}
			if len(found) != 1 || found[0].MAC != "aa:bb:cc:00:00:01" {
				t.Errorf("found %+v", found)
			}
		})
	}
}
