// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func listeners(ls ...agentproto.Listener) *agentproto.ListenerReport {
	return &agentproto.ListenerReport{Version: agentproto.PortReportVersion, Listeners: ls}
}

// Spec 087, part 2: a host's ports and firewall, the health items made from them, accepting a port
// (an operator's write, audited), and what a viewer may not do.
func TestHostPortsAndAccepting(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	web := admin.do("GET", "/hosts/web1", nil)
	e.expect(admin.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", versionOf(web)), 200, "")
	e.expect(admin.do("GET", "/hosts/nobody/ports", nil), 404, "")

	r := admin.do("GET", "/hosts/web1/ports", nil)
	e.expect(r, 200, "")
	if r.body["has_report"] != false || r.body["probe"] != true || r.body["firewall"] != nil || len(r.body["listeners"].([]any)) != 0 {
		t.Fatalf("a host that reported nothing: %v", r.body)
	}
	// The baseline, then a new port.
	tcp := func(port int, addr string) agentproto.Listener {
		return agentproto.Listener{Proto: "tcp", Addr: addr, Port: port, Process: "app"}
	}
	ctx := t.Context()
	if err := e.api.Ports.SaveListeners(ctx, "web1", listeners(tcp(22, "0.0.0.0"))); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(60e9)
	if err := e.api.Ports.SaveListeners(ctx, "web1", listeners(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"), tcp(8080, "::"),
		agentproto.Listener{Proto: "tcp", Addr: "127.0.0.1", Port: 6379}, agentproto.Listener{Proto: "tcp", Addr: "0.0.0.0", Port: 8088, Process: "docker-proxy"})); err != nil {
		t.Fatal(err)
	}
	r = admin.do("GET", "/hosts/web1/ports", nil)
	e.expect(r, 200, "")
	ls := r.body["listeners"].([]any)
	if r.body["has_report"] != true || len(ls) != 5 {
		t.Fatalf("%v", r.body)
	}
	var docker, newPorts int
	for _, x := range ls {
		l := x.(map[string]any)
		if l["docker"] == true {
			docker++
			if l["port"] != float64(8088) {
				t.Errorf("docker flag on %v", l)
			}
		}
		if l["new"] == true {
			newPorts++
		}
	}
	if docker != 1 || newPorts != 3 {
		t.Errorf("docker %d, new %d in %v", docker, newPorts, ls)
	}

	// Accepting: an operator, audited; a viewer may not; an unknown port is refused, and a port only
	// the host itself reaches can be accepted (#418).
	path := "/hosts/web1/ports/tcp/8080/accepted"
	e.expect(admin.do("PUT", path, map[string]any{"accepted": true}), 204, "")
	var accepted int
	for _, x := range admin.do("GET", "/hosts/web1/ports", nil).body["listeners"].([]any) {
		if l := x.(map[string]any); l["accepted"] == true && l["port"] == float64(8080) && l["new"] == false {
			accepted++
		}
	}
	if accepted != 2 {
		t.Errorf("accepted rows %d, want both addresses of the port", accepted)
	}
	e.expect(admin.do("PUT", "/hosts/web1/ports/tcp/6379/accepted", map[string]any{"accepted": true}), 204, "")
	e.expect(admin.do("PUT", "/hosts/web1/ports/tcp/6379/accepted", map[string]any{"accepted": false}), 204, "")
	e.expect(admin.do("PUT", "/hosts/web1/ports/tcp/9999/accepted", map[string]any{"accepted": true}), 404, "")
	e.expect(admin.do("PUT", "/hosts/web1/ports/sctp/8080/accepted", map[string]any{"accepted": true}), 400, "")
	e.expect(admin.do("PUT", path, map[string]any{}), 400, "")
	e.expect(admin.do("PUT", "/hosts/nobody/ports/tcp/8080/accepted", map[string]any{"accepted": true}), 404, "")
	e.expect(admin.do("PUT", path, map[string]any{"accepted": false}), 204, "")
	e.expect(admin.do("PUT", path, map[string]any{"accepted": false}), 204, "") // already so: no second entry
	entries := admin.do("GET", "/audit?action=host.port_accept", nil)
	e.expect(entries, 200, "")
	// tcp/8080 and tcp/6379, once each.
	if n := len(entries.list); n != 2 {
		t.Errorf("%d audit entries for accepting, want 2: %v", n, entries.list)
	}
	if n := len(admin.do("GET", "/audit?action=host.port_unaccept", nil).list); n != 2 {
		t.Errorf("%d audit entries for undoing, want 2", n)
	}
}

// The health list counts the ports, and leaves the firewall item out until a report comes.
func TestHostHealthHasPortsAndFirewall(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	web := admin.do("GET", "/hosts/web1", nil)
	e.expect(admin.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", versionOf(web)), 200, "")
	sqlExec(e, `INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at)
		SELECT id, 'abc', '2030-01-01T00:00:00Z', 'amd64', '2026-01-01T00:00:00Z' FROM hosts WHERE name = 'web1'`)
	writeSources(e, "web1", "taint", "ok", "listeners", "ok", "firewall", "ok")
	ctx := t.Context()
	l := func(port int) agentproto.Listener {
		return agentproto.Listener{Proto: "tcp", Addr: "0.0.0.0", Port: port}
	}
	if err := e.api.Ports.SaveListeners(ctx, "web1", listeners(l(22))); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(60e9)
	if err := e.api.Ports.SaveListeners(ctx, "web1", listeners(l(22), l(8080))); err != nil {
		t.Fatal(err)
	}
	fw := &agentproto.FirewallReport{Version: agentproto.PortReportVersion, Services: []agentproto.FirewallService{{Name: "ufw", State: "active"}},
		Files: []agentproto.FirewallFile{{Path: "/etc/ufw/user.rules", Hash: "0123456789abcdef", Rules: 3}}}
	if err := e.api.Ports.SaveFirewall(ctx, "web1", fw); err != nil {
		t.Fatal(err)
	}
	r := admin.do("GET", "/hosts/web1/health", nil)
	e.expect(r, 200, "")
	byID := map[string]map[string]any{}
	for _, x := range r.body["items"].([]any) {
		it := x.(map[string]any)
		byID[it["id"].(string)] = it
	}
	ports, firewall := byID["ports"], byID["firewall"]
	if ports == nil || ports["state"] != "note" || ports["value"].(map[string]any)["listening"] != float64(2) || ports["value"].(map[string]any)["new"] != float64(1) {
		t.Errorf("ports %v", ports)
	}
	if firewall == nil || firewall["state"] != "ok" || firewall["value"].(map[string]any)["active"] != true {
		t.Errorf("firewall %v", firewall)
	}
}
