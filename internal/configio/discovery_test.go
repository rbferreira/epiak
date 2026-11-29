// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"database/sql"
	"errors"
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
