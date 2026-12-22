// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/discovery"
)

// fakeDiscoveryNet answers for an RFC 5737 network: 192.0.2.1 is a web server with a name, and
// nothing else answers. Nothing real is probed.
type fakeDiscoveryNet struct{ probes atomic.Int64 }

func (f *fakeDiscoveryNet) Ping(_ context.Context, ip netip.Addr, _ time.Duration) bool {
	f.probes.Add(1)
	return ip.String() == "192.0.2.1"
}

func (f *fakeDiscoveryNet) Connect(_ context.Context, ip netip.Addr, port int, _ time.Duration) discovery.Reply {
	f.probes.Add(1)
	if ip.String() == "192.0.2.1" && (port == 22 || port == 443) {
		return discovery.Open
	}
	return discovery.NoReply
}

func (f *fakeDiscoveryNet) Names(_ context.Context, ip netip.Addr) []string {
	if ip.String() == "192.0.2.1" {
		return []string{"web.example.com"}
	}
	return nil
}

func (f *fakeDiscoveryNet) MAC(netip.Addr) string { return "" }

// runDiscovery runs the next queued scan, advancing the fake clock for its pace.
func runDiscovery(e *env) bool {
	done := make(chan bool)
	go func() { done <- e.api.Discovery.RunNext(context.Background()) }()
	for {
		select {
		case ran := <-done:
			return ran
		default:
			e.clock.Advance(10 * time.Millisecond)
			time.Sleep(50 * time.Microsecond)
		}
	}
}

func TestDiscovery(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	net := e.api.Discovery.Scanner.Net.(*fakeDiscoveryNet)

	// Administrators only.
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	for _, path := range []string{"/discovery/ranges", "/discovery/devices", "/discovery/status", "/settings/discovery", "/discovery/estimate?cidr=192.0.2.0/24"} {
		e.expect(op.do("GET", path, nil), 403, "forbidden")
	}

	// Settings: the defaults, a change, a stale version, a bad value.
	r := a.do("GET", "/settings/discovery", nil)
	e.expect(r, 200, "")
	if r.body["pace"] != "normal" || r.body["port_list"] != "short" || r.body["port_count"] != 25.0 || r.body["rate"] != 50.0 {
		t.Fatalf("defaults: %s", r.raw)
	}
	version := versionOf(r)
	e.expect(a.do("PUT", "/settings/discovery", map[string]any{"pace": "fast", "extra_ports": []int{2222}}), 428, "if_match_required")
	r = a.do("PUT", "/settings/discovery", map[string]any{"pace": "fast", "extra_ports": []int{2222}}, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["rate"] != 100.0 || r.body["port_count"] != 26.0 {
		t.Errorf("saved: %s", r.raw)
	}
	e.expect(a.do("PUT", "/settings/discovery", map[string]any{"pace": "fast"}, "If-Match", version), 409, "version_conflict")
	e.expect(a.do("PUT", "/settings/discovery", map[string]any{"pace": "warp"}, "If-Match", versionOf(r)), 400, "invalid_choice")

	// The estimate is of the saved pace unless the query says otherwise.
	r = a.do("GET", "/discovery/estimate?cidr=192.0.2.0/24", nil)
	e.expect(r, 200, "")
	if r.body["addresses"] != 254.0 || r.body["ports"] != 26.0 || r.body["seconds"] != 69.0 {
		t.Errorf("estimate: %s", r.raw)
	}
	if r = a.do("GET", "/discovery/estimate?cidr=192.0.2.0/24&pace=normal&port_list=long&extra_ports=", nil); r.body["seconds"] != 514.0 {
		t.Errorf("estimate, long list at normal: %s", r.raw)
	}
	e.expect(a.do("GET", "/discovery/estimate?cidr=198.51.0.0/15", nil), 400, "discovery_range_too_large")

	// Ranges: a /15 is refused, registering scans nothing.
	e.expect(a.do("POST", "/discovery/ranges", map[string]any{"name": "big", "cidr": "198.51.0.0/15"}), 400, "discovery_range_too_large")
	r = a.do("POST", "/discovery/ranges", map[string]any{"name": "lab", "cidr": "192.0.2.0/30"})
	e.expect(r, 201, "")
	id := fmt.Sprint(int64(r.body["id"].(float64)))
	if r.body["schedule_enabled"] != false || r.body["interval_s"] != 3600.0 || r.body["addresses"] != 2.0 {
		t.Errorf("range: %s", r.raw)
	}
	e.expect(a.do("POST", "/discovery/ranges", map[string]any{"name": "lab", "cidr": "198.51.100.0/24"}), 409, "name_taken")
	e.clock.Advance(3 * time.Hour)
	e.api.Discovery.Tick(context.Background())
	if net.probes.Load() != 0 || runDiscovery(e) {
		t.Fatal("registering a range scanned")
	}
	if r := a.do("GET", "/discovery/devices", nil); len(r.body["devices"].([]any)) != 0 {
		t.Errorf("devices before any scan: %s", r.raw)
	}

	// Scan now: queued once, run, listed.
	r = a.do("POST", "/discovery/ranges/"+id+"/scan", nil)
	e.expect(r, 202, "")
	if r.body["queued"] != true {
		t.Errorf("scan: %s", r.raw)
	}
	if again := a.do("POST", "/discovery/ranges/"+id+"/scan", nil); again.body["queued"] != false {
		t.Errorf("queued twice: %s", again.raw)
	}
	if st := a.do("GET", "/discovery/status", nil); len(st.body["queue"].([]any)) != 1 || st.body["running"] != nil {
		t.Errorf("status: %s", st.raw)
	}
	if !runDiscovery(e) {
		t.Fatal("nothing was queued")
	}
	r = a.do("GET", "/discovery/devices", nil)
	devs := r.body["devices"].([]any)
	if len(devs) != 1 {
		t.Fatalf("devices: %s", r.raw)
	}
	d := devs[0].(map[string]any)
	did := fmt.Sprint(int64(d["id"].(float64)))
	if d["address"] != "192.0.2.1" || d["range"] != "lab" || d["state"] != "" || fmt.Sprint(d["ports"]) != "[22 443]" || fmt.Sprint(d["names"]) != "[web.example.com]" {
		t.Errorf("device: %v", d)
	}
	if s := d["suggested"].(map[string]any); len(s["checks"].([]any)) != 3 || fmt.Sprint(s["packages"]) != "[linux]" {
		t.Errorf("suggested: %v", s)
	}
	if rs := a.do("GET", "/discovery/ranges", nil).body["ranges"].([]any); rs[0].(map[string]any)["last_scan_found"] != 1.0 {
		t.Errorf("ranges: %v", rs)
	}

	// Marks, in both directions; ignored devices are listed only on request.
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"state": "bogus"}), 400, "invalid_choice")
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"state": "ignored"}), 200, "")
	if len(a.do("GET", "/discovery/devices", nil).body["devices"].([]any)) != 0 {
		t.Error("an ignored device is listed")
	}
	if len(a.do("GET", "/discovery/devices?show=ignored", nil).body["devices"].([]any)) != 1 {
		t.Error("the ignored device is not in the ignored list")
	}
	e.expect(a.do("GET", "/discovery/devices?show=nope", nil), 400, "invalid_choice")
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"state": ""}), 200, "")

	// One click: a host with its ping check and the suggested ones.
	e.expect(a.do("POST", "/discovery/devices/hosts", map[string]any{"ids": []int{}}), 400, "invalid_input")
	r = a.do("POST", "/discovery/devices/hosts", map[string]any{"ids": []int64{int64(d["id"].(float64)), 9999}})
	e.expect(r, 200, "")
	res := r.body["results"].([]any)
	if len(res) != 2 || res[0].(map[string]any)["host"] != "web" || res[1].(map[string]any)["error"] != "not_found" {
		t.Fatalf("results: %s", r.raw)
	}
	h := a.do("GET", "/hosts/web", nil)
	e.expect(h, 200, "")
	if h.body["address"] != "192.0.2.1" {
		t.Errorf("host: %s", h.raw)
	}
	var names []string
	for _, c := range a.do("GET", "/checks?host=web", nil).list {
		names = append(names, c.(map[string]any)["name"].(string))
	}
	if len(names) != 4 {
		t.Errorf("the host's checks: %v", names)
	}
	if got := a.do("GET", "/discovery/devices", nil).body["devices"].([]any)[0].(map[string]any); got["host"] != "web" {
		t.Errorf("the device does not show its host: %v", got)
	}

	// Schedule: switching it on is audited; the range is edited; the stale version is refused.
	rv := a.do("GET", "/discovery/ranges", nil).body["ranges"].([]any)[0].(map[string]any)
	ver := fmt.Sprint(int64(rv["version"].(float64)))
	r = a.do("PATCH", "/discovery/ranges/"+id, map[string]any{"schedule_enabled": true, "interval_s": 1800}, "If-Match", ver)
	e.expect(r, 200, "")
	e.expect(a.do("PATCH", "/discovery/ranges/"+id, map[string]any{"interval_s": 1200}, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("PATCH", "/discovery/ranges/"+id, map[string]any{"interval_s": 5}, "If-Match", versionOf(r)), 400, "out_of_range")
	e.expect(a.do("PATCH", "/discovery/ranges/9999", map[string]any{"interval_s": 1200}, "If-Match", "1"), 404, "not_found")
	e.expect(a.do("DELETE", "/discovery/ranges/"+id, nil, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("DELETE", "/discovery/ranges/"+id, nil, "If-Match", versionOf(r)), 204, "")

	// Every change is in the audit log, without a secret to hide.
	for _, action := range []string{"discovery.settings", "discovery.range_create", "discovery.scan", "discovery.device_mark", "discovery.devices_adopt", "discovery.schedule", "discovery.range_update", "discovery.range_delete"} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) == 0 {
			t.Errorf("no audit entry for %s: %s", action, strings.TrimSpace(got.raw))
		}
	}
}

// Spec 066: identification, edits, rules, new devices, the two switches.
func TestDiscoveryIdentificationAndRules(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.api.Discovery.Inventory = e.api.Inventory
	e.api.Discovery.PackageOK = func(id string) bool { return e.api.Packages.Get(id) != nil }

	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	for _, path := range []string{"/discovery/new-devices", "/discovery/rules"} {
		e.expect(op.do("GET", path, nil), 403, "forbidden")
	}
	e.expect(op.do("POST", "/discovery/rules", map[string]any{"name": "x", "ports": []int{22}}), 403, "forbidden")

	// Both switches are off by default; switching them on is audited.
	r := a.do("GET", "/settings/discovery", nil)
	e.expect(r, 200, "")
	oui := r.body["oui"].(map[string]any)
	if r.body["oui_enabled"] != false || r.body["passive_enabled"] != false || r.body["passive_supported"] != discovery.PassiveSupported ||
		oui["entries"] != 0.0 || oui["updated_at"] != nil || oui["url"] != discovery.OUIURL {
		t.Fatalf("defaults: %s", r.raw)
	}
	r = a.do("PUT", "/settings/discovery", map[string]any{"oui_enabled": true}, "If-Match", versionOf(r))
	e.expect(r, 200, "")
	if r.body["oui_enabled"] != true || r.body["pace"] != "normal" {
		t.Errorf("saved: %s", r.raw)
	}
	if discovery.PassiveSupported {
		r = a.do("PUT", "/settings/discovery", map[string]any{"passive_enabled": true}, "If-Match", versionOf(r))
		e.expect(r, 200, "")
	} else {
		e.expect(a.do("PUT", "/settings/discovery", map[string]any{"passive_enabled": true}, "If-Match", versionOf(r)), 400, "discovery_passive_unsupported")
	}
	if got := a.do("GET", "/audit?action=discovery.settings", nil); len(got.list) == 0 || !strings.Contains(got.raw, "oui_enabled") {
		t.Errorf("settings audit: %s", got.raw)
	}

	// Rules: validation, then a rule with a package.
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "all"}), 400, "discovery_rule_empty")
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"ports": []int{22}}), 400, "invalid_input")
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "x", "ports": []int{22}, "package": "nope"}), 400, "invalid_choice")
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "x", "ports": []int{22}, "package": "proxmox"}), 400, "invalid_choice") // a cluster's reader, not a host's
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "x", "ports": []int{22}, "labels": map[string]string{"host": "a"}}), 400, "reserved_label")
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "x", "range_id": 9999}), 400, "discovery_range_unknown")
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "x", "ports": []int{22}, "colour": "red"}), 400, "bad_json")

	r = a.do("POST", "/discovery/ranges", map[string]any{"name": "lab", "cidr": "192.0.2.0/30"})
	e.expect(r, 201, "")
	rangeID := int64(r.body["id"].(float64))
	rangeKey := fmt.Sprint(rangeID)

	r = a.do("POST", "/discovery/rules", map[string]any{"name": "ssh", "range_id": rangeID, "ports": []int{22}, "package": "linux", "labels": map[string]string{"role": "server"}})
	e.expect(r, 201, "")
	ruleID := fmt.Sprint(int64(r.body["id"].(float64)))
	if r.body["range"] != "lab" || r.body["package"] != "linux" || r.body["enabled"] != true || r.body["hosts"] != 0.0 {
		t.Errorf("rule: %s", r.raw)
	}
	e.expect(a.do("POST", "/discovery/rules", map[string]any{"name": "ssh", "ports": []int{80}}), 409, "name_taken")

	// Nothing is created by writing a rule; a scan runs it, and the host names the rule.
	if hs := a.do("GET", "/hosts", nil); len(hs.list) != 0 {
		t.Fatalf("hosts before a scan: %s", hs.raw)
	}
	e.expect(a.do("POST", "/discovery/ranges/"+rangeKey+"/scan", nil), 202, "")
	if !runDiscovery(e) {
		t.Fatal("nothing was queued")
	}
	h := a.do("GET", "/hosts/web", nil)
	e.expect(h, 200, "")
	labels := h.body["labels"].(map[string]any)
	if h.body["package"] != "linux" || labels["role"] != "server" || labels["discovered_by"] != "ssh" {
		t.Errorf("the host: %s", h.raw)
	}
	for _, action := range []string{"discovery.rule_create", "discovery.rule_apply", "host.create"} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) == 0 {
			t.Errorf("no audit entry for %s", action)
		}
	}

	// The device: identification fields, the new highlight, and no incident.
	r = a.do("GET", "/discovery/devices", nil)
	d := r.body["devices"].([]any)[0].(map[string]any)
	did := fmt.Sprint(int64(d["id"].(float64)))
	if d["type"] != "server" || d["os"] != "linux" || d["name"] != "web.example.com" || d["rule"] != "ssh" || fmt.Sprint(d["edited"]) != "[]" || fmt.Sprint(d["ipv6"]) != "[]" || d["vendor"] != nil {
		t.Errorf("device: %v", d)
	}
	if d["new"] != false { // adding it as a host (by the rule) counts as opening it
		t.Errorf("still new after its host was made: %v", d)
	}
	nd := a.do("GET", "/discovery/new-devices", nil)
	e.expect(nd, 200, "")
	if got := nd.body["devices"].([]any); len(got) != 1 || got[0].(map[string]any)["address"] != "192.0.2.1" || got[0].(map[string]any)["new_at"] == nil {
		t.Errorf("new devices: %s", nd.raw)
	}
	e.expect(a.do("GET", "/discovery/new-devices?since=yesterday", nil), 400, "invalid_input")
	if got := a.do("GET", "/discovery/new-devices?since="+e.clock.Now().Add(time.Hour).UTC().Format(time.RFC3339), nil); len(got.body["devices"].([]any)) != 0 {
		t.Errorf("new devices from the future: %s", got.raw)
	}
	if inc := a.do("GET", "/incidents?state=all", nil); len(inc.list) != 0 {
		t.Errorf("a new device raised an incident: %s", inc.raw)
	}

	// Edits: validation, what is stored, the audit without the values, clearing.
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{}), 400, "invalid_input")
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"type": "toaster"}), 400, "invalid_choice")
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"name": strings.Repeat("x", 300)}), 400, "discovery_invalid_text")
	// A state that is refused refuses the whole request: the name written with it is not stored.
	e.expect(a.do("PATCH", "/discovery/devices/"+did, map[string]any{"name": "NAS", "state": "known "}), 400, "invalid_choice")
	var stored string
	if err := e.api.DB.Read().QueryRow(`SELECT name_edit FROM discovery_devices WHERE id = ?`, did).Scan(&stored); err != nil || stored != "" {
		t.Errorf("the name of a refused request was stored: %q, %v", stored, err)
	}
	e.expect(a.do("PATCH", "/discovery/devices/9999", map[string]any{"type": "nas"}), 404, "not_found")
	r = a.do("PATCH", "/discovery/devices/"+did, map[string]any{"vendor": "Acme Networks", "type": "nas", "seen": true})
	e.expect(r, 200, "")
	if r.body["vendor"] != "Acme Networks" || r.body["vendor_source"] != "edited" || r.body["type"] != "nas" || fmt.Sprint(r.body["edited"]) != "[vendor type]" {
		t.Errorf("edited: %s", r.raw)
	}
	if got := a.do("GET", "/audit?action=discovery.device_edit", nil); len(got.list) != 1 || strings.Contains(got.raw, "Acme") || !strings.Contains(got.raw, "vendor") {
		t.Errorf("edit audit: %s", got.raw)
	}
	r = a.do("PATCH", "/discovery/devices/"+did, map[string]any{"vendor": "", "type": ""})
	e.expect(r, 200, "")
	if r.body["vendor"] != nil || r.body["type"] != "server" || fmt.Sprint(r.body["edited"]) != "[]" {
		t.Errorf("cleared: %s", r.raw)
	}

	// Rules change and go; the hosts they made stay.
	rv := a.do("GET", "/discovery/rules", nil).body["rules"].([]any)[0].(map[string]any)
	if rv["hosts"] != 1.0 {
		t.Errorf("rule: %v", rv)
	}
	ver := fmt.Sprint(int64(rv["version"].(float64)))
	e.expect(a.do("PATCH", "/discovery/rules/"+ruleID, map[string]any{"enabled": false}), 428, "if_match_required")
	r = a.do("PATCH", "/discovery/rules/"+ruleID, map[string]any{"enabled": false, "range_id": nil, "vendor": "raspberry"}, "If-Match", ver)
	e.expect(r, 200, "")
	if r.body["enabled"] != false || r.body["range_id"] != nil || r.body["vendor"] != "raspberry" || r.body["package"] != "linux" {
		t.Errorf("changed: %s", r.raw)
	}
	e.expect(a.do("PATCH", "/discovery/rules/"+ruleID, map[string]any{"enabled": true}, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("DELETE", "/discovery/rules/"+ruleID, nil, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("DELETE", "/discovery/rules/"+ruleID, nil, "If-Match", versionOf(r)), 204, "")
	e.expect(a.do("GET", "/hosts/web", nil), 200, "")
	for _, action := range []string{"discovery.rule_update", "discovery.rule_delete"} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) == 0 {
			t.Errorf("no audit entry for %s", action)
		}
	}
}

// fakeAgentLink stands for the agents of the server (spec 070): who can scan now, and what they report.
type fakeAgentLink struct{ online map[string]bool }

func (f fakeAgentLink) CanScan(host string) bool { return f.online[host] }

func (fakeAgentLink) RunScan(_ context.Context, _ string, job agentproto.ScanJob, _ func(done, total int)) (agentproto.ScanReport, error) {
	return agentproto.ScanReport{ID: job.ID, State: agentproto.ScanDone, Devices: []agentproto.ScanDevice{{Address: "192.0.2.1", MAC: "aa:bb:cc:00:00:01", Ports: []int{22}}}}, nil
}

// A range can be given to an agent whose host is inside it; one too old, or elsewhere, is refused; a
// scan of an agent that is away is skipped, not queued; and the server never scans it.
func TestDiscoveryAgentRanges(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	net := e.api.Discovery.Scanner.Net.(*fakeDiscoveryNet)
	link := fakeAgentLink{online: map[string]bool{"edge": true}}
	e.api.Discovery.Agents = link
	for name, addr := range map[string]string{"edge": "192.0.2.10", "old": "192.0.2.11", "far": "198.51.100.5"} {
		e.expect(a.do("POST", "/hosts", map[string]any{"name": name, "address": addr}), 201, "")
		can := name != "old"
		err := e.api.Discovery.Store.DB.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(context.Background(), `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, can_scan)
				VALUES ((SELECT id FROM hosts WHERE name = ?), ?, '2027-01-01T00:00:00Z', '0.3.0', 'amd64', '2026-11-16T12:00:00Z', ?)`, name, "serial-"+name, can)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Offered: the agents with an address inside the range; the old one says why it cannot be chosen.
	r := a.do("GET", "/discovery/agents?cidr=192.0.2.0/24", nil)
	e.expect(r, 200, "")
	agents, _ := r.body["agents"].([]any)
	if len(agents) != 2 {
		t.Fatalf("agents %s", r.raw)
	}
	edge, old := agents[0].(map[string]any), agents[1].(map[string]any)
	if edge["host"] != "edge" || edge["eligible"] != true || old["host"] != "old" || old["eligible"] != false || old["reason"] != "agent_too_old" {
		t.Errorf("agents %s", r.raw)
	}
	e.expect(a.do("GET", "/discovery/agents?cidr=nonsense", nil), 400, "discovery_invalid_cidr")

	// Refused: an old agent, one outside the range, a missing one.
	e.expect(a.do("POST", "/discovery/ranges", map[string]any{"name": "v", "cidr": "192.0.2.0/24", "scan_from": "agent", "agent": "old"}), 400, "discovery_agent_too_old")
	e.expect(a.do("POST", "/discovery/ranges", map[string]any{"name": "v", "cidr": "192.0.2.0/24", "scan_from": "agent", "agent": "far"}), 400, "discovery_agent_outside")
	e.expect(a.do("POST", "/discovery/ranges", map[string]any{"name": "v", "cidr": "192.0.2.0/24", "scan_from": "agent"}), 400, "discovery_agent_required")

	r = a.do("POST", "/discovery/ranges", map[string]any{"name": "vlan", "cidr": "192.0.2.0/24", "scan_from": "agent", "agent": "edge"})
	e.expect(r, 201, "")
	if r.body["scan_from"] != "agent" || r.body["agent"] != "edge" {
		t.Fatalf("range %s", r.raw)
	}
	id := fmt.Sprint(int64(r.body["id"].(float64)))
	version := versionOf(r)

	// Scan now: queued on the agent, never on the server.
	r = a.do("POST", "/discovery/ranges/"+id+"/scan", nil)
	e.expect(r, 202, "")
	if r.body["queued"] != true || r.body["skipped"] != nil {
		t.Fatalf("scan %s", r.raw)
	}
	if e.api.Discovery.RunNext(context.Background()) || net.probes.Load() != 0 {
		t.Fatal("the server scanned a range an agent scans")
	}
	st := a.do("GET", "/discovery/status", nil)
	if q, _ := st.body["queue"].([]any); len(q) != 1 || q[0].(map[string]any)["agent"] != "edge" {
		t.Errorf("status %s", st.raw)
	}
	var edgeID int64
	if err := e.api.Discovery.Store.DB.Read().QueryRow(`SELECT id FROM hosts WHERE name = 'edge'`).Scan(&edgeID); err != nil {
		t.Fatal(err)
	}
	if !e.api.Discovery.RunNextAgent(context.Background(), edgeID) {
		t.Fatal("nothing queued on the agent")
	}
	r = a.do("GET", "/discovery/devices", nil)
	devs, _ := r.body["devices"].([]any)
	if len(devs) != 1 || devs[0].(map[string]any)["scanned_by"] != "edge" || devs[0].(map[string]any)["mac"] != "aa:bb:cc:00:00:01" {
		t.Errorf("devices %s", r.raw)
	}

	// The agent goes away: the scan is skipped and shown, not queued.
	link.online["edge"] = false
	r = a.do("POST", "/discovery/ranges/"+id+"/scan", nil)
	e.expect(r, 202, "")
	if r.body["queued"] != false || r.body["skipped"] != "agent_offline" {
		t.Fatalf("scan %s", r.raw)
	}
	r = a.do("GET", "/discovery/ranges", nil)
	if rs, _ := r.body["ranges"].([]any); len(rs) != 1 || rs[0].(map[string]any)["last_skip_reason"] != "agent_offline" || rs[0].(map[string]any)["last_skip_at"] == nil {
		t.Errorf("ranges %s", r.raw)
	}

	// Back to the server: no agent needed, and an agent that is away does not matter.
	r = a.do("PATCH", "/discovery/ranges/"+id, map[string]any{"scan_from": "server"}, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["scan_from"] != "server" || r.body["agent"] != nil {
		t.Errorf("range %s", r.raw)
	}
}

// Spec 106: the addresses discovery never scans. Administrators only, every change audited, the
// refusals say what to write, a device already found leaves the list.
func TestDiscoveryExclusions(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("GET", "/discovery/exclusions", nil), 403, "forbidden")
	e.expect(op.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.7"}), 403, "forbidden")

	r := a.do("POST", "/discovery/ranges", map[string]any{"name": "lab", "cidr": "192.0.2.0/29"})
	e.expect(r, 201, "")
	if _, err := e.api.Discovery.Store.Upsert(context.Background(), int64(r.body["id"].(float64)), []discovery.Found{
		{Address: netip.MustParseAddr("192.0.2.2"), Ports: []int{22}}, {Address: netip.MustParseAddr("192.0.2.3"), Ports: []int{}}}); err != nil {
		t.Fatal(err)
	}

	// The three forms, kept as they are written once normalized.
	r = a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.2", "note": "a printer"})
	e.expect(r, 201, "")
	if r.body["kind"] != "address" || r.body["note"] != "a printer" || r.body["addresses"] != 1.0 {
		t.Errorf("address: %s", r.raw)
	}
	one := r.body
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.10 - 192.0.2.20"}), 201, "")
	r = a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.0/24"})
	e.expect(r, 201, "")
	if got := r.body["covers"].([]any); len(got) != 1 || got[0] != "lab" {
		t.Errorf("an entry over the whole range should name it: %s", r.raw)
	}
	whole := r.body
	if devs := a.do("GET", "/discovery/devices?show=all", nil).body["devices"].([]any); len(devs) != 0 {
		t.Errorf("the devices inside the entries are still listed: %v", devs)
	}

	// What is refused says what to write.
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{}), 400, "invalid_input")
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "web1"}), 400, "discovery_exclusion_invalid")
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.20-192.0.2.10"}), 400, "discovery_exclusion_order")
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "2001:db8::/32"}), 400, "discovery_exclusion_ipv6")
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.2"}), 400, "discovery_exclusion_taken")
	e.expect(a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.9", "color": "red"}), 400, "bad_json")

	// The list, changing, the stale version, removing.
	list := a.do("GET", "/discovery/exclusions", nil)
	e.expect(list, 200, "")
	if got := list.body["exclusions"].([]any); len(got) != 3 || list.body["max"] != 256.0 {
		t.Errorf("list: %s", list.raw)
	}
	id := fmt.Sprint(int64(one["id"].(float64)))
	ver := fmt.Sprint(int64(one["version"].(float64)))
	r = a.do("PATCH", "/discovery/exclusions/"+id, map[string]any{"note": "the lab printer"}, "If-Match", ver)
	e.expect(r, 200, "")
	e.expect(a.do("PATCH", "/discovery/exclusions/"+id, map[string]any{"note": "again"}, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("PATCH", "/discovery/exclusions/"+id, map[string]any{"entry": "nope"}, "If-Match", versionOf(r)), 400, "discovery_exclusion_invalid")
	e.expect(a.do("PATCH", "/discovery/exclusions/9999", map[string]any{"note": "x"}, "If-Match", "1"), 404, "not_found")
	e.expect(a.do("DELETE", "/discovery/exclusions/"+id, nil, "If-Match", ver), 409, "version_conflict")
	e.expect(a.do("DELETE", "/discovery/exclusions/"+id, nil, "If-Match", versionOf(r)), 204, "")
	e.expect(a.do("DELETE", "/discovery/exclusions/"+fmt.Sprint(int64(whole["id"].(float64))), nil, "If-Match", fmt.Sprint(int64(whole["version"].(float64)))), 204, "")

	// A range shows how many of its addresses are left alone.
	rg := a.do("GET", "/discovery/ranges", nil).body["ranges"].([]any)[0].(map[string]any)
	if rg["excluded"] != 0.0 {
		t.Errorf("the range: %v", rg)
	}
	for _, action := range []string{"discovery.exclusion_create", "discovery.exclusion_update", "discovery.exclusion_delete"} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) == 0 {
			t.Errorf("no audit entry for %s: %s", action, strings.TrimSpace(got.raw))
		}
	}
}

// A change that changes nothing is answered with the entry as it is: the version stays, nothing is
// recorded in the audit log.
func TestAPatchOfAnExclusionThatChangesNothingTouchesNothing(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/discovery/exclusions", map[string]any{"entry": "192.0.2.2", "note": "a printer"})
	e.expect(r, 201, "")
	id := fmt.Sprint(int64(r.body["id"].(float64)))
	ver := fmt.Sprint(int64(r.body["version"].(float64)))
	audited := len(a.do("GET", "/audit?action=discovery.exclusion_update", nil).list)
	for _, body := range []map[string]any{{}, {"note": "a printer"}, {"entry": "192.0.2.2", "note": "a printer"}} {
		got := a.do("PATCH", "/discovery/exclusions/"+id, body, "If-Match", ver)
		e.expect(got, 200, "")
		if versionOf(got) != ver || fmt.Sprint(int64(got.body["version"].(float64))) != ver || got.body["entry"] != "192.0.2.2" {
			t.Errorf("%v changed the entry: %s (ETag %s)", body, got.raw, versionOf(got))
		}
	}
	if n := len(a.do("GET", "/audit?action=discovery.exclusion_update", nil).list); n != audited {
		t.Errorf("%d audit entries for changes that changed nothing", n-audited)
	}
	got := a.do("PATCH", "/discovery/exclusions/"+id, map[string]any{"note": "the lab printer"}, "If-Match", ver)
	e.expect(got, 200, "")
	if fmt.Sprint(int64(got.body["version"].(float64))) == ver {
		t.Error("a real change did not bump the version")
	}
}
