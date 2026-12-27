// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package scan

import (
	"context"
	"io"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
	"github.com/rbferreira/epiak/internal/netscan/netscantest"
)

var own = []netip.Addr{netip.MustParseAddr("192.0.2.10")}

type sink struct {
	mu   sync.Mutex
	reps []agentproto.ScanReport
}

func (s *sink) Results(_ context.Context, res agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if res.Scan != nil {
		s.reps = append(s.reps, *res.Scan)
	}
	return nil
}

func (s *sink) last() agentproto.ScanReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reps[len(s.reps)-1]
}

func job(cidr string, rate int) agentproto.ScanJob {
	return agentproto.ScanJob{ID: 7, CIDR: cidr, Ports: []int{22, 80, 443}, Rate: rate, WaitMS: 1000}
}

func newRunner(clk clock.Clock, n netscan.Network, out *sink) *Runner {
	return &Runner{send: out, log: slog.New(slog.NewTextHandler(io.Discard, nil)), net: n, clock: clk, addrs: func() []netip.Addr { return own }}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		mut  func(*agentproto.ScanJob)
		own  []netip.Addr
		want string
	}{
		{"fine", func(*agentproto.ScanJob) {}, own, ""},
		{"not a range", func(j *agentproto.ScanJob) { j.CIDR = "example.com" }, own, errInvalid},
		{"ipv6", func(j *agentproto.ScanJob) { j.CIDR = "2001:db8::/64" }, own, errInvalid},
		{"larger than a /16", func(j *agentproto.ScanJob) { j.CIDR = "192.0.0.0/15" }, own, errInvalid},
		{"rate over the cap", func(j *agentproto.ScanJob) { j.Rate = agentproto.ScanMaxRate + 1 }, own, errInvalid},
		{"no rate", func(j *agentproto.ScanJob) { j.Rate = 0 }, own, errInvalid},
		{"wait over the cap", func(j *agentproto.ScanJob) { j.WaitMS = 6000 }, own, errInvalid},
		{"too many ports", func(j *agentproto.ScanJob) { j.Ports = make([]int, agentproto.ScanMaxPorts+1) }, own, errInvalid},
		{"a port out of range", func(j *agentproto.ScanJob) { j.Ports = []int{0} }, own, errInvalid},
		{"an exclusion it cannot read", func(j *agentproto.ScanJob) { j.Exclude = []string{"192.0.2.7", "web1"} }, own, errInvalid},
		{"an exclusion in IPv6", func(j *agentproto.ScanJob) { j.Exclude = []string{"2001:db8::1"} }, own, errInvalid},
		{"too many exclusions", func(j *agentproto.ScanJob) { j.Exclude = make([]string, agentproto.ScanMaxExclude+1) }, own, errInvalid},
		{"exclusions that read", func(j *agentproto.ScanJob) {
			j.Exclude = []string{"192.0.2.7", "192.0.2.10-192.0.2.20", "192.0.2.64/28"}
		}, own, ""},
		{"a segment the host is not in", func(j *agentproto.ScanJob) { j.CIDR = "198.51.100.0/24" }, own, errOutside},
		{"a host with no address", func(*agentproto.ScanJob) {}, nil, errOutside},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j := job("192.0.2.0/24", 50)
			tc.mut(&j)
			_, err := Validate(j, tc.own)
			if got := errText(err); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The rate never exceeds the pace the server sent, measured against a fake network: the agent's own
// pacing, not the server's, is what keeps a segment calm.
func TestAgentScanNeverExceedsTheServersPace(t *testing.T) {
	for _, pace := range []netscan.Pace{netscan.Quiet, netscan.Normal, netscan.Fast} {
		t.Run(pace.Name, func(t *testing.T) {
			clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
			fn := netscantest.New(clk)
			fn.Add("192.0.2.1", netscantest.Host{Ping: true, Open: []int{22}, MAC: "aa:bb:cc:00:00:01", Names: []string{"gw.example.com"}})
			out := &sink{}
			j := job("192.0.2.0/28", pace.Rate)
			j.WaitMS = int(pace.Wait / time.Millisecond)
			done := make(chan struct{})
			go func() { defer close(done); newRunner(clk, fn, out).Run(context.Background(), j) }()
			netscantest.Drive(clk, fn, pace, done)
			if got := fn.MaxPerSecond(); got > pace.Rate {
				t.Fatalf("%d probes within one second, over the pace's %d", got, pace.Rate)
			}
			rep := out.last()
			if rep.State != agentproto.ScanDone || rep.ID != 7 || rep.Done != 14 || rep.Total != 14 {
				t.Fatalf("report %+v", rep)
			}
			if len(rep.Devices) != 1 || rep.Devices[0].Address != "192.0.2.1" || rep.Devices[0].MAC != "aa:bb:cc:00:00:01" ||
				!slices.Equal(rep.Devices[0].Ports, []int{22}) || !rep.Devices[0].Pingable {
				t.Errorf("devices %+v", rep.Devices)
			}
		})
	}
}

// Story 2.1, on the agent: nothing at all is asked of an excluded address, and the report counts only
// what was probed.
func TestAgentScanLeavesExcludedAddressesAlone(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	fn := netscantest.New(clk)
	for _, ip := range []string{"192.0.2.1", "192.0.2.3", "192.0.2.5"} {
		fn.Add(ip, netscantest.Host{Ping: true, Open: []int{22}, MAC: "aa:bb:cc:00:00:01", Names: []string{"x.example.com"}, MDNS: []string{"x"}, NetBIOS: []string{"X"}})
	}
	out := &sink{}
	j := job("192.0.2.0/28", netscan.Fast.Rate) // .1 to .14
	j.Exclude = []string{"192.0.2.3", "192.0.2.5-192.0.2.6"}
	done := make(chan struct{})
	go func() { defer close(done); newRunner(clk, fn, out).Run(context.Background(), j) }()
	netscantest.Drive(clk, fn, netscan.Fast, done)
	for _, ip := range []string{"192.0.2.3", "192.0.2.5", "192.0.2.6"} {
		if n := fn.Asked(netip.MustParseAddr(ip)); n != 0 {
			t.Errorf("%s was asked %d times", ip, n)
		}
	}
	if fn.Asked(netip.MustParseAddr("192.0.2.1")) == 0 {
		t.Error("the address that is not excluded was not scanned")
	}
	rep := out.last()
	if rep.State != agentproto.ScanDone || rep.Total != 11 || rep.Done != 11 || len(rep.Devices) != 1 || rep.Devices[0].Address != "192.0.2.1" {
		t.Fatalf("report %+v", rep)
	}
}

func TestAgentRefusesWithoutProbing(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	fn := netscantest.New(clk)
	out := &sink{}
	newRunner(clk, fn, out).Run(context.Background(), job("198.51.100.0/24", 50)) // not the host's segment
	if rep := out.last(); rep.State != agentproto.ScanRefused || rep.Error != errOutside {
		t.Fatalf("report %+v", rep)
	}
	if fn.Probes() != 0 {
		t.Fatalf("%d probes sent for a refused scan", fn.Probes())
	}
}

func TestOneScanAtATime(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	r := newRunner(clk, netscantest.New(clk), &sink{})
	r.busy.Store(true)
	out := r.send.(*sink)
	r.Run(context.Background(), job("192.0.2.0/24", 50))
	if rep := out.last(); rep.State != agentproto.ScanRefused || rep.Error != errBusy {
		t.Fatalf("report %+v", rep)
	}
}

func TestDevicesInAReportAreCapped(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	fn := netscantest.New(clk)
	out := &sink{}
	r := newRunner(clk, fn, out)
	// Every address of a /20 answers, which is more devices than one report may carry.
	for _, a := range netscan.Addresses(netip.MustParsePrefix("192.0.0.0/20")) {
		fn.Hosts[a] = netscantest.Host{Ping: true}
	}
	j := job("192.0.0.0/20", agentproto.ScanMaxRate)
	j.Ports = nil
	r.addrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.0.10")} }
	done := make(chan struct{})
	go func() { defer close(done); r.Run(context.Background(), j) }()
	netscantest.Drive(clk, fn, netscan.Pace{Rate: agentproto.ScanMaxRate}, done)
	if rep := out.last(); rep.State != agentproto.ScanDone || len(rep.Devices) != agentproto.ScanMaxDevices {
		t.Fatalf("state %s with %d devices", rep.State, len(rep.Devices))
	}
}

// The server cancels a scan when the list of addresses never scanned changes while it runs: the scan
// ends at once, reports nothing for it, and the agent is free for the job the server gives next. A
// cancel for another scan changes nothing.
func TestTheServerCanCancelTheScanThatRuns(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	fn := netscantest.New(clk)
	out := &sink{}
	r := newRunner(clk, fn, out)
	done := make(chan struct{})
	go func() { defer close(done); r.Run(context.Background(), job("192.0.2.0/28", netscan.Fast.Rate)) }() // the clock is not driven: it waits for its first turns
	for i := 0; ; i++ {
		out.mu.Lock()
		n := len(out.reps)
		out.mu.Unlock()
		if n > 0 {
			break
		}
		if i > 2000 {
			t.Fatal("the scan did not start")
		}
		time.Sleep(time.Millisecond)
	}
	r.Cancel(99) // not the scan that runs
	select {
	case <-done:
		t.Fatal("the scan of another id was cancelled")
	case <-time.After(20 * time.Millisecond):
	}
	r.Cancel(7)
	if r.busy.Load() {
		t.Error("Cancel returned before the scan ended")
	}
	<-done // Run returns just after it frees the agent, which is what Cancel waits for
	if rep := out.last(); rep.State != agentproto.ScanRunning {
		t.Errorf("a cancelled scan reported %+v", rep)
	}
}
