// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 077 (US5): the guesses read the host's name and Ubiquiti's model words, put a network kind's
// firmware before its maker, and see the range's first address answering DNS as its router.
func TestGuessReadsHostNamesAndNetworkKinds(t *testing.T) {
	for _, c := range []struct {
		name, vendor string
		ports        []int
		names        []string
		typ, os      string
	}{
		{"host name says access point", "Ubiquiti Inc", []int{22}, []string{"ap-lobby"}, TypeAccessPoint, OSEmbedded},
		{"ubiquiti model word", "Cisco-Linksys, LLC", []int{22, 80, 443}, []string{"uap-pro"}, TypeAccessPoint, OSEmbedded},
		{"ubiquiti gateway", "", []int{22, 53, 80, 443, 8080, 8443, 9443}, []string{"ucg-max", "unifi.example.com"}, TypeRouter, OSEmbedded},
		{"ubiquiti switch", "", []int{22}, []string{"usw-lite-8"}, TypeSwitch, OSEmbedded},
		{"apple access point is firmware", "Apple, Inc.", []int{22}, []string{"ap-airport.example.com"}, TypeAccessPoint, OSEmbedded},
		{"mac stays a mac", "Apple, Inc.", []int{22}, []string{"mbp.example.com"}, TypeWorkstation, OSMacOS},
	} {
		t.Run(c.name, func(t *testing.T) {
			typ, osName := GuessType(c.ports, c.vendor, c.names)
			if typ != c.typ || osName != c.os {
				t.Errorf("%s / %s, want %s / %s", typ, osName, c.typ, c.os)
			}
		})
	}
	for _, c := range []struct {
		addr, cidr string
		ports      []int
		want       bool
	}{
		{"10.100.0.1", "10.100.0.0/23", []int{22, 53, 80}, true},
		{"10.100.0.99", "10.100.0.0/23", []int{22, 53}, false},      // a DNS server elsewhere: a Pi-hole
		{"10.100.0.1", "10.100.0.0/23", []int{22, 80}, false},       // no DNS
		{"10.100.0.1", "", []int{53}, false},                        // no range
		{"10.100.0.1", "10.100.0.0/23", []int{22, 53, 5432}, false}, // a server that also runs DNS
	} {
		if got := GatewayLike(c.addr, c.cidr, c.ports); got != c.want {
			t.Errorf("GatewayLike(%s, %s, %v) = %v", c.addr, c.cidr, c.ports, got)
		}
	}
}

// Spec 077 (US5.6): a package is offered by the guess, never by port 22 alone.
func TestPackagesFollowTheGuess(t *testing.T) {
	for _, c := range []struct {
		name    string
		ports   []int
		typ, os string
		want    string
	}{
		{"linux server", []int{22, 9100}, TypeServer, OSLinux, "linux"},
		{"proxmox node", []int{22, 8006}, TypeServer, OSLinux, "linux proxmox"},
		{"mac with ssh", []int{22}, TypeWorkstation, OSMacOS, ""},
		{"windows with ssh", []int{22, 139, 445, 3389}, TypeWorkstation, OSWindows, "windows"},
		{"switch with ssh", []int{22}, TypeSwitch, OSEmbedded, ""},
		{"access point with ssh", []int{22, 80, 443}, TypeAccessPoint, OSEmbedded, ""},
	} {
		if got := strings.Join(Suggest(c.ports, c.typ, c.os).Packages, " "); got != c.want {
			t.Errorf("%s: packages %q, want %q", c.name, got, c.want)
		}
	}
}

// Spec 077 (US4): clear-text remote access is exposed anywhere; SMB only where nobody expects it.
func TestExposedServices(t *testing.T) {
	for _, c := range []struct {
		ports []int
		typ   string
		want  string
	}{
		{[]int{21, 22, 23, 25, 80, 445}, TypeServer, "ftp telnet smb"},
		{[]int{22, 139, 445, 3389}, TypeWorkstation, ""},
		{[]int{445, 5000}, TypeNAS, ""},
		{[]int{23, 2323}, TypeIoT, "telnet"},
		{[]int{512, 513, 514}, TypeServer, "rexec rlogin rsh"},
		{nil, TypeUnknown, ""},
	} {
		got := Exposed(c.ports, c.typ)
		if got == nil || strings.Join(got, " ") != c.want {
			t.Errorf("Exposed(%v, %s) = %v, want %q", c.ports, c.typ, got, c.want)
		}
	}
}

// Spec 077 (US5.7): a device that changed address is one row with its old address; two addresses of
// one machine at once stay two rows that name each other; a host's row is never folded away.
func TestFoldMakesOneRowOfOneDevice(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 11, 20, h, 0, 0, 0, time.UTC) }
	dev := func(id int64, addr, mac string, first, last int, host string) Device {
		return Device{ID: id, Address: addr, MAC: mac, FirstSeen: at(first), LastSeen: at(last), Host: host, Previous: []Previous{}, SameMAC: []string{}}
	}
	out := Fold([]Device{
		dev(1, "10.0.0.86", "02:7d", 1, 5, ""),  // the watch, before
		dev(2, "10.0.0.87", "02:7d", 6, 9, ""),  // the watch, after
		dev(3, "10.0.0.1", "1e:6a", 1, 9, "gw"), // the gateway
		dev(4, "10.0.0.5", "1e:6a", 1, 9, ""),   // its second address, at the same time
		dev(5, "10.0.0.20", "aa:bb", 1, 2, "old"),
		dev(6, "10.0.0.21", "aa:bb", 3, 9, ""), // moved, but a host was made at the old address
		dev(7, "10.0.0.30", "", 1, 2, ""),
		dev(8, "10.0.0.31", "", 3, 9, ""),       // no MAC: nothing to tell them apart by
		dev(9, "10.0.0.40", "cc:dd", 1, 2, ""),  // a NAS's old address...
		dev(10, "10.0.0.41", "cc:dd", 1, 9, ""), // ...beside its second port, on all along
		dev(11, "10.0.0.42", "cc:dd", 5, 9, ""), // ...and the address the first one moved to
	})
	byID := map[int64]Device{}
	for _, d := range out {
		byID[d.ID] = d
	}
	if len(out) != 9 {
		t.Fatalf("%d rows, want 9: %+v", len(out), out)
	}
	if _, ok := byID[9]; ok || len(byID[11].Previous) != 1 || byID[11].Previous[0].Address != "10.0.0.40" {
		t.Errorf("a row that ended goes into the first one after it, not only its neighbour: %+v", out)
	}
	if !slices.Equal(byID[10].SameMAC, []string{"10.0.0.42"}) || !slices.Equal(byID[11].SameMAC, []string{"10.0.0.41"}) {
		t.Errorf("same MAC lists the addresses alive at the same time: %v / %v", byID[10].SameMAC, byID[11].SameMAC)
	}
	if len(byID[5].SameMAC) != 0 || len(byID[6].SameMAC) != 0 {
		t.Errorf("a host's row that ended is not alive beside the new one: %v / %v", byID[5].SameMAC, byID[6].SameMAC)
	}
	if _, ok := byID[1]; ok {
		t.Errorf("the watch's old row is still listed")
	}
	if p := byID[2].Previous; len(p) != 1 || p[0].Address != "10.0.0.86" || !p[0].LastSeen.Equal(at(5)) {
		t.Errorf("previous of the watch: %+v", p)
	}
	if !slices.Equal(byID[3].SameMAC, []string{"10.0.0.5"}) || !slices.Equal(byID[4].SameMAC, []string{"10.0.0.1"}) {
		t.Errorf("same MAC: %v / %v", byID[3].SameMAC, byID[4].SameMAC)
	}
	if _, ok := byID[5]; !ok || len(byID[6].Previous) != 0 {
		t.Errorf("a host's row was folded: %+v", out)
	}
}

// Spec 077 (US5.1): a device a host monitors is never new, and the host's name feeds the guess.
func TestAMonitoredDeviceIsNotNew(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.2", fakeHost{ping: true, mac: iana, open: []int{22}})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || !ds[0].New || ds[0].Type != TypeServer {
		t.Fatalf("before a host: %+v", ds)
	}
	if _, err := fx.inv.CreateHost(bg, inventory.Host{Name: "ap-hall", Address: "192.0.2.2", Labels: map[string]string{}, DependsOn: []string{}}, false); err != nil {
		t.Fatal(err)
	}
	ds, _ = fx.store.ListDevices(bg, ShowAll)
	if ds[0].Host != "ap-hall" || ds[0].New || ds[0].Type != TypeAccessPoint || len(ds[0].Suggestion.Packages) != 0 {
		t.Errorf("with a host: %+v", ds[0])
	}
}

// Spec 077 (US5.7): a decision on a device that moved is a decision on its old row too, so a scan
// that sees the old address again does not bring it back undecided; the timeline keeps both rows.
func TestADecisionFollowsTheFold(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.3", fakeHost{ping: true, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	delete(fx.net.hosts, netip.MustParseAddr("192.0.2.3"))
	fx.clk.Advance(time.Hour)
	fx.net.add("192.0.2.4", fakeHost{ping: true, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 1 || ds[0].Address != "192.0.2.4" || len(ds[0].Previous) != 1 || ds[0].Previous[0].Address != "192.0.2.3" {
		t.Fatalf("one device, its old address under previous: %+v", ds)
	}
	if err := fx.store.SetState(bg, ds[0].ID, StateIgnored); err != nil {
		t.Fatal(err)
	}
	rows, _ := fx.store.listDevices(bg, ShowAll, false)
	if len(rows) != 2 || rows[0].State != StateIgnored || rows[1].State != StateIgnored {
		t.Errorf("both rows ignored: %+v", rows)
	}
	if nd, _ := fx.store.NewDevices(bg, time.Time{}); len(nd) != 1 {
		t.Errorf("the timeline keeps the row that was new: %d", len(nd))
	}
}
