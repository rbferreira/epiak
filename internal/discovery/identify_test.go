// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// iana is in the range RFC 7042 reserves for documentation (00-00-5E-00-53-xx), whose first three
// bytes the fake registry assigns to a vendor.
const iana = "00:00:5e:00:53:01"

const fakeRegistry = `Registry,Assignment,Organization Name,Organization Address
MA-L,00005E,"ICANN, IANA Department",12025 Waterfront Drive Los Angeles US 90292
MA-L,0050C2,Example Vendor Ltd,Nowhere Street
`

// ieee is a transport that stands for the IEEE and counts what is asked of it.
type ieee struct {
	calls  atomic.Int64
	status int
	body   string
}

func (i *ieee) RoundTrip(*http.Request) (*http.Response, error) {
	i.calls.Add(1)
	status := i.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(i.body)), Header: http.Header{}}, nil
}

func (fx *fixture) updater(t *testing.T, tr *ieee) *OUIUpdater {
	t.Helper()
	u := &OUIUpdater{Store: fx.store, Client: &http.Client{Transport: tr}, URL: "https://ieee.example.test/oui.csv", Dir: t.TempDir(), Clock: fx.clk, Log: fx.mgr.Log}
	fx.mgr.OUI = u
	return u
}

func TestParseOUI(t *testing.T) {
	o, err := ParseOUI(strings.NewReader(fakeRegistry))
	if err != nil || o.Len() != 2 {
		t.Fatalf("%v %d", err, o.Len())
	}
	for mac, want := range map[string]string{
		iana:                 "ICANN, IANA Department",
		"00:50:c2:12:34:56":  "Example Vendor Ltd",
		"00:50:C2:12:34:56":  "Example Vendor Ltd",
		"02:00:5e:00:53:01":  "", // locally administered: a randomized address has no vendor
		"aa:bb:cc:00:00:01":  "",
		"not a mac":          "",
		"":                   "",
		"00:00:5e:00:53:01:": "",
	} {
		if got := o.Lookup(mac); got != want {
			t.Errorf("%q: %q, want %q", mac, got, want)
		}
	}
	var none *OUI
	if none.Lookup(iana) != "" || none.Len() != 0 {
		t.Error("a nil table knows something")
	}
	for _, bad := range []string{"", "<html>not found</html>", "Registry,Assignment,Organization Name\n"} {
		if _, err := ParseOUI(strings.NewReader(bad)); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

// ADR-0018: with the setting off (the default), Epiak makes no request to the IEEE.
func TestOUIOffMakesNoRequestToTheIEEE(t *testing.T) {
	fx := newFixture(t)
	tr := &ieee{body: fakeRegistry}
	u := fx.updater(t, tr)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	u.Refresh(bg)
	fx.mgr.Tick(bg)
	fx.clk.Advance(90 * 24 * time.Hour)
	u.Refresh(bg)
	if tr.calls.Load() != 0 {
		t.Fatalf("%d requests with the setting off", tr.calls.Load())
	}
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if len(ds) != 1 || ds[0].MAC != iana || ds[0].Vendor != "" || ds[0].VendorSource != "" {
		t.Errorf("the device: %+v", ds)
	}
	if _, err := os.Stat(filepath.Join(u.Dir, OUIFile)); err == nil {
		t.Error("a file was written")
	}
}

func TestOUIOnDownloadsKeepsAMonthAndUnloadsWhenSwitchedOff(t *testing.T) {
	fx := newFixture(t)
	tr := &ieee{body: fakeRegistry}
	u := fx.updater(t, tr)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)

	fx.setSettings(t, func(s *Settings) { s.OUIEnabled = true })
	u.Refresh(bg)
	if tr.calls.Load() != 1 {
		t.Fatalf("%d requests", tr.calls.Load())
	}
	if _, err := os.Stat(filepath.Join(u.Dir, OUIFile)); err != nil {
		t.Errorf("no file in the data directory: %v", err)
	}
	set, _ := fx.store.GetSettings(bg)
	if set.OUIEntries != 2 || set.OUIUpdatedAt == nil || set.OUIError != "" {
		t.Errorf("status %+v", set)
	}
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if ds[0].Vendor != "ICANN, IANA Department" || ds[0].VendorSource != "ieee" {
		t.Errorf("the vendor: %+v", ds[0])
	}

	u.Refresh(bg) // a month is not over
	fx.clk.Advance(29 * 24 * time.Hour)
	u.Refresh(bg)
	if tr.calls.Load() != 1 {
		t.Errorf("%d requests inside the month", tr.calls.Load())
	}
	fx.clk.Advance(2 * 24 * time.Hour)
	u.Refresh(bg)
	if tr.calls.Load() != 2 {
		t.Errorf("%d requests after the month", tr.calls.Load())
	}

	// A restart: the table is read from the file, not downloaded again.
	fx.store.SetOUI(nil)
	u.Refresh(bg)
	if tr.calls.Load() != 2 || fx.store.OUITable().Len() != 2 {
		t.Errorf("after a restart: %d requests, %d vendors", tr.calls.Load(), fx.store.OUITable().Len())
	}

	fx.setSettings(t, func(s *Settings) { s.OUIEnabled = false })
	u.Refresh(bg)
	if fx.store.OUITable() != nil {
		t.Error("the table stays loaded with the setting off")
	}
	if ds, _ := fx.store.ListDevices(bg, ShowListed); ds[0].Vendor != "" {
		t.Errorf("vendor with the setting off: %+v", ds[0])
	}
	fx.clk.Advance(90 * 24 * time.Hour)
	u.Refresh(bg)
	if tr.calls.Load() != 2 {
		t.Errorf("%d requests with the setting off", tr.calls.Load())
	}
}

// A failed download is logged and shown, never fatal; the old table keeps serving; a retry waits.
func TestOUIDownloadFailureIsShownAndNeverFatal(t *testing.T) {
	fx := newFixture(t)
	tr := &ieee{status: http.StatusServiceUnavailable}
	u := fx.updater(t, tr)
	fx.setSettings(t, func(s *Settings) { s.OUIEnabled = true })
	u.Refresh(bg)
	set, _ := fx.store.GetSettings(bg)
	if tr.calls.Load() != 1 || set.OUIError == "" || set.OUIErrorAt == nil || set.OUIUpdatedAt != nil {
		t.Fatalf("calls %d, status %+v", tr.calls.Load(), set)
	}
	if !strings.Contains(fx.logs.String(), "download failed") {
		t.Errorf("not logged: %s", fx.logs.String())
	}
	u.Refresh(bg) // too soon to try again
	if tr.calls.Load() != 1 {
		t.Errorf("%d requests inside the retry wait", tr.calls.Load())
	}
	fx.clk.Advance(7 * time.Hour)
	tr.status, tr.body = http.StatusOK, "<html>an error page</html>"
	u.Refresh(bg)
	set, _ = fx.store.GetSettings(bg)
	if tr.calls.Load() != 2 || set.OUIError == "" || fx.store.OUITable() != nil {
		t.Errorf("a page that is not the registry: %d requests, %+v", tr.calls.Load(), set)
	}
	fx.clk.Advance(7 * time.Hour)
	tr.body = fakeRegistry
	u.Refresh(bg)
	set, _ = fx.store.GetSettings(bg)
	if set.OUIError != "" || set.OUIEntries != 2 || fx.store.OUITable().Len() != 2 {
		t.Errorf("recovered: %+v", set)
	}
	// A failure after a good download leaves the table in place.
	fx.clk.Advance(31 * 24 * time.Hour)
	tr.status = http.StatusBadGateway
	u.Refresh(bg)
	set, _ = fx.store.GetSettings(bg)
	if set.OUIError == "" || fx.store.OUITable().Len() != 2 || set.OUIEntries != 2 {
		t.Errorf("a failed refresh: %+v", set)
	}
}

// What a person wrote on a device wins and survives the next scans.
func TestEditedVendorNameAndTypeSurviveAScan(t *testing.T) {
	fx := newFixture(t)
	u := fx.updater(t, &ieee{body: fakeRegistry})
	fx.setSettings(t, func(s *Settings) { s.OUIEnabled = true })
	u.Refresh(bg)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}, names: []string{"box.example.com"}, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	d := ds[0]
	if d.Vendor != "ICANN, IANA Department" || d.Type != TypeServer || d.Name != "box.example.com" || len(d.Edited) != 0 {
		t.Fatalf("before: %+v", d)
	}

	vendor, name, typ := "Acme Networks", "Core router", TypeRouter
	fields, err := fx.store.Edit(bg, d.ID, DeviceEdit{Vendor: &vendor, Name: &name, Type: &typ})
	if err != nil || !slices.Equal(fields, []string{"vendor", "name", "type"}) {
		t.Fatalf("edit: %v %v", fields, err)
	}
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22, 443}, names: []string{"renamed.example.com"}, mdns: []string{"x.local"}, mac: iana})
	for range 2 {
		_, _ = fx.mgr.Enqueue(bg, r.ID)
		fx.runScan(t)
	}
	got, _ := fx.store.GetDevice(bg, d.ID)
	if got.Vendor != vendor || got.VendorSource != "edited" || got.Name != name || got.Type != typ || !slices.Equal(got.Edited, []string{"name", "vendor", "type"}) {
		t.Errorf("after two scans: %+v", got)
	}
	if !slices.Equal(got.Names, []string{"renamed.example.com", "x.local"}) || !slices.Equal(got.Ports, []int{22, 443}) {
		t.Errorf("what scans find still updates: %+v", got)
	}
	if HostName(got) != "core-router" {
		t.Errorf("the host takes the edited name: %s", HostName(got))
	}

	// Clearing an edit gives the field back to the registry and the guesses; the guess reads the
	// name a person wrote (spec 077), so "Core router" is a router.
	empty := ""
	if fields, err := fx.store.Edit(bg, d.ID, DeviceEdit{Vendor: &empty, Type: &empty}); err != nil || !slices.Equal(fields, []string{"vendor", "type"}) {
		t.Fatalf("clear: %v %v", fields, err)
	}
	got, _ = fx.store.GetDevice(bg, d.ID)
	if got.Vendor != "ICANN, IANA Department" || got.VendorSource != "ieee" || got.Type != TypeRouter || !slices.Equal(got.Edited, []string{"name"}) {
		t.Errorf("cleared: %+v", got)
	}

	bad := "toaster"
	var fe *FieldError
	if _, err := fx.store.Edit(bg, d.ID, DeviceEdit{Type: &bad}); !errors.As(err, &fe) || fe.Field != "type" {
		t.Errorf("a type that is not one: %v", err)
	}
	long := strings.Repeat("x", 300)
	if _, err := fx.store.Edit(bg, d.ID, DeviceEdit{Name: &long}); !errors.As(err, &fe) || fe.Field != "name" {
		t.Errorf("a long name: %v", err)
	}
	if _, err := fx.store.Edit(bg, 9999, DeviceEdit{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such device: %v", err)
	}
}

// ADR-0018: names from mDNS and NetBIOS count against the pace like any probe.
func TestNamesFromMDNSAndNetBIOSAreMergedAndPaced(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/30") // two addresses
	fx.net.add("192.0.2.1", fakeHost{ping: true, names: []string{"Desk.example.com"}, mdns: []string{"desk.example.com", "desk.local"}, netbios: []string{"DESK-PC"}})
	fx.net.add("192.0.2.2", fakeHost{ping: true})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if len(ds) != 2 || !slices.Equal(ds[0].Names, []string{"Desk.example.com", "desk.local", "DESK-PC"}) {
		t.Fatalf("names: %+v", ds)
	}
	if fx.net.pings.Load() != 2 || fx.net.connects.Load() != 2*25 || fx.net.probes.Load() != 2+2*25+2*2 {
		t.Errorf("probes %d (pings %d, connects %d)", fx.net.probes.Load(), fx.net.pings.Load(), fx.net.connects.Load())
	}
	fx.net.mu.Lock()
	times := slices.Clone(fx.net.times)
	fx.net.mu.Unlock()
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
	for i := 0; i+Normal.Rate < len(times); i++ {
		if span := times[i+Normal.Rate].Sub(times[i]); span < time.Second {
			t.Fatalf("%d probes within %s at probe %d: the name lookups are not paced", Normal.Rate+1, span, i)
		}
	}
}

func TestGuessType(t *testing.T) {
	for _, c := range []struct {
		name, vendor string
		ports        []int
		names        []string
		typ, os      string
	}{
		{"linux server", "", []int{22, 80}, nil, TypeServer, OSLinux},
		{"proxmox", "", []int{22, 8006}, nil, TypeServer, OSLinux},
		{"windows desktop", "", []int{3389}, nil, TypeWorkstation, OSWindows},
		{"windows file sharing", "", []int{139, 445}, nil, TypeWorkstation, OSWindows},
		{"printer by port", "", []int{631}, nil, TypePrinter, OSEmbedded},
		{"printer by vendor", "Brother Industries, Ltd.", nil, nil, TypePrinter, OSEmbedded},
		{"node exporter host is not a printer", "", []int{22, 9100}, nil, TypeServer, OSLinux},
		{"camera", "", []int{554, 80}, nil, TypeCamera, OSEmbedded},
		{"nas", "Synology Incorporated", []int{445, 5000}, nil, TypeNAS, OSLinux},
		{"mikrotik", "Routerboard.com", []int{80, 8080}, nil, TypeRouter, OSEmbedded},
		{"generic network gear", "TP-Link Technologies", []int{80, 443}, nil, TypeSwitch, OSEmbedded},
		{"network gear with dns", "NETGEAR", []int{53, 80}, nil, TypeRouter, OSEmbedded},
		{"access point by vendor", "Ruckus Wireless", []int{22}, nil, TypeAccessPoint, OSEmbedded},
		{"name says switch", "", []int{22}, []string{"lab-switch-2.example.com"}, TypeSwitch, OSEmbedded},
		{"phone", "Apple, Inc.", nil, nil, TypePhone, ""},
		{"mac", "Apple, Inc.", []int{22, 5900}, nil, TypeWorkstation, OSMacOS},
		{"tv", "Roku, Inc", nil, nil, TypeTV, OSEmbedded},
		{"iot", "Espressif Inc.", []int{80}, nil, TypeIoT, OSEmbedded},
		{"nothing known", "", []int{8888}, nil, TypeUnknown, ""},
		{"silent", "", nil, nil, TypeUnknown, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			typ, osName := GuessType(c.ports, c.vendor, c.names)
			if typ != c.typ || osName != c.os {
				t.Errorf("%s / %s, want %s / %s", typ, osName, c.typ, c.os)
			}
			if !ValidType(typ) {
				t.Errorf("%q is not a type", typ)
			}
		})
	}
}

// A new MAC, or an address without one, is new once: one entry for the timeline, and it is no incident
// (this package has no way to raise one); opening it clears the highlight, not the entry.
func TestNewDeviceIsRecordedOnceAndHighlightedUntilOpened(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, mac: iana})
	fx.net.add("192.0.2.2", fakeHost{ping: true}) // no MAC: another segment
	since := fx.clk.Now().Add(-time.Hour)
	for range 3 {
		_, _ = fx.mgr.Enqueue(bg, r.ID)
		fx.runScan(t)
	}
	nd, err := fx.store.NewDevices(bg, since)
	if err != nil || len(nd) != 2 {
		t.Fatalf("new devices: %+v %v", nd, err)
	}
	for _, d := range nd {
		if !d.New || d.NewAt == nil {
			t.Errorf("not highlighted: %+v", d)
		}
	}
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if err := fx.store.MarkSeen(bg, ds[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.store.SetState(bg, ds[1].ID, StateKnown); err != nil {
		t.Fatal(err)
	}
	ds, _ = fx.store.ListDevices(bg, ShowListed)
	if ds[0].New || ds[1].New {
		t.Errorf("still new: %+v", ds)
	}
	if nd, _ := fx.store.NewDevices(bg, since); len(nd) != 2 {
		t.Errorf("the entries are gone once opened: %d", len(nd))
	}
	if nd, _ := fx.store.NewDevices(bg, fx.clk.Now().Add(time.Hour)); len(nd) != 0 {
		t.Errorf("an entry from before the window: %d", len(nd))
	}

	// The same MAC at another address is the same device; a MAC never seen at a known address is new.
	fx.net.add("192.0.2.3", fakeHost{ping: true, mac: iana})
	fx.net.hosts[netip.MustParseAddr("192.0.2.2")] = fakeHost{ping: true, mac: "00:00:5e:00:53:99"}
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	nd, _ = fx.store.NewDevices(bg, since)
	if len(nd) != 2 { // the device that moved is not new; the one whose address took another MAC is the same row
		t.Fatalf("after a MAC moved and another appeared: %d entries", len(nd))
	}
	ds, _ = fx.store.ListDevices(bg, ShowListed)
	byAddr := map[string]Device{}
	for _, d := range ds {
		byAddr[d.Address] = d
	}
	if byAddr["192.0.2.3"].New || !byAddr["192.0.2.2"].New {
		t.Errorf("192.0.2.3 (known MAC) new=%v, 192.0.2.2 (new MAC) new=%v", byAddr["192.0.2.3"].New, byAddr["192.0.2.2"].New)
	}
}

// ADR-0018: a rule creates the host with its package, and the host names the rule.
func TestRuleCreatesTheHostWithItsPackageAndNamesTheRule(t *testing.T) {
	fx := newFixture(t)
	lab := fx.addRange(t, "lab", "192.0.2.0/29")
	other := fx.addRange(t, "other", "198.51.100.0/29")
	var made, packaged []string
	fx.mgr.HostsMade = func(_ context.Context, hosts, withPackage []string) { made, packaged = hosts, withPackage }
	fx.mgr.PackageOK = func(id string) bool { return id == "linux" }

	rule, err := fx.store.CreateRule(bg, Rule{Name: "ssh in the lab", RangeID: &lab.ID, Ports: []int{22}, Package: "linux", Labels: map[string]string{"role": "server"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.CreateRule(bg, Rule{Name: "never", Ports: []int{9999}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}, names: []string{"web.example.com"}})
	fx.net.add("192.0.2.2", fakeHost{ping: true, open: []int{80}})    // no port 22
	fx.net.add("198.51.100.1", fakeHost{ping: true, open: []int{22}}) // port 22, but another range
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	if !slices.Equal(made, []string{"web"}) || !slices.Equal(packaged, []string{"web"}) {
		t.Fatalf("hosts made: %v, with a package: %v", made, packaged)
	}
	h, err := fx.inv.GetHost(bg, "web")
	if err != nil {
		t.Fatal(err)
	}
	if h.Package == nil || *h.Package != "linux" || h.Labels["role"] != "server" || h.Labels[RuleLabel] != rule.Name || h.Address != "192.0.2.1" {
		t.Errorf("host %+v", h)
	}
	ds, _ := fx.store.ListDevices(bg, ShowAll)
	var web Device
	for _, d := range ds {
		if d.Address == "192.0.2.1" {
			web = d
		}
		if d.Address == "192.0.2.2" && d.Host != "" {
			t.Errorf("a device without port 22 got a host: %+v", d)
		}
	}
	if web.Host != "web" || web.Rule != rule.Name || web.New {
		t.Errorf("the device: %+v", web)
	}
	if got, _ := fx.store.GetRule(bg, rule.ID); got.Hosts != 1 {
		t.Errorf("the rule's hosts: %d", got.Hosts)
	}
	wantAudit := "discovery.rule_apply discovery_rule:" + rule.Name
	if !slices.Contains(fx.audit, wantAudit) || !slices.Contains(fx.audit, "host.create host:web") {
		t.Errorf("audit: %v", fx.audit)
	}
	_, _ = fx.mgr.Enqueue(bg, other.ID)
	made = nil
	fx.runScan(t)
	if len(made) != 0 {
		t.Errorf("a rule of another range made %v", made)
	}
	checks, _ := fx.inv.ListChecks(bg, "web")
	var names []string
	for _, c := range checks {
		if c.Host == "web" {
			names = append(names, c.Name)
		}
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "ping ssh" {
		t.Errorf("checks: %v", names)
	}

	// A rule makes a host once: not again after another scan, nor after the host is removed.
	made = nil
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	if len(made) != 0 {
		t.Errorf("hosts made again: %v", made)
	}
	if _, err := fx.inv.DeleteHost(bg, "web", h.Version); err != nil {
		t.Fatal(err)
	}
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	if len(made) != 0 {
		t.Errorf("a removed host came back: %v", made)
	}
}

// A device whose address changed is the host a rule already made, not a second one to make.
func TestARuleDoesNotMakeASecondHostForADeviceThatMoved(t *testing.T) {
	fx := newFixture(t)
	lab := fx.addRange(t, "lab", "192.0.2.0/29")
	if _, err := fx.store.CreateRule(bg, Rule{Name: "ssh", Ports: []int{22}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	if hosts, _ := fx.inv.ListHosts(bg); len(hosts) != 1 {
		t.Fatalf("setup: %d hosts", len(hosts))
	}
	delete(fx.net.hosts, netip.MustParseAddr("192.0.2.1")) // the lease changes
	fx.net.add("192.0.2.5", fakeHost{ping: true, open: []int{22}, mac: iana})
	fx.clk.Advance(time.Hour)
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	if hosts, _ := fx.inv.ListHosts(bg); len(hosts) != 1 {
		t.Errorf("%d hosts for one device that moved", len(hosts))
	}
}

func TestRulesSkipKnownIgnoredAndMissingPackages(t *testing.T) {
	fx := newFixture(t)
	lab := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.1", fakeHost{ping: true, open: []int{22}})
	fx.net.add("192.0.2.2", fakeHost{ping: true, open: []int{22}})
	fx.net.add("192.0.2.3", fakeHost{ping: true, open: []int{22}})
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	_ = fx.store.SetState(bg, ds[0].ID, StateKnown)
	_ = fx.store.SetState(bg, ds[1].ID, StateIgnored)

	fx.mgr.PackageOK = func(string) bool { return false } // the package was removed since
	if _, err := fx.store.CreateRule(bg, Rule{Name: "ssh", Ports: []int{22}, Package: "gone", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.CreateRule(bg, Rule{Name: "off", Ports: []int{22}, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	_, _ = fx.mgr.Enqueue(bg, lab.ID)
	fx.runScan(t)
	hosts, _ := fx.inv.ListHosts(bg)
	if len(hosts) != 1 || hosts[0].Address != "192.0.2.3" || hosts[0].Package != nil || hosts[0].Labels[RuleLabel] != "ssh" {
		t.Errorf("hosts: %+v", hosts)
	}
}

func TestRuleValidationAndMatching(t *testing.T) {
	fx := newFixture(t)
	lab := fx.addRange(t, "lab", "192.0.2.0/29")
	var fe *FieldError
	for name, r := range map[string]Rule{
		"no criterion":   {Name: "all", Enabled: true},
		"no name":        {Name: " ", Ports: []int{22}},
		"bad port":       {Name: "x", Ports: []int{0}},
		"reserved label": {Name: "x", Ports: []int{22}, Labels: map[string]string{"host": "a"}},
		"bad label":      {Name: "x", Ports: []int{22}, Labels: map[string]string{"a b": "a"}},
		"unknown range":  {Name: "x", Range: "nowhere"},
	} {
		if _, err := fx.store.CreateRule(bg, r); !errors.As(err, &fe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := fx.store.CreateRule(bg, Rule{Name: "a", Range: "lab"}); err != nil {
		t.Errorf("a range by name: %v", err)
	}
	if _, err := fx.store.CreateRule(bg, Rule{Name: "a", Ports: []int{22}}); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}

	d := Device{RangeID: &lab.ID, Ports: []int{22, 80}, Vendor: "Raspberry Pi Trading Ltd"}
	for _, c := range []struct {
		r    Rule
		want bool
	}{
		{Rule{Enabled: true, Ports: []int{22}}, true},
		{Rule{Enabled: true, Ports: []int{22, 80}}, true},
		{Rule{Enabled: true, Ports: []int{22, 443}}, false},
		{Rule{Enabled: true, Vendor: "raspberry"}, true},
		{Rule{Enabled: true, Vendor: "dell"}, false},
		{Rule{Enabled: true, RangeID: &lab.ID, Ports: []int{80}, Vendor: "PI"}, true},
		{Rule{Enabled: false, Ports: []int{22}}, false},
		{Rule{Enabled: true, RangeID: new(int64), Ports: []int{22}}, false},
	} {
		if got := c.r.Matches(d); got != c.want {
			t.Errorf("%+v: %v", c.r, got)
		}
	}

	// Updating and removing: a rename follows the devices, a stale version is refused, and a range
	// removed takes its rules.
	r, _ := fx.store.CreateRule(bg, Rule{Name: "ssh", Ports: []int{22}, Enabled: true})
	r.Name = "ssh2"
	up, err := fx.store.UpdateRule(bg, r)
	if err != nil || up.Name != "ssh2" || up.Version != 2 {
		t.Fatalf("update: %+v %v", up, err)
	}
	if _, err := fx.store.UpdateRule(bg, r); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale: %v", err)
	}
	if err := fx.store.DeleteRule(bg, up.ID, 1); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale delete: %v", err)
	}
	if err := fx.store.DeleteRule(bg, up.ID, up.Version); err != nil {
		t.Error(err)
	}
	lr, _ := fx.store.GetRange(bg, lab.ID)
	if err := fx.store.DeleteRange(bg, lab.ID, lr.Version); err != nil {
		t.Fatal(err)
	}
	if rs, _ := fx.store.ListRules(bg); len(rs) != 0 {
		t.Errorf("rules of a removed range: %+v", rs)
	}
}

// ADR-0018: a neighbor outside every registered range is ignored by passive discovery.
func TestPassiveDiscoveryProbesNeighborsInRangesAndIgnoresTheRest(t *testing.T) {
	fx := newFixture(t)
	fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.4", fakeHost{ping: true, open: []int{80}, mac: iana})
	fx.net.add("203.0.113.9", fakeHost{ping: true, open: []int{80}})
	inside := Neighbor{IP: netip.MustParseAddr("192.0.2.4"), MAC: iana}
	outside := Neighbor{IP: netip.MustParseAddr("203.0.113.9"), MAC: "00:00:5e:00:53:09"}

	// Off by default: nothing is queued.
	if fx.mgr.HandleNeighbor(bg, inside) || fx.mgr.RunPassive(bg) {
		t.Fatal("passive discovery works while it is off")
	}
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	if fx.mgr.HandleNeighbor(bg, outside) {
		t.Error("a neighbor outside every range was queued")
	}
	for _, edge := range []string{"192.0.2.0", "192.0.2.7"} { // the network and broadcast addresses
		if fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr(edge), MAC: iana}) {
			t.Errorf("%s queued", edge)
		}
	}
	if !fx.mgr.HandleNeighbor(bg, inside) {
		t.Fatal("a neighbor in the range was not queued")
	}
	if fx.mgr.HandleNeighbor(bg, inside) {
		t.Error("the same neighbor was queued twice")
	}
	fx.runPassive(t)
	if fx.net.probes.Load() == 0 {
		t.Fatal("not probed")
	}
	for _, ip := range fx.net.probedAddresses() {
		if ip.String() != "192.0.2.4" {
			t.Errorf("probed %s", ip)
		}
	}
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if len(ds) != 1 || ds[0].Address != "192.0.2.4" || !slices.Equal(ds[0].Ports, []int{80}) || ds[0].MAC != iana || !ds[0].New {
		t.Fatalf("found: %+v", ds)
	}

	// A neighbor that answers no probe is still a device: the kernel resolved its MAC.
	mute := Neighbor{IP: netip.MustParseAddr("192.0.2.5"), MAC: "00:00:5e:00:53:05"}
	fx.mgr.HandleNeighbor(bg, mute)
	fx.runPassive(t)
	if ds, _ := fx.store.ListDevices(bg, ShowListed); len(ds) != 2 || ds[1].MAC != mute.MAC {
		t.Errorf("a silent neighbor: %+v", ds)
	}

	// Seen again soon after: not probed again; after the cooldown it is.
	if fx.mgr.HandleNeighbor(bg, inside) {
		t.Error("probed again inside the cooldown")
	}
	fx.clk.Advance(11 * time.Minute)
	if !fx.mgr.HandleNeighbor(bg, inside) {
		t.Error("never probed again")
	}
}

// IPv6 neighbors are attached to the device with the same MAC, and only to it.
func TestIPv6NeighborsAttachToTheDeviceWithTheSameMAC(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	v6 := netip.MustParseAddr("2001:db8::5")
	fx.net.add("192.0.2.1", fakeHost{ping: true, mac: iana, v6: []netip.Addr{v6, netip.MustParseAddr("fe80::5")}})
	fx.net.add("192.0.2.2", fakeHost{ping: true, mac: "00:00:5e:00:53:02"})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	ds, _ := fx.store.ListDevices(bg, ShowListed)
	if !slices.Equal(ds[0].IPv6, []string{"2001:db8::5", "fe80::5"}) || len(ds[1].IPv6) != 0 {
		t.Errorf("after a scan: %+v", ds)
	}
	// A neighbor with a MAC no device has is not listed, and passive discovery attaches live ones:
	// a notification re-reads the whole table, so a device keeps every address it has.
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	fx.net.add("192.0.2.2", fakeHost{ping: true, mac: "00:00:5e:00:53:02", v6: []netip.Addr{netip.MustParseAddr("2001:db8::2")}})
	fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("2001:db8::99"), MAC: "00:00:5e:00:53:99"})
	fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("2001:db8::2"), MAC: "00:00:5e:00:53:02"})
	ds, _ = fx.store.ListDevices(bg, ShowAll)
	if len(ds) != 2 || !slices.Equal(ds[1].IPv6, []string{"2001:db8::2"}) || len(ds[0].IPv6) != 2 {
		t.Errorf("after a notification: %+v", ds)
	}
}

// Every address a scan touches makes the kernel announce a neighbor; those the scan just saw are not
// probed a second time.
func TestPassiveDiscoverySkipsNeighborsAScanJustSaw(t *testing.T) {
	fx := newFixture(t)
	r := fx.addRange(t, "lab", "192.0.2.0/29")
	fx.net.add("192.0.2.3", fakeHost{ping: true, open: []int{22}, mac: iana})
	_, _ = fx.mgr.Enqueue(bg, r.ID)
	fx.runScan(t)
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	if fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("192.0.2.3"), MAC: iana}) {
		t.Error("a neighbor the scan had just seen was queued")
	}
	fx.clk.Advance(11 * time.Minute)
	if !fx.mgr.HandleNeighbor(bg, Neighbor{IP: netip.MustParseAddr("192.0.2.3"), MAC: iana}) {
		t.Error("not queued after the cooldown")
	}
}

// The watcher follows the setting: it starts when passive discovery is switched on and stops when
// it is switched off; a listener that fails is not restarted in a loop.
func TestPassiveWatcherFollowsTheSetting(t *testing.T) {
	fx := newFixture(t)
	started := make(chan struct{}, 4)
	stopped := make(chan struct{}, 4)
	fx.mgr.Watch = func(ctx context.Context, fn func(Neighbor)) error {
		started <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
		return nil
	}
	fx.mgr.Sync(bg)
	select {
	case <-started:
		t.Fatal("the listener started with the setting off")
	case <-time.After(50 * time.Millisecond):
	}
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	fx.mgr.Sync(bg)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the listener did not start")
	}
	fx.mgr.Sync(bg)
	select {
	case <-started:
		t.Fatal("a second listener started")
	case <-time.After(50 * time.Millisecond):
	}
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = false })
	fx.mgr.Sync(bg)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the listener did not stop")
	}

	// A listener that cannot run: logged once, not retried until the switch is cycled.
	failures := 0
	fx.mgr.Watch = func(context.Context, func(Neighbor)) error { failures++; return ErrPassiveUnsupported }
	fx.setSettings(t, func(s *Settings) { s.PassiveEnabled = true })
	for range 3 {
		fx.mgr.Sync(bg)
		time.Sleep(20 * time.Millisecond)
	}
	fx.mgr.mu.Lock()
	n := failures
	fx.mgr.mu.Unlock()
	if n != 1 || !strings.Contains(fx.logs.String(), "passive discovery stopped") {
		t.Errorf("%d attempts, log %s", n, fx.logs.String())
	}
}

// buildNeighbor makes one netlink message of a neighbor, as the kernel sends it.
func buildNeighbor(typ uint16, state uint16, ip netip.Addr, mac []byte) []byte {
	attr := func(t uint16, data []byte) []byte {
		b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(data)))
		b = binary.NativeEndian.AppendUint16(b, t)
		b = append(b, data...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	family := byte(2)
	if ip.Is6() {
		family = 10
	}
	payload := []byte{family, 0, 0, 0, 1, 0, 0, 0}
	payload = binary.NativeEndian.AppendUint16(payload, state)
	payload = append(payload, 0, 1)
	payload = append(payload, attr(1, ip.AsSlice())...)
	if mac != nil {
		payload = append(payload, attr(2, mac)...)
	}
	b := binary.NativeEndian.AppendUint32(nil, uint32(16+len(payload)))
	b = binary.NativeEndian.AppendUint16(b, typ)
	b = append(b, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0)
	return append(b, payload...)
}

func TestParseNeighbors(t *testing.T) {
	mac := []byte{0x00, 0x00, 0x5e, 0x00, 0x53, 0x01}
	var msgs []byte
	msgs = append(msgs, buildNeighbor(rtmNewNeigh, nudReachable, netip.MustParseAddr("192.0.2.4"), mac)...)
	// Incomplete, failed, deleted (RTM_DELNEIGH), IPv6 and a zero MAC, in that order.
	msgs = append(msgs, buildNeighbor(rtmNewNeigh, 0x01, netip.MustParseAddr("192.0.2.5"), mac)...)
	msgs = append(msgs, buildNeighbor(rtmNewNeigh, 0x20, netip.MustParseAddr("192.0.2.6"), nil)...)
	msgs = append(msgs, buildNeighbor(29, nudReachable, netip.MustParseAddr("192.0.2.7"), mac)...)
	msgs = append(msgs, buildNeighbor(rtmNewNeigh, nudStale, netip.MustParseAddr("2001:db8::7"), mac)...)
	msgs = append(msgs, buildNeighbor(rtmNewNeigh, nudStale, netip.MustParseAddr("192.0.2.8"), []byte{0, 0, 0, 0, 0, 0})...)
	got := parseNeighbors(msgs)
	want := []Neighbor{{IP: netip.MustParseAddr("192.0.2.4"), MAC: iana}, {IP: netip.MustParseAddr("2001:db8::7"), MAC: iana}}
	if !slices.Equal(got, want) {
		t.Errorf("neighbors: %+v", got)
	}
	if parseNeighbors(msgs[:10]) != nil || parseNeighbors(nil) != nil || parseNeighbors(msgs[:40]) != nil {
		t.Error("a truncated message gave a neighbor")
	}
}
