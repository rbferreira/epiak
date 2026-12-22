// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"
)

// landStatuses says what the check scheduler found out about where checks connect.
type landStatuses struct {
	noStatuses
	ips map[int64]string
}

func (l landStatuses) Landings() map[int64]string { return l.ips }

// TestChecksSayWhereTheyLand: a check whose runs connect to another host's address says so
// (spec 116, FR-030), in its own page and in the list; one that lands on its own host, or on no
// host, says nothing.
func TestChecksSayWhereTheyLand(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web2", "address": "192.0.2.20"}), 201, "")
	ids := map[string]int64{}
	for _, name := range []string{"site", "home", "away"} {
		r := a.do("POST", "/checks", map[string]any{"host": "web1", "name": name, "type": "tcp",
			"params": map[string]any{"address": "web2.example.com", "port": 443}})
		e.expect(r, 201, "")
		ids[name] = int64(r.body["id"].(float64))
	}
	// Before anything is known, nothing is said.
	if r := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil); r.body["lands_on"] != nil {
		t.Fatalf("lands_on without a landing: %v", r.body["lands_on"])
	}
	e.api.Checks = landStatuses{ips: map[int64]string{ids["site"]: "192.0.2.20", ids["home"]: "192.0.2.10", ids["away"]: "198.51.100.7"}}
	if r := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil); r.body["lands_on"] != "web2" {
		t.Errorf("site: lands_on %v, want web2", r.body["lands_on"])
	}
	for _, name := range []string{"home", "away"} {
		if r := a.do("GET", fmt.Sprintf("/checks/%d", ids[name]), nil); r.body["lands_on"] != nil {
			t.Errorf("%s: lands_on %v, want none", name, r.body["lands_on"])
		}
	}
	// A save answers with the same line the page shows (review of 2026-12-22, finding 16).
	site := a.do("GET", fmt.Sprintf("/checks/%d", ids["site"]), nil)
	if r := a.do("PATCH", fmt.Sprintf("/checks/%d", ids["site"]), map[string]any{"severity": "high"}, "If-Match", site.header.Get("ETag")); r.status != 200 || r.body["lands_on"] != "web2" {
		t.Errorf("PATCH: %d lands_on %v, want web2", r.status, r.body["lands_on"])
	}
	r := a.do("GET", "/checks?host=web1", nil)
	for _, item := range r.list {
		c := item.(map[string]any)
		want := any(nil)
		if int64(c["id"].(float64)) == ids["site"] {
			want = "web2"
		}
		if c["lands_on"] != want {
			t.Errorf("list: check %v lands_on %v, want %v", c["name"], c["lands_on"], want)
		}
	}
}
