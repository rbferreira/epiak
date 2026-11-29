// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// The colours of labels (spec 021): anyone signed in reads them with the pairs in use, only an
// administrator changes one, and what is refused says why.
func TestLabelColors(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1", "labels": map[string]string{"env": "prod", "projeto": "shop"}}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web2", "address": "192.0.2.2", "labels": map[string]string{"env": "prod"}}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")

	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "prod", "color": "violet"}), 200, "")
	// A colour for a pair nothing carries is kept, with a count of zero.
	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "old", "color": "teal"}), 200, "")

	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	r := viewer.do("GET", "/labels", nil)
	e.expect(r, 200, "")
	if p, _ := r.body["palette"].([]any); len(p) != 10 || p[0] != "blue" {
		t.Errorf("palette %v", r.body["palette"])
	}
	colour, count := map[string]string{}, map[string]float64{}
	for _, x := range r.body["labels"].([]any) {
		m := x.(map[string]any)
		pair := m["key"].(string) + "=" + m["value"].(string)
		colour[pair], count[pair] = m["color"].(string), m["count"].(float64)
	}
	for pair, want := range map[string]float64{"env=prod": 2, "projeto=shop": 1, "env=old": 0} {
		if n, ok := count[pair]; !ok || n != want {
			t.Errorf("%s carried by %v (listed: %v), want %v", pair, n, ok, want)
		}
	}
	if colour["env=prod"] != "violet" || colour["env=old"] != "teal" || colour["projeto=shop"] != "" {
		t.Errorf("colours: %v", colour)
	}

	// Who may change one.
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(viewer.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "prod", "color": "blue"}), 403, "forbidden")
	e.expect(op.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "prod", "color": "blue"}), 403, "forbidden")
	if r := op.do("GET", "/labels", nil); r.status != 200 {
		t.Errorf("an operator reads the colours: %d", r.status)
	}

	// What is refused, and the rule in the message.
	r = a.do("PUT", "/label-colors", map[string]any{"key": "my-key", "value": "x", "color": "blue"})
	e.expect(r, 400, "invalid_label_name")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "letters, digits and _") {
		t.Errorf("the message does not state the rule: %q", msg)
	}
	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "host", "value": "x", "color": "blue"}), 400, "reserved_label")
	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "env", "value": " ", "color": "blue"}), 400, "invalid_label_value")
	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "prod", "color": "red"}), 400, "invalid_label_color")

	// An empty colour clears it, and the change is in the audit log.
	e.expect(a.do("PUT", "/label-colors", map[string]any{"key": "env", "value": "old", "color": ""}), 200, "")
	for _, x := range a.do("GET", "/labels", nil).body["labels"].([]any) {
		if m := x.(map[string]any); m["value"] == "old" {
			t.Errorf("a cleared colour of an unused pair is still listed: %v", m)
		}
	}
	var n int
	if err := e.api.DB.Read().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM audit_log WHERE action = 'label_color.set'`).Scan(&n); err != nil || n != 3 {
		t.Errorf("audited %d (%v), want 3", n, err)
	}
}

// A host's list carries what it runs on, for the Hosts table (spec 021).
func TestHostListCarriesRunsOn(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	for _, n := range []string{"node", "vm"} {
		e.expect(a.do("POST", "/hosts", map[string]any{"name": n, "address": "192.0.2.1"}), 201, "")
	}
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hosts SET proxmox_parent = 'node' WHERE name = 'vm'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, x := range a.do("GET", "/hosts", nil).list {
		m := x.(map[string]any)
		got[m["name"].(string)] = m["runs_on"]
	}
	if got["vm"] != "node" || got["node"] != "" {
		t.Errorf("runs_on %v", got)
	}
}
