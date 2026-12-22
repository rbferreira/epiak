// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

// TestCreateHostWithPackage: a host created with a package has it, one created with a package that
// does not exist, or with a host check that cannot exist yet, is refused whole (review of
// 2026-12-22, finding 2).
func TestCreateHostWithPackage(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1", "package": "linux"})
	e.expect(r, 201, "")
	if r.body["package"] != "linux" || r.body["package_chosen_by"] != "admin" {
		t.Fatalf("created: %v", r.body)
	}
	r = a.do("POST", "/hosts", map[string]any{"name": "web2", "address": "192.0.2.2", "package": nil})
	e.expect(r, 201, "")
	if r.body["package"] != nil || r.body["package_chosen_by"] != "admin" {
		t.Fatalf("no package, chosen: %v", r.body)
	}
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web3", "address": "192.0.2.3", "package": "freebsd"}), 422, "invalid_choice")
	e.expect(a.do("GET", "/hosts/web3", nil), 404, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web4", "address": "192.0.2.4", "host_check": "http"}), 400, "invalid_input")
	e.expect(a.do("GET", "/hosts/web4", nil), 404, "")
}

// TestUpdateHostWithBadPackageChangesNothing: a PATCH whose package is refused leaves the other
// fields as they were, and the host enabled (review of 2026-12-22, finding 3).
func TestUpdateHostWithBadPackageChangesNothing(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1"}), 201, "")
	before := a.do("GET", "/hosts/web1", nil)
	version := before.header.Get("ETag")
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"labels": map[string]string{"env": "x"}, "disabled": true, "package": "linx"}, "If-Match", version), 422, "invalid_choice")
	after := a.do("GET", "/hosts/web1", nil)
	if after.header.Get("ETag") != version || after.body["disabled"] != false || len(after.body["labels"].(map[string]any)) != 0 {
		t.Fatalf("the host changed: %v (version %s)", after.body, after.header.Get("ETag"))
	}
	// Both together, valid: one change.
	r := a.do("PATCH", "/hosts/web1", map[string]any{"labels": map[string]string{"env": "x"}, "package": "linux"}, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["package"] != "linux" || r.body["labels"].(map[string]any)["env"] != "x" {
		t.Fatalf("both: %v", r.body)
	}
}
