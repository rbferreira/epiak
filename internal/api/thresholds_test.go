// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/thresholds"
)

// A host's own values for a threshold through the API (spec 005, FR-005).
func TestThresholdOverrides(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	if err := e.api.Thresholds.Define(context.Background(), thresholds.Definition{Package: "linux", Name: "filesystem_used", Expr: "up", Op: ">",
		Unit: thresholds.Percent, Value: 90, ForS: 300, Severity: "medium"}); err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, x := range a.do("GET", "/thresholds", nil).list {
		if m := x.(map[string]any); m["name"] == "filesystem_used" {
			id = int64(m["id"].(float64))
		}
	}
	path := fmt.Sprintf("/thresholds/%d/hosts/db1", id)
	e.expect(a.do("GET", path, nil), 404, "not_found") // no such host yet
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.5"}), 201, "")
	r := a.do("GET", path, nil)
	if r.status != 200 || r.body["own"] != false || r.body["value"] != 90.0 {
		t.Fatalf("package values: %d %v", r.status, r.body)
	}
	r = a.do("PUT", path, map[string]any{"value": 98}, "If-Match", "0")
	if r.status != 200 || r.body["own"] != true || r.body["value"] != 98.0 || r.body["for_s"] != 300.0 || r.header.Get("ETag") != "1" {
		t.Fatalf("own values: %d %v", r.status, r.body)
	}
	e.expect(a.do("PUT", path, map[string]any{"severity": "loud"}, "If-Match", "1"), 400, "invalid_input")
	e.expect(a.do("PUT", path, map[string]any{"value": 97}, "If-Match", "7"), 409, "version_conflict")
	e.expect(a.do("DELETE", path, nil, "If-Match", "1"), 204, "")
	if r := a.do("GET", path, nil); r.body["own"] != false {
		t.Errorf("after delete: %v", r.body)
	}
	viewer := e.client()
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("PUT", path, map[string]any{"value": 1}, "If-Match", "0"), 403, "forbidden")
}
