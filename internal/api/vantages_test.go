// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// Spec 092: a check's vantages through the API, and the agents the editor may offer.
func TestCheckVantagesAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	policies := map[string]string{
		"edge": `{"state":"on","path":"/etc/epiak/vantage.yaml","targets":["192.0.2.0/24"],"ports":[443],"kinds":["tcp","http"],"allow":{},"runs_per_minute":30}`,
		"bad":  `{"state":"ignored","path":"/etc/epiak/vantage.yaml","reason":"@group_writable|/etc/epiak/vantage.yaml","allow":{}}`,
		"none": "",
	}
	for name, pol := range policies {
		e.expect(a.do("POST", "/hosts", map[string]any{"name": name, "address": "192.0.2.10"}), 201, "")
		err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(context.Background(), `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, can_probe, probe_policy)
				VALUES ((SELECT id FROM hosts WHERE name = ?), ?, '2027-01-01T00:00:00Z', '0.3.0', 'amd64', '2026-11-29T12:00:00Z', ?, ?)`, name, "serial-"+name, name != "none", pol)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.4"}), 201, "")

	r := a.do("GET", "/agents/vantages", nil)
	e.expect(r, 200, "")
	got := map[string]string{}
	for _, v := range r.list {
		m := v.(map[string]any)
		got[m["host"].(string)] = fmt.Sprint(m["eligible"], "/", m["reason"])
		if m["host"] == "bad" && m["file_reason"] == "" {
			t.Errorf("an ignored file says nothing: %v", m)
		}
	}
	if got["edge"] != "true/<nil>" || got["bad"] != "false/ignored" || got["none"] != "false/agent_too_old" {
		t.Errorf("vantage agents %v", got)
	}

	// Refused vantages.
	base := map[string]any{"host": "web1", "name": "web", "type": "tcp", "params": map[string]any{"port": 443}}
	with := func(v ...any) map[string]any {
		m := map[string]any{}
		for k, x := range base {
			m[k] = x
		}
		if v == nil {
			v = []any{} // an empty list, not null: null keeps the default
		}
		m["vantages"] = v
		return m
	}
	e.expect(a.do("POST", "/checks", with()), 400, "vantage_required")
	e.expect(a.do("POST", "/checks", with("agent:bad")), 400, "vantage_agent_off")
	e.expect(a.do("POST", "/checks", with("agent:none")), 400, "vantage_agent_too_old")
	e.expect(a.do("POST", "/checks", with("agent:ghost")), 400, "vantage_agent_unknown")

	// Created from the server and edge, rule any; a target outside edge's scope is a warning.
	in := with("server", "agent:edge")
	in["vantage_rule"] = "any"
	in["params"] = map[string]any{"address": "198.51.100.4", "port": 443}
	r = a.do("POST", "/checks", in)
	e.expect(r, 201, "")
	if fmt.Sprint(r.body["vantages"]) != "[server agent:edge]" || r.body["vantage_rule"] != "any" {
		t.Errorf("stored %s", r.raw)
	}
	warn, _ := r.body["vantage_warnings"].([]any)
	if len(warn) != 1 || warn[0].(map[string]any)["code"] != "vantage_outside_scope" {
		t.Errorf("warnings %s", r.raw)
	}
	// A check from the server alone has the default, and no warnings.
	base["name"] = "web-plain"
	r = a.do("POST", "/checks", base)
	e.expect(r, 201, "")
	if fmt.Sprint(r.body["vantages"]) != "[server]" || r.body["vantage_rule"] != "all" || r.body["vantage_warnings"] != nil {
		t.Errorf("default %s", r.raw)
	}
}
