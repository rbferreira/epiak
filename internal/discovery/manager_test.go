// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

func (fx *fixture) addRange(t *testing.T, name, cidr string) Range {
	t.Helper()
	r, err := fx.store.CreateRange(bg, Range{Name: name, CIDR: cidr})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Registering a range scans nothing: not at once, not while time passes.
func TestRegisteringARangeScansNothing(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/24")
	if r.ScheduleEnabled || r.IntervalS != 3600 || r.Addresses != 254 {
		t.Errorf("range %+v", r)
	}
	fx.clk.Advance(48 * time.Hour)
	fx.mgr.Tick(bg) // the schedule is off
	if fx.mgr.RunNext(bg) {
		t.Error("something was queued")
	}
	if fx.net.probes.Load() != 0 {
		t.Errorf("%d probes sent", fx.net.probes.Load())
	}
	if st := fx.mgr.Status(bg); st.Running != nil || len(st.Queue) != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestRangeRules(t *testing.T) {
	fx := newFixture(t)
	fx.addRange(t, "lab", "192.0.2.0/24")
	var fe *FieldError
	if _, err := fx.store.CreateRange(bg, Range{Name: "big", CIDR: "198.51.0.0/15"}); !errors.As(err, &fe) || fe.Code != "discovery_range_too_large" {
		t.Errorf("a /15: %v", err)
	}
	if _, err := fx.store.CreateRange(bg, Range{Name: "lab", CIDR: "198.51.100.0/24"}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}
	if _, err := fx.store.CreateRange(bg, Range{Name: "again", CIDR: "192.0.2.5/24"}); !errors.As(err, &fe) || fe.Code != "discovery_cidr_taken" {
		t.Errorf("same range: %v", err)
	}
	if _, err := fx.store.CreateRange(bg, Range{Name: "fast", CIDR: "198.51.100.0/24", IntervalS: 60}); !errors.As(err, &fe) || fe.Field != "interval_s" {
		t.Errorf("a one-minute schedule: %v", err)
	}
	if _, err := fx.store.CreateRange(bg, Range{Name: " ", CIDR: "198.51.100.0/24"}); !errors.As(err, &fe) || fe.Field != "name" {
		t.Errorf("no name: %v", err)
	}
}

func TestScanNowStoresTheFoundList(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}, names: []string{"web.example.com"}, mac: "aa:bb:cc:00:00:01"})
	fx.net.add("192.0.2.2", fakeHost{ping: true})
	if ok, err := fx.mgr.Enqueue(bg, r.ID); err != nil || !ok {
		t.Fatalf("enqueue: %v %v", ok, err)
	}
	fx.runScan(t)

	ds, err := fx.store.ListDevices(bg, ShowListed)
	if err != nil || len(ds) != 2 {
		t.Fatalf("devices %v %v", ds, err)
	}
	d := ds[0]
	if d.Address != "192.0.2.1" || d.Names[0] != "web.example.com" || d.MAC != "aa:bb:cc:00:00:01" || !slices.Equal(d.Ports, []int{22}) ||
		!d.Pingable || d.Range != "lab" || d.State != "" || d.Host != "" || !d.FirstSeen.Equal(d.LastSeen) {
		t.Errorf("device %+v", d)
	}
	if len(d.Suggestion.Checks) != 1 || d.Suggestion.Packages[0] != "linux" {
		t.Errorf("suggestion %+v", d.Suggestion)
	}
	got, _ := fx.store.GetRange(bg, r.ID)
	if got.LastScanAt == nil || got.LastScanFound == nil || *got.LastScanFound != 2 || got.LastScanError != "" {
		t.Errorf("range after the scan: %+v", got)
	}

	// A second scan refreshes: last seen moves, first seen stays, a MAC the scan cannot read is kept.
	first := d.FirstSeen
	fx.clk.Advance(time.Hour)
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22, 443}})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	d, _ = fx.store.GetDevice(bg, d.ID)
	if !d.FirstSeen.Equal(first) || !d.LastSeen.After(first) || d.MAC != "aa:bb:cc:00:00:01" || !slices.Equal(d.Ports, []int{22, 443}) {
		t.Errorf("after the second scan: %+v", d)
	}
}

// One scan runs at a time; the others wait in the queue, once each.
func TestOneScanAtATimeWithAQueue(t *testing.T) {
	fx := newFixture(t)
	a := fx.addRange(t, "a", "192.0.2.0/30")
	b := fx.addRange(t, "b", "198.51.100.0/30")
	fx.net.block = make(chan struct{})
	fx.net.add("192.0.2.1", fakeHost{ping: true})
	_, _ = fx.mgr.Enqueue(bg, a.ID)
	_, _ = fx.mgr.Enqueue(bg, b.ID)
	if ok, _ := fx.mgr.Enqueue(bg, b.ID); ok {
		t.Error("a range waiting was queued twice")
	}
	done := make(chan bool)
	go func() { done <- fx.mgr.RunNext(bg) }()
	waitFor(t, func() bool { return fx.mgr.Status(bg).Running != nil && fx.net.pings.Load() > 0 })
	st := fx.mgr.Status(bg)
	if st.Running.Name != "a" || st.Running.Total != 2 || len(st.Queue) != 1 || st.Queue[0].Name != "b" {
		t.Fatalf("status %+v", st)
	}
	if ok, _ := fx.mgr.Enqueue(bg, a.ID); ok {
		t.Error("a running range was queued")
	}
	close(fx.net.block)
	drive(fx.clk, fx.net, Normal, doneChan(done))
	if st := fx.mgr.Status(bg); st.Running != nil || len(st.Queue) != 1 {
		t.Errorf("after the first: %+v", st)
	}
}

func doneChan(c chan bool) <-chan struct{} {
	out := make(chan struct{})
	go func() { <-c; close(out) }()
	return out
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestScheduledScanFallsDueOnItsInterval(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/30")
	r.ScheduleEnabled = true
	if _, err := fx.store.UpdateRange(bg, r); err != nil {
		t.Fatal(err)
	}
	fx.clk.Advance(59 * time.Minute)
	fx.mgr.Tick(bg)
	if len(fx.mgr.Status(bg).Queue) != 0 {
		t.Fatal("queued before the hour")
	}
	fx.clk.Advance(2 * time.Minute)
	var audited []string
	fx.mgr.Audit = func(_ context.Context, action, object string, d map[string]any) {
		audited = append(audited, action+" "+object+" "+d["trigger"].(string))
	}
	fx.mgr.Tick(bg)
	if st := fx.mgr.Status(bg); len(st.Queue) != 1 || st.Queue[0].Name != "lab" {
		t.Fatalf("not queued at the hour: %+v", st)
	}
	if len(audited) != 1 || audited[0] != "discovery.scan discovery_range:lab schedule" {
		t.Errorf("audit: %v", audited)
	}
	fx.runScan(t)
	fx.mgr.Tick(bg)
	if len(fx.mgr.Status(bg).Queue) != 0 {
		t.Error("due again right after a scan")
	}
	fx.clk.Advance(61 * time.Minute)
	fx.mgr.Tick(bg)
	if len(fx.mgr.Status(bg).Queue) != 1 {
		t.Error("not due an hour after the scan")
	}
}

// A scheduled scan that falls due while the previous one of its range still runs is skipped and
// logged, once.
func TestScheduledScanOverlappingThePreviousOneIsSkipped(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/30")
	r.ScheduleEnabled = true
	r, _ = fx.store.UpdateRange(bg, r)
	fx.net.block = make(chan struct{})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	done := make(chan bool)
	go func() { done <- fx.mgr.RunNext(bg) }()
	waitFor(t, func() bool { return fx.mgr.Status(bg).Running != nil && fx.net.pings.Load() > 0 })

	fx.clk.Advance(2 * time.Hour) // due, and still running
	fx.mgr.Tick(bg)
	fx.mgr.Tick(bg)
	if st := fx.mgr.Status(bg); len(st.Queue) != 0 || st.Running == nil {
		t.Errorf("status %+v", st)
	}
	if n := strings.Count(fx.logs.String(), "skipped"); n != 1 {
		t.Errorf("%d skips logged: %s", n, fx.logs.String())
	}
	close(fx.net.block)
	drive(fx.clk, fx.net, Normal, doneChan(done))
}

func TestRemovingARangeKeepsKnownDevicesAndHosts(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		fx.net.add(ip, fakeHost{ping: true})
	}
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if len(ds) != 3 {
		t.Fatal(ds)
	}
	_ = fx.store.SetState(bg, ds[0].ID, StateKnown)
	if res := fx.store.Adopt(bg, fx.inv, []int64{ds[1].ID}); res[0].Error != "" {
		t.Fatal(res)
	}
	if err := fx.store.DeleteRange(bg, r.ID, r.Version+99); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	if err := fx.store.DeleteRange(bg, r.ID, r.Version); err != nil {
		t.Fatal(err)
	}
	left, _ := fx.store.ListDevices(bg, ShowAll)
	if len(left) != 2 || left[0].Address != "192.0.2.1" || left[1].Address != "192.0.2.2" || left[0].Range != "" {
		t.Errorf("left: %+v", left)
	}
}

func TestDevicesUnseenFor90DaysLeaveTheList(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"} {
		fx.net.add(ip, fakeHost{ping: true})
	}
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	_ = fx.store.SetState(bg, ds[0].ID, StateKnown)
	_ = fx.store.SetState(bg, ds[1].ID, StateIgnored)
	fx.store.Adopt(bg, fx.inv, []int64{ds[2].ID})

	fx.clk.Advance(89 * 24 * time.Hour)
	if n, _ := fx.store.Expire(bg); n != 0 {
		t.Errorf("%d expired at 89 days", n)
	}
	fx.clk.Advance(2 * 24 * time.Hour)
	if n, err := fx.store.Expire(bg); err != nil || n != 1 {
		t.Fatalf("expired %d, %v", n, err)
	}
	left, _ := fx.store.ListDevices(bg, ShowAll)
	if len(left) != 3 {
		t.Errorf("left %d", len(left))
	}
	if listed, _ := fx.store.ListDevices(bg, ShowListed); len(listed) != 2 {
		t.Errorf("listed %d: ignored devices are not shown", len(listed))
	}
	if ign, _ := fx.store.ListDevices(bg, ShowIgnored); len(ign) != 1 {
		t.Errorf("ignored %d", len(ign))
	}
	if err := fx.store.SetState(bg, ds[0].ID, "bogus"); err == nil {
		t.Error("a bogus state was accepted")
	}
	if err := fx.store.SetState(bg, 9999, StateKnown); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown device: %v", err)
	}
}

func TestAdoptMakesHostsWithTheSuggestedChecks(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22, 443, 3306}, names: []string{"Nas.Example.com"}})
	fx.net.add("192.0.2.2", fakeHost{ping: true, names: []string{"nas.other.example.com"}})
	fx.net.add("192.0.2.3", fakeHost{ping: true})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)

	res := fx.store.Adopt(bg, fx.inv, []int64{ds[0].ID, ds[1].ID, ds[2].ID, 9999})
	want := []Adopted{{ID: ds[0].ID, Host: "nas"}, {ID: ds[1].ID, Host: "nas-2"}, {ID: ds[2].ID, Host: "ip-192-0-2-3"}, {ID: 9999, Error: AdoptNotFound}}
	if !slices.Equal(res, want) {
		t.Fatalf("results %+v", res)
	}
	h, err := fx.inv.GetHost(bg, "nas")
	if err != nil || h.Address != "192.0.2.1" || h.HostCheck == nil || *h.HostCheck != "ping" {
		t.Fatalf("host %+v %v", h, err)
	}
	checks, _ := fx.inv.ListChecks(bg, "nas")
	var got []string
	for _, c := range checks {
		if c.Host == "nas" {
			got = append(got, c.Name+":"+c.Type+":"+c.Severity)
		}
	}
	slices.Sort(got)
	if strings.Join(got, " ") != "certificate:tls:medium https:tcp:medium mysql:tcp:medium ping:ping:critical ssh:tcp:medium" {
		t.Errorf("checks: %v", got)
	}
	d, _ := fx.store.GetDevice(bg, ds[0].ID)
	if d.Host != "nas" {
		t.Errorf("the device does not show its host: %+v", d)
	}
	if again := fx.store.Adopt(bg, fx.inv, []int64{ds[0].ID}); again[0].Error != AdoptIsHost {
		t.Errorf("again: %+v", again)
	}
	// A host that was added by hand with the address marks the device as monitored.
	if _, err := fx.inv.CreateHost(bg, inventory.Host{Name: "by-hand", Address: "192.0.2.4", Labels: map[string]string{}, DependsOn: []string{}}, true); err != nil {
		t.Fatal(err)
	}
	fx.net.add("192.0.2.4", fakeHost{ping: true})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	all, _ := fx.store.ListDevices(bg, ShowAll)
	if last := all[len(all)-1]; last.Address != "192.0.2.4" || last.Host != "by-hand" {
		t.Errorf("monitored by address: %+v", last)
	}
	// Removing the host leaves the device in the list, no longer monitored.
	if _, err := fx.inv.DeleteHost(bg, "nas", h.Version); err != nil {
		t.Fatal(err)
	}
	if d, _ := fx.store.GetDevice(bg, ds[0].ID); d.Host != "" {
		t.Errorf("after the host is gone: %+v", d)
	}
}

func TestHostName(t *testing.T) {
	for _, tc := range []struct {
		names []string
		addr  string
		want  string
	}{
		{[]string{"nas.example.com"}, "192.0.2.1", "nas"},
		{[]string{"My_Printer.lan"}, "192.0.2.2", "my_printer"},
		{[]string{"-.example.com"}, "192.0.2.3", "ip-192-0-2-3"},
		{[]string{"_gateway"}, "192.0.2.4", "gateway"},
		{nil, "192.0.2.5", "ip-192-0-2-5"},
	} {
		if got := HostName(Device{Names: tc.names, Address: tc.addr}); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.names, got, tc.want)
		}
	}
}

func TestSettings(t *testing.T) {
	fx := newFixture(t)
	s, err := fx.store.GetSettings(bg)
	if err != nil || s.Pace != "normal" || s.PortList != "short" || len(s.ExtraPorts) != 0 || s.Version != 1 {
		t.Fatalf("defaults %+v %v", s, err)
	}
	s2, err := fx.store.PutSettings(bg, Settings{Pace: "quiet", PortList: "long", ExtraPorts: []int{8888, 22, 8888}}, 1, "admin")
	if err != nil || s2.Pace != "quiet" || !slices.Equal(s2.ExtraPorts, []int{22, 8888}) || s2.Version != 2 {
		t.Fatalf("saved %+v %v", s2, err)
	}
	if _, err := fx.store.PutSettings(bg, Settings{Pace: "quiet", PortList: "long"}, 1, "admin"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale: %v", err)
	}
	for _, bad := range []Settings{
		{Pace: "warp", PortList: "short"},
		{Pace: "fast", PortList: "huge"},
		{Pace: "fast", PortList: "short", ExtraPorts: []int{0}},
		{Pace: "fast", PortList: "short", ExtraPorts: []int{70000}},
	} {
		var fe *FieldError
		if _, err := fx.store.PutSettings(bg, bad, 2, "a"); !errors.As(err, &fe) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	many := make([]int, 101)
	for i := range many {
		many[i] = i + 1
	}
	if _, err := fx.store.PutSettings(bg, Settings{Pace: "fast", PortList: "short", ExtraPorts: many}, 2, "a"); err == nil {
		t.Error("101 extra ports accepted")
	}
}

// The pace chosen in the settings is the one a scan uses.
func TestScanUsesTheChosenPaceAndPorts(t *testing.T) {
	fx := newFixture(t)
	if _, err := fx.store.PutSettings(bg, Settings{Pace: "fast", PortList: "short", ExtraPorts: []int{2222}}, 1, "a"); err != nil {
		t.Fatal(err)
	}
	r := fx.addRange(t, "lab", "192.0.2.4/31")
	fx.net.add("192.0.2.4", fakeHost{open: []int{2222}})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	if got, want := int(fx.net.probes.Load()), 2*(1+26)+2; got != want { // and the device found is asked for its two names
		t.Errorf("%d probes, want %d", got, want)
	}
	if ds, _ := fx.store.ListDevices(bg, ShowListed); len(ds) != 1 || !slices.Equal(ds[0].Ports, []int{2222}) {
		t.Errorf("devices %+v", ds)
	}
}
