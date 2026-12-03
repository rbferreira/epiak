// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package netscantest is a network in a map for the tests of anything that scans: RFC 5737
// addresses, nothing real is probed. It records when each probe was sent, so a test can measure the
// rate against a fake clock.
package netscantest

import (
	"context"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
)

// Host is how an address of the fake network answers.
type Host struct {
	Ping          bool
	Open          []int
	Names         []string
	MAC           string
	MDNS, NetBIOS []string
}

// Net is a netscan.Network (and Identifier) whose hosts are in a map.
type Net struct {
	Clk   clock.Clock
	Hosts map[netip.Addr]Host

	mu     sync.Mutex
	times  []time.Time
	asked  map[netip.Addr]int // everything asked of an address, names and the neighbor table included
	probes atomic.Int64
}

// New returns an empty network on the clock.
func New(clk clock.Clock) *Net { return &Net{Clk: clk, Hosts: map[netip.Addr]Host{}} }

// Add adds a host at ip.
func (n *Net) Add(ip string, h Host) { n.Hosts[netip.MustParseAddr(ip)] = h }

// Probes is how many probes were sent.
func (n *Net) Probes() int { return int(n.probes.Load()) }

// Times is when each probe was sent, sorted.
func (n *Net) Times() []time.Time {
	n.mu.Lock()
	out := slices.Clone(n.times)
	n.mu.Unlock()
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// MaxPerSecond is the most probes sent in any window of one second: rate+1 consecutive probes that
// are less than a second apart exceed a pace of rate.
func (n *Net) MaxPerSecond() int {
	ts := n.Times()
	most := 0
	for i := range ts {
		j := i
		for j < len(ts) && ts[j].Sub(ts[i]) < time.Second {
			j++
		}
		most = max(most, j-i)
	}
	return most
}

// Asked is how many times anything at all was asked of the address: an echo, a port, a name, the
// neighbor table. A test that says an address was left alone checks it is zero.
func (n *Net) Asked(ip netip.Addr) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.asked[ip]
}

func (n *Net) touch(ip netip.Addr) {
	n.mu.Lock()
	if n.asked == nil {
		n.asked = map[netip.Addr]int{}
	}
	n.asked[ip]++
	n.mu.Unlock()
}

func (n *Net) sent(ip netip.Addr) {
	n.touch(ip)
	n.mu.Lock()
	n.times = append(n.times, n.Clk.Now())
	n.mu.Unlock()
	n.probes.Add(1)
}

// Ping answers an echo.
func (n *Net) Ping(_ context.Context, ip netip.Addr, _ time.Duration) bool {
	n.sent(ip)
	return n.Hosts[ip].Ping
}

// Connect answers a connection.
func (n *Net) Connect(_ context.Context, ip netip.Addr, port int, _ time.Duration) netscan.Reply {
	n.sent(ip)
	if slices.Contains(n.Hosts[ip].Open, port) {
		return netscan.Open
	}
	return netscan.NoReply
}

// Names answers a reverse-DNS lookup.
func (n *Net) Names(_ context.Context, ip netip.Addr) []string {
	n.touch(ip)
	return n.Hosts[ip].Names
}

// MAC reads the fake neighbor table.
func (n *Net) MAC(ip netip.Addr) string {
	n.touch(ip)
	return n.Hosts[ip].MAC
}

// MDNS answers an mDNS query; it is a probe.
func (n *Net) MDNS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	n.sent(ip)
	return n.Hosts[ip].MDNS
}

// NetBIOS answers a node status query; it is a probe.
func (n *Net) NetBIOS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	n.sent(ip)
	return n.Hosts[ip].NetBIOS
}

// Drive advances the fake clock one slot of the pace at a time, waiting for each slot's probe, so
// the times the network records are the slots themselves. It returns when done is closed.
func Drive(clk *clock.Fake, n *Net, pace netscan.Pace, done <-chan struct{}) {
	step := time.Second / time.Duration(pace.Rate)
	for {
		select {
		case <-done:
			return
		default:
		}
		before := n.probes.Load()
		clk.Advance(step)
		deadline := time.Now().Add(time.Second)
		for n.probes.Load() == before && time.Now().Before(deadline) {
			select {
			case <-done:
				return
			default:
			}
			runtime.Gosched()
			time.Sleep(20 * time.Microsecond)
		}
	}
}
