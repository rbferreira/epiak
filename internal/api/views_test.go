// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"testing"
)

// TestSavedViews: a viewer saves, renames and deletes their own views; nobody else sees them, the
// name is unique per person, a stale version is refused, and a read-only token cannot change them
// (spec 047, US1 to US3).
func TestSavedViews(t *testing.T) {
	e, admin, _ := liveEnv(t)
	for _, u := range []string{"vera", "otto"} {
		e.expect(admin.do("POST", "/users", map[string]any{"username": u, "password": newPassword, "role": "viewer"}), 201, "")
	}
	vera, otto := e.client(), e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	e.expect(otto.login("otto", newPassword), 200, "")

	r := vera.do("POST", "/me/views", map[string]any{"name": "prod databases", "search": "db", "label": "env=prod"})
	e.expect(r, 201, "")
	prod := int64(r.body["id"].(float64))
	version := int64(r.body["version"].(float64))
	e.expect(vera.do("POST", "/me/views", map[string]any{"name": "prod databases", "search": "x"}), 409, "view_name_taken")
	e.expect(vera.do("POST", "/me/views", map[string]any{"name": "bad label", "label": "=prod"}), 400, "invalid_input")
	e.expect(vera.do("POST", "/me/views", map[string]any{"name": "nothing", "search": "", "label": ""}), 400, "invalid_input")
	e.expect(vera.do("POST", "/me/views", map[string]any{"name": "team", "label": "team=ops"}), 201, "")

	if r := vera.do("GET", "/me/views", nil); len(r.list) != 2 {
		t.Fatalf("vera's views: %v", r.list)
	}
	if r := otto.do("GET", "/me/views", nil); len(r.list) != 0 {
		t.Errorf("otto sees vera's views: %v", r.list)
	}

	id := strconv.FormatInt(prod, 10)
	e.expect(otto.do("PATCH", "/me/views/"+id, map[string]any{"name": "mine"}, "If-Match", "1"), 404, "not_found")
	e.expect(vera.do("PATCH", "/me/views/"+id, map[string]any{"name": "team"}, "If-Match", strconv.FormatInt(version, 10)), 409, "view_name_taken")
	r = vera.do("PATCH", "/me/views/"+id, map[string]any{"name": "production"}, "If-Match", strconv.FormatInt(version, 10))
	e.expect(r, 200, "")
	version = int64(r.body["version"].(float64))
	if r.body["search"] != "db" || r.body["label"] != "env=prod" {
		t.Errorf("rename changed the filter: %v", r.body)
	}
	e.expect(vera.do("PATCH", "/me/views/"+id, map[string]any{"name": "again"}, "If-Match", "1"), 412, "version_conflict")

	ro := vera.do("POST", "/tokens", map[string]any{"name": "ro", "scope": "read"})
	e.expect(ro, 201, "")
	readOnly := e.client()
	readOnly.token, _ = ro.body["value_once"].(string)
	if r := readOnly.do("GET", "/me/views", nil); len(r.list) != 2 {
		t.Errorf("read token lists: %v", r.list)
	}
	e.expect(readOnly.do("POST", "/me/views", map[string]any{"name": "x", "search": "x"}), 403, "forbidden")
	e.expect(readOnly.do("DELETE", "/me/views/"+id, nil, "If-Match", strconv.FormatInt(version, 10)), 403, "forbidden")

	e.expect(vera.do("DELETE", "/me/views/"+id, nil, "If-Match", strconv.FormatInt(version, 10)), 204, "")
	if r := vera.do("GET", "/me/views", nil); len(r.list) != 1 {
		t.Errorf("after delete: %v", r.list)
	}
}
