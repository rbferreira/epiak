// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/discovery"
)

func withDiscovery(t *testing.T) *Service {
	t.Helper()
	s := newMonitoringService(t)
	s.Discovery = &discovery.Store{DB: s.DB, Clock: clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))}
	return s
}

// Discovery's settings and ranges round-trip through the file, and importing scans nothing: no
// scan is queued by the store, and a schedule falls due only on its own time.
func TestDiscoveryRoundTrip(t *testing.T) {
	s := withDiscovery(t)
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "discovery:") {
		t.Errorf("a server with nothing registered exports no discovery block:\n%s", raw)
	}

	// A file with ranges and settings adds them.
	file := string(raw) + `discovery:
  pace: quiet
  ports: long
  extra_ports: [2222, 22]
  ranges:
    lab:
      cidr: 192.0.2.0/24
      schedule: true
      interval_s: 1800
    guests:
      cidr: 198.51.100.0/28
`
	d, err := s.Preview(ctx, []byte(file), false)
	if err != nil || len(d.Added) != 2 || len(d.Changed) != 1 || d.Changed[0].Kind != "discovery_settings" {
		t.Fatalf("preview: %+v %v", d, err)
	}
	applyFile(t, s, []byte(file), false)
	set, _ := s.Discovery.GetSettings(ctx)
	if set.Pace != "quiet" || set.PortList != "long" || len(set.ExtraPorts) != 2 || set.ExtraPorts[0] != 22 {
		t.Errorf("settings: %+v", set)
	}
	rs, _ := s.Discovery.ListRanges(ctx)
	if len(rs) != 2 || rs[1].Name != "lab" || !rs[1].ScheduleEnabled || rs[1].IntervalS != 1800 || rs[0].ScheduleEnabled || rs[0].IntervalS != 3600 {
		t.Fatalf("ranges: %+v", rs)
	}

	// Exporting again gives the same file back: importing it changes nothing.
	again, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Fatalf("the exported file differs from itself: %+v %v\n%s", d, err, again)
	}
	for _, want := range []string{"pace: quiet", "ports: long", "cidr: 192.0.2.0/24", "schedule: true", "interval_s: 1800"} {
		if !strings.Contains(string(again), want) {
			t.Errorf("the file has no %q:\n%s", want, again)
		}
	}

	// A change to a range, then the removal of one.
	changed := edit(t, s, func(f *File) { f.Discovery.Ranges["guests"].Schedule = true })
	d, err = s.Preview(ctx, changed, false)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].Name != "guests" {
		t.Fatalf("a schedule switched on: %+v %v", d, err)
	}
	applyFile(t, s, changed, false)
	gone := edit(t, s, func(f *File) { delete(f.Discovery.Ranges, "guests") })
	applyFile(t, s, gone, true)
	if rs, _ := s.Discovery.ListRanges(ctx); len(rs) != 1 || rs[0].Name != "lab" {
		t.Errorf("after removal: %+v", rs)
	}

	// A file the scanner would refuse is refused at the preview, nothing changes.
	for _, bad := range []string{
		"discovery:\n  ranges:\n    big:\n      cidr: 198.51.0.0/15\n",
		"discovery:\n  pace: warp\n",
		"discovery:\n  ranges:\n    odd:\n      cidr: nonsense\n",
	} {
		if _, err := s.Preview(ctx, []byte(string(raw)+bad), false); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if rs, _ := s.Discovery.ListRanges(ctx); len(rs) != 1 {
		t.Errorf("ranges after refused files: %+v", rs)
	}
}

// Spec 066: the two switches and the rules round-trip; a rule can name a range the same file adds;
// removing missing items removes the rules before their range; a package a host cannot have is refused.
func TestDiscoveryIdentificationRoundTrip(t *testing.T) {
	s := withDiscovery(t)
	s.HostPackages = []string{"linux"}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw) + `discovery:
  vendor_registry: true
  ranges:
    lab:
      cidr: 192.0.2.0/24
  rules:
    ssh-in-the-lab:
      range: lab
      ports: [22, 22, 443]
      vendor: raspberry
      package: linux
      labels: {role: server}
    printers:
      ports: [631]
      disabled: true
`
	d, err := s.Preview(ctx, []byte(file), false)
	if err != nil || len(d.Added) != 3 {
		t.Fatalf("preview: %+v %v", d, err)
	}
	applyFile(t, s, []byte(file), false)
	set, _ := s.Discovery.GetSettings(ctx)
	if !set.OUIEnabled || set.PassiveEnabled {
		t.Errorf("settings: %+v", set)
	}
	rules, _ := s.Discovery.ListRules(ctx)
	if len(rules) != 2 || rules[1].Name != "ssh-in-the-lab" || rules[1].Range != "lab" || rules[1].RangeID == nil ||
		len(rules[1].Ports) != 2 || rules[1].Package != "linux" || rules[1].Labels["role"] != "server" || !rules[1].Enabled ||
		rules[0].Name != "printers" || rules[0].Enabled || rules[0].RangeID != nil {
		t.Fatalf("rules: %+v", rules)
	}

	again, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := s.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Fatalf("the exported file differs from itself: %+v %v\n%s", d, err, again)
	}
	for _, want := range []string{"vendor_registry: true", "range: lab", "disabled: true", "package: linux"} {
		if !strings.Contains(string(again), want) {
			t.Errorf("the file has no %q:\n%s", want, again)
		}
	}

	changed := edit(t, s, func(f *File) { f.Discovery.Rules["printers"].Disabled = false })
	if d, err := s.Preview(ctx, changed, false); err != nil || len(d.Changed) != 1 || d.Changed[0].Kind != "discovery_rule" || d.Changed[0].Name != "printers" {
		t.Fatalf("a rule switched on: %+v %v", d, err)
	}
	applyFile(t, s, changed, false)

	// Remove the range and a rule in one import: the rule of the range goes with it, without an error.
	gone := edit(t, s, func(f *File) {
		delete(f.Discovery.Ranges, "lab")
		delete(f.Discovery.Rules, "ssh-in-the-lab")
	})
	applyFile(t, s, gone, true)
	if rules, _ := s.Discovery.ListRules(ctx); len(rules) != 1 || rules[0].Name != "printers" {
		t.Errorf("after removal: %+v", rules)
	}

	for _, bad := range []string{
		"discovery:\n  rules:\n    x:\n      ports: [22]\n      package: proxmox\n", // not a package a host can have
		"discovery:\n  rules:\n    x:\n      range: nowhere\n",
		"discovery:\n  rules:\n    x:\n      package: linux\n", // nothing to match
		"discovery:\n  rules:\n    x:\n      ports: [0]\n",
	} {
		if d, err := s.Preview(ctx, []byte(string(raw)+bad), false); err == nil {
			if _, err := s.Apply(ctx, []byte(string(raw)+bad), false, d.Hash); err == nil {
				t.Errorf("accepted %q", bad)
			}
		}
	}
}

// A range an agent scans round-trips with its agent, an unknown agent is refused, and a range whose
// agent's host was removed is exported as the agent's still, so an import never hands it to the server.
func TestDiscoveryAgentRangeRoundTrip(t *testing.T) {
	s := withDiscovery(t)
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (900, 'edge', '192.0.2.10', '2026-11-16T12:00:00Z', '2026-11-16T12:00:00Z')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, can_scan)
			VALUES (900, 'serial-edge', '2027-01-01T00:00:00Z', '0.3.0', 'amd64', '2026-11-16T12:00:00Z', 1)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file := string(raw) + `discovery:
  ranges:
    vlan:
      cidr: 192.0.2.0/24
      agent: edge
`
	applyFile(t, s, []byte(file), false) // naming the agent is asking for it
	rs, _ := s.Discovery.ListRanges(ctx)
	if len(rs) != 1 || rs[0].ScanFrom != discovery.ScanFromAgent || rs[0].Agent != "edge" {
		t.Fatalf("ranges %+v", rs)
	}
	again, _ := s.Export(ctx)
	for _, want := range []string{"scan_from: agent", "agent: edge"} {
		if !strings.Contains(string(again), want) {
			t.Errorf("the file has no %q:\n%s", want, again)
		}
	}
	if d, err := s.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Fatalf("the exported file differs from itself: %+v %v\n%s", d, err, again)
	}

	bad := strings.Replace(string(again), "agent: edge", "agent: nobody", 1)
	d, err := s.Preview(ctx, []byte(bad), false)
	if err == nil {
		_, err = s.Apply(ctx, []byte(bad), false, d.Hash)
	}
	if !errors.Is(err, ErrValidation) {
		t.Errorf("an unknown agent: %v", err)
	}

	// The agent's host goes away: still the agent's range, exported so.
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, `DELETE FROM hosts WHERE id = 900`); return err }); err != nil {
		t.Fatal(err)
	}
	gone, _ := s.Export(ctx)
	if !strings.Contains(string(gone), "scan_from: agent") || strings.Contains(string(gone), "agent: edge") {
		t.Errorf("a range whose agent's host was removed:\n%s", gone)
	}
}

// Spec 106: the addresses never scanned are in the file, with their notes; an import shows them in the
// preview, takes the devices already found inside them out of the list, and refuses an entry that is
// not an address, a range of addresses or a network.
func TestDiscoveryExclusionsRoundTrip(t *testing.T) {
	s := withDiscovery(t)
	r, err := s.Discovery.CreateRange(ctx, discovery.Range{Name: "lab", CIDR: "192.0.2.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discovery.Upsert(ctx, r.ID, []discovery.Found{{Address: netip.MustParseAddr("192.0.2.7"), Ports: []int{}}, {Address: netip.MustParseAddr("192.0.2.40"), Ports: []int{}}}); err != nil {
		t.Fatal(err)
	}
	withEntries := func(entries map[string]*FileExclusion) []byte {
		return edit(t, s, func(f *File) { f.Discovery.Exclude = entries })
	}

	file := withEntries(map[string]*FileExclusion{
		"192.0.2.7":               {Note: "a printer that crashes when probed"},
		"192.0.2.10 - 192.0.2.20": {},
		"192.0.2.69/28":           {Note: "a neighbour's equipment"},
	})
	d, err := s.Preview(ctx, file, false)
	if err != nil || len(d.Added) != 3 || d.Added[0].Kind != "discovery_exclusion" {
		t.Fatalf("preview: %+v %v", d, err)
	}
	applyFile(t, s, file, false)
	got, _ := s.Discovery.ListExclusions(ctx)
	if len(got) != 3 || got[0].Entry != "192.0.2.7" || got[0].Note != "a printer that crashes when probed" || got[1].Entry != "192.0.2.10-192.0.2.20" || got[2].Entry != "192.0.2.64/28" || got[2].CreatedBy != "config.import" {
		t.Fatalf("stored: %+v", got)
	}
	if ds, _ := s.Discovery.ListDevices(ctx, discovery.ShowAll); len(ds) != 1 || ds[0].Address != "192.0.2.40" {
		t.Errorf("the device inside an entry stayed: %+v", ds)
	}

	// The export gives the entries back, normalized, and importing it again changes nothing.
	again, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"exclude:", "192.0.2.10-192.0.2.20:", "192.0.2.64/28:", "note: a printer that crashes when probed"} {
		if !strings.Contains(string(again), want) {
			t.Errorf("the file has no %q:\n%s", want, again)
		}
	}
	if d, err := s.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Fatalf("the exported file differs from itself: %+v %v\n%s", d, err, again)
	}

	// A note changes, an entry goes.
	changed := edit(t, s, func(f *File) { f.Discovery.Exclude["192.0.2.7"].Note = "the lab printer" })
	if d, err := s.Preview(ctx, changed, false); err != nil || len(d.Changed) != 1 || d.Changed[0].Name != "192.0.2.7" {
		t.Fatalf("a note: %+v %v", d, err)
	}
	applyFile(t, s, changed, false)
	gone := edit(t, s, func(f *File) { delete(f.Discovery.Exclude, "192.0.2.10-192.0.2.20") })
	if d, err := s.Preview(ctx, gone, true); err != nil || len(d.Removed) != 1 || d.Removed[0].Name != "192.0.2.10-192.0.2.20" {
		t.Fatalf("a removal: %+v %v", d, err)
	}
	applyFile(t, s, gone, true)
	if got, _ := s.Discovery.ListExclusions(ctx); len(got) != 2 || got[0].Note != "the lab printer" {
		t.Errorf("after: %+v", got)
	}

	for name, bad := range map[string]map[string]*FileExclusion{
		"not an entry":    {"web1": {}},
		"ends before":     {"192.0.2.20-192.0.2.10": {}},
		"IPv6":            {"2001:db8::/32": {}},
		"the same entry":  {"192.0.2.64/28": {}, "192.0.2.69/28": {}},
		"a note too long": {"192.0.2.99": {Note: strings.Repeat("x", 201)}},
	} {
		if _, err := s.Preview(ctx, withEntries(bad), false); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

// A full list replaced by another of the same size is applied as the preview said: the removals come
// before the creations, so the limit is not met on the way.
func TestAFullListCanBeReplacedByAnotherOfTheSameSize(t *testing.T) {
	s := withDiscovery(t)
	entries := func(prefix string) map[string]*FileExclusion {
		out := map[string]*FileExclusion{}
		for i := range discovery.MaxExclusions {
			out[fmt.Sprintf("%s.%d.%d", prefix, i/250, i%250+1)] = &FileExclusion{}
		}
		return out
	}
	first := edit(t, s, func(f *File) {
		if f.Discovery == nil {
			f.Discovery = &FileDiscovery{}
		}
		f.Discovery.Exclude = entries("192.0")
	})
	applyFile(t, s, first, false)
	if got, _ := s.Discovery.ListExclusions(ctx); len(got) != discovery.MaxExclusions {
		t.Fatalf("%d entries", len(got))
	}
	second := edit(t, s, func(f *File) {
		if f.Discovery == nil {
			f.Discovery = &FileDiscovery{}
		}
		f.Discovery.Exclude = entries("198.51")
	})
	applyFile(t, s, second, true) // the preview is green; the apply used to be refused at the limit
	got, _ := s.Discovery.ListExclusions(ctx)
	if len(got) != discovery.MaxExclusions || !strings.HasPrefix(got[0].Entry, "198.51.") {
		t.Errorf("%d entries, the first %q", len(got), got[0].Entry)
	}
	// Without removing what is missing, the same file would go past the limit: the preview says so.
	third := edit(t, s, func(f *File) {
		if f.Discovery == nil {
			f.Discovery = &FileDiscovery{}
		}
		f.Discovery.Exclude = entries("203.0")
	})
	if _, err := s.Preview(ctx, third, false); err == nil {
		t.Error("the preview accepted a list that goes past the limit")
	}
}

// A note that is too long is refused by the preview on an entry that exists too, not by the apply.
func TestANoteThatIsTooLongIsRefusedByThePreviewOnAnExistingEntry(t *testing.T) {
	s := withDiscovery(t)
	if _, err := s.Discovery.CreateExclusion(ctx, discovery.Exclusion{Entry: "192.0.2.99", Note: "short"}, "admin"); err != nil {
		t.Fatal(err)
	}
	long := edit(t, s, func(f *File) { f.Discovery.Exclude["192.0.2.99"].Note = strings.Repeat("x", 201) })
	if _, err := s.Preview(ctx, long, false); err == nil {
		t.Error("the preview accepted a note of 201 characters on an existing entry")
	}
}
