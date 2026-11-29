// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"testing"
)

// TestPinnedCharts: a viewer pins, reorders and removes their own charts; nobody else sees them,
// and a read-only token cannot change them (spec 004, US7).
func TestPinnedCharts(t *testing.T) {
	e, admin, _ := liveEnv(t)
	for _, u := range []string{"vera", "otto"} {
		e.expect(admin.do("POST", "/users", map[string]any{"username": u, "password": newPassword, "role": "viewer"}), 201, "")
	}
	vera, otto := e.client(), e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	e.expect(otto.login("otto", newPassword), 200, "")

	r := vera.do("POST", "/me/charts", map[string]any{"title": "web1 memory", "kind": "host", "host": "web1", "chart": "memory", "period": "24h"})
	e.expect(r, 201, "")
	mem := int64(r.body["id"].(float64))
	r = vera.do("POST", "/me/charts", map[string]any{"title": "load", "kind": "query", "expr": "node_load1", "unit": "none", "period": "7d"})
	e.expect(r, 201, "")
	load := int64(r.body["id"].(float64))
	e.expect(vera.do("POST", "/me/charts", map[string]any{"title": "bad", "kind": "query", "expr": "sum((", "unit": "none", "period": "7d"}), 400, "")

	e.expect(vera.do("PUT", "/me/charts/order", map[string]any{"ids": []int64{load, mem}}), 204, "")
	if r := vera.do("GET", "/me/charts", nil); len(r.list) != 2 || int64(r.list[0].(map[string]any)["id"].(float64)) != load {
		t.Fatalf("order: %v", r.list)
	}
	if r := otto.do("GET", "/me/charts", nil); len(r.list) != 0 {
		t.Errorf("otto sees vera's charts: %v", r.list)
	}
	e.expect(otto.do("DELETE", "/me/charts/"+strconv.FormatInt(mem, 10), nil, "If-Match", "1"), 404, "not_found")

	r = vera.do("POST", "/tokens", map[string]any{"name": "ro", "scope": "read"})
	e.expect(r, 201, "")
	ro := e.client()
	ro.token, _ = r.body["value_once"].(string)
	if r := ro.do("GET", "/me/charts", nil); len(r.list) != 2 {
		t.Errorf("read token lists: %v", r.list)
	}
	e.expect(ro.do("POST", "/me/charts", map[string]any{"title": "x", "kind": "query", "expr": "up", "unit": "none", "period": "1h"}), 403, "forbidden")

	e.expect(vera.do("DELETE", "/me/charts/"+strconv.FormatInt(mem, 10), nil, "If-Match", "1"), 204, "")
}
