// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Spec 064: dependencies suggested from traffic.

func TestDependencySuggestions(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web-01", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db-01", "address": "192.0.2.20"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "cache-01", "address": "192.0.2.30"}), 201, "")
	e.api.Traffic.Observe("web-01", []agentproto.Connection{
		{Remote: "192.0.2.20", Port: 5432, Max: 4}, {Remote: "192.0.2.30", Port: 6379, Max: 2}})

	r := a.do("GET", "/hosts/web-01/dependency-suggestions", nil)
	if r.status != 200 || len(r.list) != 2 {
		t.Fatalf("suggestions: %d %v", r.status, r.raw)
	}
	e.expect(a.do("GET", "/hosts/nope/dependency-suggestions", nil), 404, "not_found")

	// Accepting adds the dependency and audits it as a host change from traffic.
	e.expect(a.do("POST", "/hosts/web-01/dependency-suggestions/accept", map[string]any{"target": "db-01"}), 204, "")
	r = a.do("GET", "/hosts/web-01", nil)
	if deps, _ := r.body["depends_on"].([]any); len(deps) != 1 || deps[0] != "db-01" {
		t.Fatalf("depends_on: %v", r.body["depends_on"])
	}
	r = a.do("GET", "/audit?action=host.update", nil)
	if len(r.list) != 1 {
		t.Fatalf("audit: %v", r.raw)
	}
	if d, _ := r.list[0].(map[string]any)["detail"].(map[string]any); d["source"] != "traffic" || d["added"] != "db-01" {
		t.Errorf("audit detail: %v", d)
	}
	// Only a target that is suggested can be accepted (already added, or never seen).
	e.expect(a.do("POST", "/hosts/web-01/dependency-suggestions/accept", map[string]any{"target": "db-01"}), 404, "not_found")
	e.expect(a.do("POST", "/hosts/db-01/dependency-suggestions/accept", map[string]any{"target": "web-01"}), 404, "not_found")

	// Dismissing hides the pair and is audited.
	e.expect(a.do("POST", "/hosts/web-01/dependency-suggestions/dismiss", map[string]any{"target": "cache-01"}), 204, "")
	e.expect(a.do("POST", "/hosts/web-01/dependency-suggestions/dismiss", map[string]any{"target": "ghost"}), 404, "not_found")
	if r = a.do("GET", "/hosts/web-01/dependency-suggestions", nil); len(r.list) != 0 {
		t.Errorf("after both: %v", r.raw)
	}
	if r = a.do("GET", "/audit?action=host.dependency_dismiss", nil); len(r.list) != 1 {
		t.Errorf("dismiss audit: %v", r.raw)
	}
}

func TestSuggestionsAreForAdmins(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web-01", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db-01", "address": "192.0.2.20"}), 201, "")
	e.api.Traffic.Observe("web-01", []agentproto.Connection{{Remote: "192.0.2.20", Port: 5432, Max: 1}})
	anon := e.client()
	e.expect(anon.do("POST", "/hosts/web-01/dependency-suggestions/accept", map[string]any{"target": "db-01"}), 401, "")
	if r := a.do("GET", "/hosts/web-01", nil); len(r.body["depends_on"].([]any)) != 0 {
		t.Error("nothing is added without an admin's request")
	}
}
