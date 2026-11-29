// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

// TestAuditViews: the audit screen's views and counts (spec 079). Signing in is a sign-in, adding a
// host is a person's change.
func TestAuditViews(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")

	people := a.do("GET", "/audit?view=people", nil)
	e.expect(people, 200, "")
	for _, x := range people.list {
		if x.(map[string]any)["action"] == "login" {
			t.Errorf("a sign-in in people: %v", people.list)
		}
	}
	if got := a.do("GET", "/audit?view=people&q=WEB1", nil); len(got.list) != 1 {
		t.Errorf("search: %v", got.list)
	}
	if got := a.do("GET", "/audit?view=sign_ins&q=nothing-like-this&q_actions=login", nil); len(got.list) == 0 {
		t.Errorf("q_actions: %v", got.list)
	}
	e.expect(a.do("GET", "/audit?view=nobody", nil), 400, "invalid_input")

	c := a.do("GET", "/audit/counts", nil)
	e.expect(c, 200, "")
	n := func(k string) float64 { v, _ := c.body[k].(float64); return v }
	if n("sign_ins") < 1 || n("people") < 1 || n("all") != n("people")+n("epiak")+n("sign_ins") {
		t.Errorf("counts: %v", c.body)
	}
	e.expect(a.do("GET", "/audit/counts?since=yesterday", nil), 400, "invalid_input")
}
