// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
)

// Alert rules written in PromQL (spec 062): validated on save, audited, apart from the thresholds.
func TestAlertRules(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	rule := map[string]any{"name": "High load", "expr": "node_load1 > 8", "for_s": 120, "severity": "high",
		"labels": map[string]any{"team": "infra"}}

	// An expression that does not parse is refused, and nothing is stored.
	bad := map[string]any{"name": "Broken", "expr": "node_load1 >", "severity": "high"}
	e.expect(a.do("POST", "/alert-rules", bad), 400, "rule_expr_invalid")
	if r := a.do("GET", "/alert-rules", nil); len(r.list) != 0 {
		t.Fatalf("stored after a refusal: %v", r.list)
	}
	e.expect(a.do("POST", "/alert-rules", map[string]any{"name": "x", "expr": "up", "severity": "loud"}), 400, "invalid_input")

	// The check says how many series the expression returns now.
	r := a.do("POST", "/alert-rules/check", map[string]any{"expr": "node_load1 > 8"})
	if r.status != 200 || r.body["series"] != 0.0 {
		t.Fatalf("check: %d %v", r.status, r.body)
	}
	e.expect(a.do("POST", "/alert-rules/check", map[string]any{"expr": "sum("}), 400, "rule_expr_invalid")

	r = a.do("POST", "/alert-rules", rule)
	if r.status != 201 || r.body["name"] != "High load" || r.body["enabled"] != true || r.body["check"] == nil || r.header.Get("ETag") != "1" {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	id := int64(r.body["id"].(float64))
	e.expect(a.do("POST", "/alert-rules", rule), 409, "name_taken")

	path := fmt.Sprintf("/alert-rules/%d", id)
	r = a.do("PATCH", path, map[string]any{"enabled": false, "for_s": 60}, "If-Match", "1")
	if r.status != 200 || r.body["enabled"] != false || r.body["for_s"] != 60.0 || r.header.Get("ETag") != "2" {
		t.Fatalf("update: %d %v", r.status, r.body)
	}
	e.expect(a.do("PATCH", path, map[string]any{"enabled": true}, "If-Match", "1"), 409, "version_conflict")
	e.expect(a.do("PATCH", path, map[string]any{"expr": "up =="}, "If-Match", "2"), 400, "rule_expr_invalid")
	e.expect(a.do("PATCH", path, map[string]any{"enabled": true}, ""), 428, "if_match_required")

	// Package thresholds do not list it.
	if r := a.do("GET", "/thresholds", nil); len(r.list) != 0 {
		t.Errorf("thresholds: %v", r.list)
	}

	viewer := e.client()
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", "/alert-rules", nil), 200, "")
	e.expect(viewer.do("POST", "/alert-rules", rule), 403, "forbidden")
	e.expect(viewer.do("DELETE", path, nil), 403, "forbidden")

	e.expect(a.do("DELETE", path, nil), 204, "")
	e.expect(a.do("GET", path, nil), 404, "not_found")
	e.expect(a.do("DELETE", path, nil), 404, "not_found")

	for _, action := range []string{"rule.create", "rule.update", "rule.delete"} {
		var n int
		if err := e.api.DB.Read().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil || n != 1 {
			t.Errorf("audit %s: %d, %v", action, n, err)
		}
	}
}
