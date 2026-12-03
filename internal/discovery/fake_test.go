// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"bytes"
	"context"
	"log/slog"
	"net/netip"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
)

var bg = context.Background()

// fakeHost is how an address of the fake network answers.
type fakeHost struct {
	ping   bool
	open   []int
	refuse bool // closed ports answer with a refusal, as a machine with a firewall that rejects does
	names  []string
	mac    string

	mdns, netbios []string // what the device answers on 5353 and on UDP 137
	v6            []netip.Addr
}

// fakeNet is a network in a map: RFC 5737 addresses, nothing real is probed.
type fakeNet struct {
	clk   clock.Clock
	hosts map[netip.Addr]fakeHost

	noICMP bool // neither CAP_NET_RAW nor ping_group_range: every echo fails
	block  chan struct{}

	mu       sync.Mutex
	times    []time.Time  // when each probe was sent
	addrs    []netip.Addr // and to which address
	lookups  []netip.Addr // the reverse lookups and neighbor table reads, which are not counted as probes
	probes   atomic.Int64
	connects atomic.Int64
	pings    atomic.Int64
}

func newFakeNet(clk clock.Clock) *fakeNet {
	return &fakeNet{clk: clk, hosts: map[netip.Addr]fakeHost{}}
}

// probedAddresses lists the addresses probes were sent to.
func (f *fakeNet) probedAddresses() []netip.Addr {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.addrs)
}

func (f *fakeNet) add(ip string, h fakeHost) { f.hosts[netip.MustParseAddr(ip)] = h }

func (f *fakeNet) sent(ip netip.Addr) {
	f.mu.Lock()
	f.addrs = append(f.addrs, ip)
	f.times = append(f.times, f.clk.Now())
	f.mu.Unlock()
	f.probes.Add(1)
}

func (f *fakeNet) Ping(_ context.Context, ip netip.Addr, _ time.Duration) bool {
	f.sent(ip)
	f.pings.Add(1)
	if f.block != nil {
		<-f.block
	}
	return !f.noICMP && f.hosts[ip].ping
}

func (f *fakeNet) Connect(_ context.Context, ip netip.Addr, port int, _ time.Duration) Reply {
	f.sent(ip)
	f.connects.Add(1)
	h, ok := f.hosts[ip]
	if !ok {
		return NoReply
	}
	for _, p := range h.open {
		if p == port {
			return Open
		}
	}
	if h.refuse {
		return Refused
	}
	return NoReply
}

func (f *fakeNet) Names(_ context.Context, ip netip.Addr) []string {
	f.touched(ip)
	return f.hosts[ip].names
}

func (f *fakeNet) MAC(ip netip.Addr) string {
	f.touched(ip)
	return f.hosts[ip].mac
}

// touched records a call that is not a counted probe (a reverse lookup, the neighbor table) but still
// asks something of the address.
func (f *fakeNet) touched(ip netip.Addr) {
	f.mu.Lock()
	f.lookups = append(f.lookups, ip)
	f.mu.Unlock()
}

// asked is how many times anything at all was asked of the address.
func (f *fakeNet) asked(ip netip.Addr) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, a := range f.addrs {
		if a == ip {
			n++
		}
	}
	for _, a := range f.lookups {
		if a == ip {
			n++
		}
	}
	return n
}

// MDNS, NetBIOS and IPv6Neighbors make fakeNet an Identifier. The two lookups are probes: they
// are recorded as such, so the rate test sees them.
func (f *fakeNet) MDNS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	f.sent(ip)
	return f.hosts[ip].mdns
}

func (f *fakeNet) NetBIOS(_ context.Context, ip netip.Addr, _ time.Duration) []string {
	f.sent(ip)
	return f.hosts[ip].netbios
}

func (f *fakeNet) IPv6Neighbors() map[string][]netip.Addr {
	out := map[string][]netip.Addr{}
	for _, h := range f.hosts {
		if h.mac != "" && len(h.v6) > 0 {
			out[h.mac] = append(out[h.mac], h.v6...)
		}
	}
	return out
}

// drive advances the fake clock one slot of the pace at a time, waiting for each slot's probe, so
// the times the fake network records are the slots themselves.
func drive(clk *clock.Fake, net *fakeNet, pace Pace, done <-chan struct{}) {
	step := time.Second / time.Duration(pace.Rate)
	for {
		select {
		case <-done:
			return
		default:
		}
		n := net.probes.Load()
		clk.Advance(step)
		deadline := time.Now().Add(time.Second) // each step waits for its probe, so the times recorded are the slots even on a busy machine
		for net.probes.Load() == n && time.Now().Before(deadline) {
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

type fixture struct {
	clk   *clock.Fake
	net   *fakeNet
	store *Store
	inv   *inventory.Store
	mgr   *Manager
	logs  *bytes.Buffer
	audit []string // "action object" of what the manager audited
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(bg, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	fn := newFakeNet(clk)
	store := &Store{DB: d, Clock: clk}
	logs := &bytes.Buffer{}
	mgr := &Manager{Store: store, Scanner: &Scanner{Net: fn, Clock: clk}, Clock: clk, Log: slog.New(slog.NewTextHandler(logs, nil))}
	fx := &fixture{clk: clk, net: fn, store: store, inv: inventory.New(d, clk, sealer), mgr: mgr, logs: logs}
	mgr.Inventory = fx.inv
	mgr.Audit = func(_ context.Context, action, object string, _ map[string]any) {
		fx.audit = append(fx.audit, action+" "+object)
	}
	return fx
}

// runPassive runs the next passive probe while the fake clock keeps the pace.
func (fx *fixture) runPassive(t *testing.T) {
	t.Helper()
	set, err := fx.store.GetSettings(bg)
	if err != nil {
		t.Fatal(err)
	}
	pace, _ := PaceByName(set.Pace)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.mgr.RunPassive(bg)
	}()
	drive(fx.clk, fx.net, pace, done)
}

// setSettings changes the settings from what they are.
func (fx *fixture) setSettings(t *testing.T, change func(*Settings)) Settings {
	t.Helper()
	cur, err := fx.store.GetSettings(bg)
	if err != nil {
		t.Fatal(err)
	}
	change(&cur)
	saved, err := fx.store.PutSettings(bg, cur, cur.Version, "test")
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// runScan runs the next queued scan while the fake clock keeps the pace.
func (fx *fixture) runScan(t *testing.T) {
	t.Helper()
	set, err := fx.store.GetSettings(bg)
	if err != nil {
		t.Fatal(err)
	}
	pace, _ := PaceByName(set.Pace)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fx.mgr.RunNext(bg)
	}()
	drive(fx.clk, fx.net, pace, done)
}
