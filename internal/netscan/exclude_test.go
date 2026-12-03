// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan_test

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
)

func TestParseEntry(t *testing.T) {
	cases := []struct {
		in, kind, entry string
		first, last     string
		err             error
	}{
		{in: "192.0.2.7", kind: netscan.KindAddress, entry: "192.0.2.7", first: "192.0.2.7", last: "192.0.2.7"},
		{in: " 192.0.2.10 - 192.0.2.20 ", kind: netscan.KindRange, entry: "192.0.2.10-192.0.2.20", first: "192.0.2.10", last: "192.0.2.20"},
		{in: "192.0.2.0/28", kind: netscan.KindNetwork, entry: "192.0.2.0/28", first: "192.0.2.0", last: "192.0.2.15"},
		{in: "192.0.2.77/28", kind: netscan.KindNetwork, entry: "192.0.2.64/28", first: "192.0.2.64", last: "192.0.2.79"},
		{in: "192.0.2.7/32", kind: netscan.KindNetwork, entry: "192.0.2.7/32", first: "192.0.2.7", last: "192.0.2.7"},
		{in: "192.0.2.20-192.0.2.10", err: netscan.ErrEntryOrder},
		{in: "", err: netscan.ErrEntryForm},
		{in: "web1", err: netscan.ErrEntryForm},
		{in: "192.0.2.300", err: netscan.ErrEntryForm},
		{in: "192.0.2.1-", err: netscan.ErrEntryForm},
		{in: "192.0.2.1-web", err: netscan.ErrEntryForm},
		{in: "192.0.2.0/40", err: netscan.ErrEntryForm},
		{in: "2001:db8::1", err: netscan.ErrEntryIPv6},
		{in: "2001:db8::/32", err: netscan.ErrEntryIPv6},
		{in: "2001:db8::1-2001:db8::9", err: netscan.ErrEntryIPv6},
		{in: "::ffff:192.0.2.1", err: netscan.ErrEntryIPv6},
	}
	for _, c := range cases {
		sp, kind, entry, err := netscan.ParseEntry(c.in)
		if !errors.Is(err, c.err) {
			t.Errorf("%q: error %v, want %v", c.in, err, c.err)
			continue
		}
		if c.err != nil {
			continue
		}
		first, _ := netscan.Number(netip.MustParseAddr(c.first))
		last, _ := netscan.Number(netip.MustParseAddr(c.last))
		if kind != c.kind || entry != c.entry || sp.First != first || sp.Last != last {
			t.Errorf("%q: %v %q %q %+v", c.in, kind, entry, c.in, sp)
		}
	}
}

func spans(t *testing.T, entries ...string) netscan.Exclusions {
	t.Helper()
	e, err := netscan.ParseEntries(entries)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestExclusionsMatchByAddressWhateverTheForm(t *testing.T) {
	e := spans(t, "192.0.2.7", "192.0.2.10-192.0.2.20", "198.51.100.0/28", "192.0.2.15-192.0.2.30") // the last overlaps
	in := []string{"192.0.2.7", "192.0.2.10", "192.0.2.20", "192.0.2.25", "192.0.2.30", "198.51.100.0", "198.51.100.15"}
	out := []string{"192.0.2.6", "192.0.2.8", "192.0.2.9", "192.0.2.31", "198.51.100.16", "203.0.113.1", "2001:db8::1"}
	for _, a := range in {
		if !e.Contains(netip.MustParseAddr(a)) {
			t.Errorf("%s is not excluded", a)
		}
	}
	for _, a := range out {
		if e.Contains(netip.MustParseAddr(a)) {
			t.Errorf("%s is excluded", a)
		}
	}
	if (netscan.Exclusions{}).Contains(netip.MustParseAddr("192.0.2.1")) {
		t.Error("nothing excluded, yet an address is")
	}
}

func TestCountInTheAddressesAScanProbes(t *testing.T) {
	p := netip.MustParsePrefix("192.0.2.0/24") // a scan probes .1 to .254
	cases := map[string]int{
		"192.0.2.0/24":            254, // the network and broadcast addresses are not probed anyway
		"192.0.2.0":               0,
		"192.0.2.255":             0,
		"192.0.2.10-192.0.2.20":   11,
		"192.0.2.0/28":            15,
		"198.51.100.0/24":         0,
		"192.0.2.250-192.0.2.255": 5,
		"192.0.2.100-192.0.2.110": 11,
		"192.0.0.0/16":            254,
		"192.0.2.1-192.0.2.1":     1,
	}
	for in, want := range cases {
		if got := spans(t, in).CountIn(p); got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
	if got := spans(t, "192.0.2.10-192.0.2.20", "192.0.2.15-192.0.2.30").CountIn(p); got != 21 {
		t.Errorf("overlapping entries count once: %d", got)
	}
	if first, last := netscan.Bounds(p); int(last-first)+1 != netscan.Count(p) {
		t.Errorf("bounds %d %d disagree with Count %d", first, last, netscan.Count(p))
	}
	for _, c := range []string{"192.0.2.7/32", "192.0.2.6/31", "192.0.2.0/30"} {
		pp := netip.MustParsePrefix(c)
		if first, last := netscan.Bounds(pp); int(last-first)+1 != netscan.Count(pp) {
			t.Errorf("%s: bounds disagree with Count", c)
		}
	}
}

// strictNet records every call that could put a packet on the wire, names included, with the address.
type strictNet struct {
	mu    sync.Mutex
	calls map[netip.Addr][]string
	first func(ip netip.Addr) // called once, with the address of the first call of any kind, before it returns
	once  sync.Once
}

func (n *strictNet) hit(ip netip.Addr, what string) {
	if n.first != nil {
		n.once.Do(func() { n.first(ip) })
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.calls == nil {
		n.calls = map[netip.Addr][]string{}
	}
	n.calls[ip] = append(n.calls[ip], what)
}
func (n *strictNet) Ping(_ context.Context, ip netip.Addr, _ time.Duration) bool {
	n.hit(ip, "ping")
	return true
}
func (n *strictNet) Connect(_ context.Context, ip netip.Addr, port int, _ time.Duration) netscan.Reply {
	n.hit(ip, "connect")
	return netscan.Open
}
func (n *strictNet) Names(_ context.Context, ip netip.Addr) []string {
	n.hit(ip, "names")
	return []string{"x.example.com"}
}
func (n *strictNet) MAC(ip netip.Addr) string { n.hit(ip, "mac"); return "" }
func (n *strictNet) MDNS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	n.hit(ip, "mdns")
	return nil
}
func (n *strictNet) NetBIOS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	n.hit(ip, "netbios")
	return nil
}

// Story 2.1: nothing of any kind (echo, port, reverse DNS, mDNS, NetBIOS, neighbor table) is asked
// of an excluded address, while the others are scanned in full.
func TestScanExcludingSendsNothingToAnExcludedAddress(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	net := &strictNet{}
	skip := spans(t, "192.0.2.3", "192.0.2.5-192.0.2.6")
	var found []netscan.Found
	var skipped int
	done := make(chan struct{})
	go func() {
		defer close(done)
		found, skipped, _ = (&netscan.Scanner{Net: net, Clock: clk}).ScanExcluding(context.Background(), addresses("192.0.2.1", 8), skip, []int{22, 80}, netscan.Fast, nil)
	}()
	step := time.Second / time.Duration(netscan.Fast.Rate)
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
			clk.Advance(step)
			time.Sleep(50 * time.Microsecond)
		}
	}
	if skipped != 3 {
		t.Errorf("skipped %d, want 3", skipped)
	}
	for _, ip := range []string{"192.0.2.3", "192.0.2.5", "192.0.2.6"} {
		if got := net.calls[netip.MustParseAddr(ip)]; len(got) != 0 {
			t.Errorf("%s was asked: %v", ip, got)
		}
	}
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.4", "192.0.2.7", "192.0.2.8"} {
		if got := net.calls[netip.MustParseAddr(ip)]; len(got) < 6 { // echo, two ports, names, mDNS, NetBIOS, MAC
			t.Errorf("%s was scanned only with %v", ip, got)
		}
	}
	if len(found) != 5 {
		t.Errorf("%d found, want 5", len(found))
	}
}

// An address excluded while the scan runs is not asked anything, when the scan has not reached it:
// the list is consulted again right before each step, not once at the start.
func TestAnEntryAddedWhileTheScanRunsHoldsForTheAddressesNotReached(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	all := addresses("192.0.2.1", 8)
	var current atomic.Pointer[netscan.Exclusions]
	empty := netscan.Exclusions{}
	current.Store(&empty)
	triggered := make(chan struct{})
	net := &strictNet{}
	var kept netip.Addr
	net.first = func(ip netip.Addr) {
		// The first call is held here: the clock is not advanced, so no other address has a turn yet.
		// Every address but the one asking is added to the list.
		kept = ip
		var sp []netscan.Span
		for _, a := range all {
			if n, _ := netscan.Number(a); a != ip {
				sp = append(sp, netscan.Span{First: n, Last: n})
			}
		}
		ex := netscan.NewExclusions(sp...)
		current.Store(&ex)
		close(triggered)
	}
	skip := empty.WithLive(func() netscan.Exclusions { return *current.Load() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = (&netscan.Scanner{Net: net, Clock: clk}).ScanExcluding(context.Background(), all, skip, []int{22, 80}, netscan.Fast, nil)
	}()
	<-triggered
	step := time.Second / time.Duration(netscan.Fast.Rate)
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
			clk.Advance(step)
			time.Sleep(50 * time.Microsecond)
		}
	}
	for _, ip := range all {
		got := net.calls[ip]
		if ip == kept {
			continue
		}
		if len(got) != 0 {
			t.Errorf("%s was excluded while the scan ran and was still asked: %v", ip, got)
		}
	}
}

// The same list, asked of a single address as the follow-up of a neighbor notification does: the list
// read before the entry existed still holds for it.
func TestAListReadEarlierStillSeesWhatWasAddedAfterwards(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.9")
	var current atomic.Pointer[netscan.Exclusions]
	empty := netscan.Exclusions{}
	current.Store(&empty)
	skip := empty.WithLive(func() netscan.Exclusions { return *current.Load() })
	if skip.Contains(ip) {
		t.Fatal("excluded before it was added")
	}
	added := spans(t, "192.0.2.9")
	current.Store(&added)
	if !skip.Contains(ip) {
		t.Error("an entry added later does not hold")
	}
	net := &strictNet{}
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	found, skipped, _ := (&netscan.Scanner{Net: net, Clock: clk}).ScanExcluding(context.Background(), []netip.Addr{ip}, skip, []int{22}, netscan.Fast, nil)
	if len(net.calls) != 0 || len(found) != 0 || skipped != 1 {
		t.Errorf("asked %v, found %v, skipped %d", net.calls, found, skipped)
	}
}
