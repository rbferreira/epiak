// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

// The host list carries each host's charts only when asked (?charts=1), so the chart picker of a
// panel reads them in one request, not one per host (spec 028).
func TestHostListWithCharts(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1", "package": "linux"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "nas2", "address": "192.0.2.2"}), 201, "")
	count := func(path, name string) int {
		r := a.do("GET", path, nil)
		e.expect(r, 200, "")
		for _, x := range r.list {
			if h := x.(map[string]any); h["name"] == name {
				charts, _ := h["charts"].([]any)
				return len(charts)
			}
		}
		t.Fatalf("%s: no host %s", path, name)
		return 0
	}
	if n := count("/hosts", "web1"); n != 0 {
		t.Errorf("plain list: web1 has %d charts, want none", n)
	}
	if n := count("/hosts?charts=1", "web1"); n < 7 { // the Linux package has about twenty
		t.Errorf("list with charts: web1 has %d charts", n)
	}
	if n := count("/hosts?charts=1", "nas2"); n != 0 {
		t.Errorf("list with charts: nas2 has no package, got %d charts", n)
	}
}
