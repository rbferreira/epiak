// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
)

func TestParseCIDR(t *testing.T) {
	for _, tc := range []struct {
		in, want, code string
	}{
		{"192.0.2.0/24", "192.0.2.0/24", ""},
		{"192.0.2.77/24", "192.0.2.0/24", ""},
		{"198.51.0.0/16", "198.51.0.0/16", ""},
		{"192.0.2.9", "192.0.2.9/32", ""},
		{"  203.0.113.0/28 ", "203.0.113.0/28", ""},
		{"198.51.0.0/15", "", "discovery_range_too_large"},
		{"10.0.0.0/8", "", "discovery_range_too_large"},
		{"0.0.0.0/0", "", "discovery_range_too_large"},
		{"2001:db8::/64", "", "discovery_ipv4_only"},
		{"nonsense", "", "discovery_invalid_cidr"},
		{"192.0.2.0/33", "", "discovery_invalid_cidr"},
		{"", "", "discovery_invalid_cidr"},
	} {
		p, err := ParseCIDR(tc.in)
		var fe *FieldError
		switch {
		case tc.code == "" && err != nil:
			t.Errorf("%q: %v", tc.in, err)
		case tc.code == "" && p.String() != tc.want:
			t.Errorf("%q = %s, want %s", tc.in, p, tc.want)
		case tc.code != "" && (!errors.As(err, &fe) || fe.Code != tc.code || fe.Field != "cidr"):
			t.Errorf("%q: error %v, want code %s", tc.in, err, tc.code)
		}
	}
}

func TestAddresses(t *testing.T) {
	for _, tc := range []struct {
		cidr        string
		n           int
		first, last string
	}{
		{"192.0.2.0/24", 254, "192.0.2.1", "192.0.2.254"},
		{"192.0.2.0/30", 2, "192.0.2.1", "192.0.2.2"},
		{"192.0.2.4/31", 2, "192.0.2.4", "192.0.2.5"},
		{"192.0.2.9/32", 1, "192.0.2.9", "192.0.2.9"},
		{"198.51.0.0/16", 65534, "198.51.0.1", "198.51.255.254"},
		{"255.255.255.254/31", 2, "255.255.255.254", "255.255.255.255"},
	} {
		p, err := ParseCIDR(tc.cidr)
		if err != nil {
			t.Fatal(err)
		}
		got := Addresses(p)
		if len(got) != tc.n || Count(p) != tc.n || got[0].String() != tc.first || got[len(got)-1].String() != tc.last {
			t.Errorf("%s: %d addresses (count %d) from %s to %s", tc.cidr, len(got), Count(p), got[0], got[len(got)-1])
		}
	}
}

// The estimate reproduces the table of ADR-0018 for a /24.
func TestEstimateMatchesTheADR(t *testing.T) {
	for _, tc := range []struct {
		pace  Pace
		ports int
		want  time.Duration
	}{
		{Quiet, 25, 331 * time.Second},   // 254 x 26 / 20, about 6 minutes
		{Quiet, 100, 1283 * time.Second}, // 254 x 101 / 20 = 1283 s, about 21
		{Normal, 25, 133 * time.Second},  // about 2
		{Normal, 100, 513 * time.Second}, // about 9
		{Fast, 25, 67 * time.Second},     // about 1
		{Fast, 100, 257 * time.Second},   // about 4 to 5
	} {
		got := Estimate(254, tc.ports, tc.pace)
		if diff := got - tc.want; diff < -2*time.Second || diff > 2*time.Second {
			t.Errorf("%s, %d ports: %s, want about %s", tc.pace.Name, tc.ports, got, tc.want)
		}
	}
}

func TestPortLists(t *testing.T) {
	if got := len(ShortPorts()); got != 25 {
		t.Errorf("short list has %d ports", got)
	}
	long := LongPorts()
	if len(long) != 100 || !sort.IntsAreSorted(long) {
		t.Fatalf("long list has %d ports, sorted %v", len(long), sort.IntsAreSorted(long))
	}
	for i := 1; i < len(long); i++ {
		if long[i] == long[i-1] {
			t.Errorf("port %d twice", long[i])
		}
	}
	for _, p := range ShortPorts() {
		if !slices.Contains(long, p) {
			t.Errorf("the long list lacks short port %d", p)
		}
	}
	if got := PortList(ListShort, []int{2222, 22, 80}); len(got) != 26 || !slices.Contains(got, 2222) {
		t.Errorf("extra ports: %v", got)
	}
	if got := PortList(ListLong, []int{2222}); len(got) != 101 {
		t.Errorf("long with an extra port: %d", len(got))
	}
}

func TestSuggest(t *testing.T) {
	s := Suggest([]int{443, 22, 9999, 8006}, TypeServer, OSLinux)
	var names []string
	for _, c := range s.Checks {
		names = append(names, c.Type+":"+c.Name)
	}
	if strings.Join(names, " ") != "tcp:ssh tcp:https tls:certificate tcp:proxmox" {
		t.Errorf("checks: %v", names)
	}
	if strings.Join(s.Packages, " ") != "linux proxmox" {
		t.Errorf("packages: %v", s.Packages)
	}
	if s := Suggest(nil, TypeUnknown, ""); s.Checks == nil || s.Packages == nil || len(s.Checks) != 0 {
		t.Errorf("none: %+v", s)
	}
}

// The rate of probes never exceeds the pace's, measured against a fake network: any rate+1
// consecutive probes are at least one second apart, however many workers there are.
func TestScanRateNeverExceedsThePace(t *testing.T) {
	for _, pace := range []Pace{Quiet, Normal, Fast} {
		t.Run(pace.Name, func(t *testing.T) {
			clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
			fn := newFakeNet(clk)
			fn.add("192.0.2.1", fakeHost{ping: true, open: []int{22}})
			fn.add("192.0.2.3", fakeHost{open: []int{80, 443}})
			p, _ := ParseCIDR("192.0.2.0/29") // six addresses
			sc := &Scanner{Net: fn, Clock: clk}
			done := make(chan struct{})
			var found []Found
			go func() {
				defer close(done)
				found, _ = sc.Scan(bg, Addresses(p), ShortPorts(), pace, nil)
			}()
			drive(clk, fn, pace, done)

			// Every address: an echo and a connect per port; each of the two devices found is also asked
			// for its names twice (mDNS, NetBIOS), and those lookups take slots too.
			want := 6*(1+25) + 2*2
			if int(fn.probes.Load()) != want {
				t.Fatalf("%d probes, want %d", fn.probes.Load(), want)
			}
			fn.mu.Lock()
			times := slices.Clone(fn.times)
			fn.mu.Unlock()
			slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
			for i := 0; i+pace.Rate < len(times); i++ {
				if span := times[i+pace.Rate].Sub(times[i]); span < time.Second {
					t.Fatalf("%d probes within %s at probe %d, over %d a second", pace.Rate+1, span, i, pace.Rate)
				}
			}
			if len(found) != 2 {
				t.Errorf("found %d devices", len(found))
			}
		})
	}
}

func TestScanFindsDevicesByTCPWhenICMPIsNotAllowed(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	fn := newFakeNet(clk)
	fn.noICMP = true
	fn.add("192.0.2.1", fakeHost{ping: true, open: []int{22, 443}, names: []string{"nas.example.com"}, mac: "aa:bb:cc:00:00:01"})
	fn.add("192.0.2.2", fakeHost{refuse: true}) // answers every connection with a refusal
	fn.add("192.0.2.4", fakeHost{ping: true})   // only the echo, which cannot be sent here
	p, _ := ParseCIDR("192.0.2.0/29")
	done := make(chan struct{})
	var found []Found
	go func() {
		defer close(done)
		found, _ = (&Scanner{Net: fn, Clock: clk}).Scan(bg, Addresses(p), ShortPorts(), Fast, nil)
	}()
	drive(clk, fn, Fast, done)
	if len(found) != 2 {
		t.Fatalf("found %+v", found)
	}
	a := found[0]
	if a.Address.String() != "192.0.2.1" || a.Pingable || !slices.Equal(a.Ports, []int{22, 443}) || a.MAC != "aa:bb:cc:00:00:01" || a.Names[0] != "nas.example.com" {
		t.Errorf("first device %+v", a)
	}
	if b := found[1]; b.Address.String() != "192.0.2.2" || len(b.Ports) != 0 {
		t.Errorf("second device %+v", b)
	}
}

func TestParseARP(t *testing.T) {
	const table = `IP address       HW type     Flags       HW address            Mask     Device
192.0.2.1        0x1         0x2         AA:BB:CC:00:00:01     *        eth0
192.0.2.2        0x1         0x0         00:00:00:00:00:00     *        eth0
192.0.2.3        0x1         0x2         00:00:00:00:00:00     *        eth0
192.0.2.4        0x1         0x6         aa:bb:cc:00:00:04     *        eth0
garbage
`
	got := ParseARP(strings.NewReader(table))
	if len(got) != 2 || got[netip.MustParseAddr("192.0.2.1")] != "aa:bb:cc:00:00:01" || got[netip.MustParseAddr("192.0.2.4")] != "aa:bb:cc:00:00:04" {
		t.Errorf("table: %v", got)
	}
}

// The real connect, on the loopback only: an open port, a closed one.
func TestRealConnectOnLoopback(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback:", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	lo := netip.MustParseAddr("127.0.0.1")
	n := RealNetwork{}
	if got := n.Connect(bg, lo, port, time.Second); got != Open {
		t.Errorf("open port: %v", got)
	}
	_ = l.Close()
	if got := n.Connect(bg, lo, port, time.Second); got != Refused {
		t.Errorf("closed port: %v", got)
	}
}
