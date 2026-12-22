// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/panels"
)

// TestPanelAccess walks US5: create, claim once, read only the overview, revoke (spec 004).
func TestPanelAccess(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	r := admin.do("POST", "/panels", map[string]any{"name": "office TV"})
	e.expect(r, 201, "")
	link, _ := r.body["link"].(string)
	code := link[strings.Index(link, "#")+1:]
	if code == "" || r.body["state"] != "waiting" || r.body["public_address_missing"] != true {
		t.Fatalf("create: %v", r.body)
	}
	id := strconv.FormatInt(int64(r.body["id"].(float64)), 10)

	tv := e.client()
	e.expect(tv.do("POST", "/panels/claim", map[string]string{"code": code}), 204, "")
	other := e.client()
	e.expect(other.do("POST", "/panels/claim", map[string]string{"code": code}), 401, "panel_code_refused")

	if r := tv.do("GET", "/overview", nil); r.status != 200 || len(r.body["objects"].([]any)) != 1 {
		t.Fatalf("panel overview: %d %v", r.status, r.body)
	}
	if r := tv.do("GET", "/me", nil); r.body["kind"] != "panel" {
		t.Errorf("panel /me: %v", r.body)
	}
	e.expect(tv.do("GET", "/hosts", nil), 403, "panel_read_only")
	e.expect(tv.do("GET", "/settings", nil), 403, "panel_read_only")
	e.expect(tv.do("POST", "/maintenance", map[string]any{"object": "host:web1", "kind": "switch", "active": true}), 403, "panel_read_only")

	lines := stream(t, e, tv)
	e.expect(admin.do("DELETE", "/panels/"+id, nil), 204, "")
	if d := next(t, lines, "bye"); !strings.Contains(d, `"revoked"`) {
		t.Errorf("bye: %s", d)
	}
	e.expect(tv.do("GET", "/overview", nil), 401, "unauthenticated")

	list := admin.do("GET", "/panels", nil)
	if len(list.list) != 1 || list.list[0].(map[string]any)["state"] != "revoked" {
		t.Errorf("list: %v", list.list)
	}
	audit := admin.do("GET", "/audit?limit=50", nil)
	seen := map[string]bool{}
	for _, row := range audit.list {
		seen[row.(map[string]any)["action"].(string)] = true
	}
	for _, a := range []string{"panel.create", "panel.claim", "panel.revoke"} {
		if !seen[a] {
			t.Errorf("audit lacks %s", a)
		}
	}
}

// boardEnv makes a host with the linux package, and a panel showing charts, claimed by a device.
func boardEnv(t *testing.T) (e *env, admin, tv *client, id string) {
	t.Helper()
	e, admin, _ = liveEnv(t)
	r := admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"})
	e.expect(r, 201, "")
	e.expect(admin.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", r.header.Get("ETag")), 200, "")
	r = admin.do("POST", "/panels", map[string]any{"name": "wall", "content": "charts", "charts": []map[string]any{
		{"title": "web1 CPU", "kind": "host", "host": "web1", "chart": "cpu", "period": "6h"},
		{"title": "load", "kind": "query", "expr": "node_load1", "unit": "none", "period": "1h"},
	}})
	e.expect(r, 201, "")
	if r.body["content"] != "charts" {
		t.Fatalf("create: %v", r.body)
	}
	id = strconv.FormatInt(int64(r.body["id"].(float64)), 10)
	link, _ := r.body["link"].(string)
	tv = e.client()
	e.expect(tv.do("POST", "/panels/claim", map[string]string{"code": link[strings.Index(link, "#")+1:]}), 204, "")
	return e, admin, tv, id
}

// TestPanelBoard: charts reach a wall, content decides what a panel session may read, and nothing
// outside it opens (spec 024, US1 and US4).
func TestPanelBoard(t *testing.T) {
	e, admin, tv, id := boardEnv(t)

	if r := admin.do("GET", "/panels/"+id+"/charts", nil); len(r.list) != 2 || r.list[1].(map[string]any)["expr"] != "node_load1" {
		t.Fatalf("board: %v", r.list)
	}
	r := tv.do("GET", "/panel/charts", nil)
	e.expect(r, 200, "")
	charts, _ := r.body["charts"].([]any)
	if r.body["content"] != "charts" || len(charts) != 2 {
		t.Fatalf("wall board: %v", r.body)
	}
	cpu := charts[0].(map[string]any)
	q := cpu["queries"].([]any)[0].(map[string]any)["expr"].(string)
	if cpu["title"] != "web1 CPU" || cpu["unit"] == "" || !strings.Contains(q, `"web1"`) || strings.Contains(q, "$host") {
		t.Errorf("host chart not resolved: %v", cpu)
	}

	// A charts panel reads no overview and gets no overview events.
	e.expect(tv.do("GET", "/overview", nil), 403, "panel_not_shown")
	// Nor the open incidents, the restarting hosts or the forecasts: a panel reads only what its content shows.
	for _, path := range []string{"/incidents/1", "/settling", "/forecasts"} {
		e.expect(tv.do("GET", path, nil), 403, "panel_not_shown")
	}
	e.expect(tv.do("GET", "/hosts", nil), 403, "panel_read_only")
	e.expect(tv.do("POST", "/panels/"+id+"/charts", map[string]any{"charts": []any{}}), 403, "panel_read_only")
	e.expect(tv.do("GET", "/panels/"+id+"/charts", nil), 403, "panel_read_only")
	lines := stream(t, e, tv)
	e.api.Events.Publish(events.Event{Type: events.Config, Data: map[string]string{"kind": "monitoring"}})
	e.expect(admin.do("PATCH", "/panels/"+id, map[string]any{"content": "charts"}), 200, "")
	e.expect(admin.do("POST", "/panels/"+id+"/charts", map[string]any{"charts": []map[string]any{{"title": "mem", "kind": "query", "expr": "node_memory_MemFree_bytes", "unit": "bytes", "period": "1h"}}}), 201, "")

	// Which queries the panel may run.
	ctx := context.Background()
	p := panelPrincipal(mustPanel(t, e, id))
	for expr, want := range map[string]bool{
		"node_load1":                true,
		"node_load1 or up":          false,
		"node_memory_MemFree_bytes": true,
		"node_load1 ":               false,
		"":                          false,
	} {
		if got := e.api.PanelMay(ctx, p, expr); got != want {
			t.Errorf("PanelMay(%q) = %v, want %v", expr, got, want)
		}
	}
	if !strings.Contains(q, "$window") {
		t.Fatalf("the host chart's expression has no $window to test with: %s", q)
	}
	if !e.api.PanelMay(ctx, p, strings.ReplaceAll(q, "$window", "900s")) {
		t.Error("the board's own expression with a window filled in was refused")
	}
	for _, w := range []string{"900", "1h", "5m", "900s) or up(1"} {
		if e.api.PanelMay(ctx, p, strings.ReplaceAll(q, "$window", w)) {
			t.Errorf("window %q was allowed", w)
		}
	}
	if e.api.PanelMay(ctx, auth.Principal{User: auth.User{Role: auth.RoleViewer}}, "node_load1") {
		t.Error("a caller that is not a panel was allowed through the panel's key")
	}

	// Content changes what it reads: overview only has no board to query.
	e.expect(admin.do("PATCH", "/panels/"+id, map[string]any{"content": "overview"}), 200, "")
	p = panelPrincipal(mustPanel(t, e, id))
	if e.api.PanelMay(ctx, p, "node_load1") {
		t.Error("an overview panel may query")
	}
	if r := tv.do("GET", "/panel/charts", nil); r.status != 200 || len(r.body["charts"].([]any)) != 0 {
		t.Errorf("overview panel's board: %v", r.body)
	}
	e.expect(tv.do("GET", "/overview", nil), 200, "")
	e.expect(admin.do("PATCH", "/panels/"+id, map[string]any{"content": "charts_alerts"}), 200, "")
	e.expect(tv.do("GET", "/overview", nil), 200, "")
	e.expect(admin.do("PATCH", "/panels/"+id, map[string]any{"content": "everything"}), 400, "invalid_input")

	// Only the keep-alive and the end reached the charts panel's stream.
	e.expect(admin.do("DELETE", "/panels/"+id, nil), 204, "")
	deadline := time.After(5 * time.Second)
	for done := false; !done; {
		select {
		case l := <-lines:
			if l == "event: config" {
				t.Error("an overview event reached a charts panel")
			}
			done = l == "event: bye"
		case <-deadline:
			t.Fatal("no bye")
		}
	}
}

// TestPanelBoardWrites: the board's limits, validation and audit; viewers have no say.
func TestPanelBoardWrites(t *testing.T) {
	e, admin, _, id := boardEnv(t)
	one := func(expr string) map[string]any {
		return map[string]any{"charts": []map[string]any{{"title": "x", "kind": "query", "expr": expr, "unit": "none", "period": "1h"}}}
	}
	e.expect(admin.do("POST", "/panels/"+id+"/charts", one("sum((")), 400, "invalid_input")
	e.expect(admin.do("POST", "/panels/"+id+"/charts", map[string]any{"charts": []any{}}), 400, "invalid_input")
	e.expect(admin.do("POST", "/panels/999/charts", one("up")), 404, "not_found")
	many := make([]map[string]any, 23)
	for i := range many {
		many[i] = map[string]any{"title": "x", "kind": "query", "expr": "up", "unit": "none", "period": "1h"}
	}
	e.expect(admin.do("POST", "/panels/"+id+"/charts", map[string]any{"charts": many}), 409, "panel_board_full")
	if r := admin.do("GET", "/panels/"+id+"/charts", nil); len(r.list) != 2 {
		t.Fatalf("a refused batch left %d charts", len(r.list))
	}
	// A new panel with a bad chart is not made.
	e.expect(admin.do("POST", "/panels", map[string]any{"name": "ghost", "content": "charts", "charts": one("sum((")["charts"]}), 400, "invalid_input")
	if r := admin.do("GET", "/panels", nil); len(r.list) != 1 {
		t.Errorf("a refused chart left a panel behind: %d panels", len(r.list))
	}
	e.expect(admin.do("POST", "/panels", map[string]any{"name": "odd", "content": "everything"}), 400, "invalid_input")

	r := admin.do("GET", "/panels/"+id+"/charts", nil)
	first := strconv.FormatInt(int64(r.list[0].(map[string]any)["id"].(float64)), 10)
	e.expect(admin.do("DELETE", "/panels/"+id+"/charts/"+first, nil), 204, "")
	e.expect(admin.do("DELETE", "/panels/"+id+"/charts/"+first, nil), 404, "not_found")

	e.expect(admin.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"}), 201, "")
	vera := e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	e.expect(vera.do("GET", "/panels/"+id+"/charts", nil), 403, "forbidden")
	e.expect(vera.do("POST", "/panels/"+id+"/charts", one("up")), 403, "forbidden")
	e.expect(vera.do("PATCH", "/panels/"+id, map[string]any{"content": "overview"}), 403, "forbidden")
	e.expect(vera.do("GET", "/panel/charts", nil), 403, "forbidden")

	e.expect(admin.do("PATCH", "/panels/"+id, map[string]any{"content": "charts_alerts"}), 200, "")
	seen := map[string]bool{}
	for _, row := range admin.do("GET", "/audit?limit=50", nil).list {
		seen[row.(map[string]any)["action"].(string)] = true
	}
	for _, a := range []string{"panel.create", "panel.chart_add", "panel.chart_remove", "panel.update"} {
		if !seen[a] {
			t.Errorf("audit lacks %s", a)
		}
	}
}

func mustPanel(t *testing.T, e *env, id string) panels.Panel {
	t.Helper()
	n, _ := strconv.ParseInt(id, 10, 64)
	p, err := e.api.Panels.Get(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestPanelBoardOrder: an administrator reorders a board with the ids of all its charts, a panel
// session cannot, and a wrong list is refused (spec 028).
func TestPanelBoardOrder(t *testing.T) {
	e, admin, tv, id := boardEnv(t)
	r := admin.do("GET", "/panels/"+id+"/charts", nil)
	first := int64(r.list[0].(map[string]any)["id"].(float64))
	second := int64(r.list[1].(map[string]any)["id"].(float64))

	e.expect(admin.do("PUT", "/panels/"+id+"/charts/order", map[string]any{"ids": []int64{second, first}}), 204, "")
	if r := admin.do("GET", "/panels/"+id+"/charts", nil); r.list[0].(map[string]any)["title"] != "load" {
		t.Errorf("order not applied: %v", r.list)
	}
	if r := tv.do("GET", "/panel/charts", nil); r.body["charts"].([]any)[0].(map[string]any)["title"] != "load" {
		t.Errorf("the wall does not follow the order: %v", r.body)
	}
	e.expect(admin.do("PUT", "/panels/"+id+"/charts/order", map[string]any{"ids": []int64{first}}), 400, "invalid_input")
	e.expect(admin.do("PUT", "/panels/"+id+"/charts/order", map[string]any{"ids": []int64{first, first}}), 400, "invalid_input")
	e.expect(admin.do("PUT", "/panels/999/charts/order", map[string]any{"ids": []int64{first, second}}), 404, "not_found")
	e.expect(tv.do("PUT", "/panels/"+id+"/charts/order", map[string]any{"ids": []int64{first, second}}), 403, "panel_read_only")
}
