// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// TestGuideRoutes (spec 112): any reader finds the guide's sections and reads one whole, in the
// reader's language, and a panel does not.
func TestGuideRoutes(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := adminClient(e)

	r := admin.do("GET", "/guide/search?q="+url.QueryEscape("how do I give the AI access to a host")+"&lang=en", nil)
	e.expect(r, 200, "")
	secs, _ := r.body["sections"].([]any)
	if len(secs) == 0 || len(secs) > 5 || r.body["total"] == nil {
		t.Fatalf("search: %v", r.body)
	}
	first := secs[0].(map[string]any)
	if first["page"] != "epibot.md" || first["lang"] != "en" || first["text"] == "" {
		t.Errorf("the best section: %v", first)
	}
	// The id as the tool hands it on: slash and hash escaped in one path segment.
	id := first["id"].(string)
	got := admin.do("GET", "/guide/sections/"+url.PathEscape(id), nil)
	e.expect(got, 200, "")
	if got.body["id"] != id || !strings.Contains(fmt.Sprint(got.body["text"]), "access") {
		t.Errorf("read: %v", got.body)
	}
	e.expect(admin.do("GET", "/guide/sections/"+url.PathEscape("en/epibot.md#no-such-heading"), nil), 404, "not_found")

	// Portuguese, by the parameter.
	r = admin.do("GET", "/guide/search?q="+url.QueryEscape("como eu te dou acesso a um host?")+"&lang=pt-BR", nil)
	e.expect(r, 200, "")
	pt := r.body["sections"].([]any)[0].(map[string]any)
	if pt["lang"] != "pt-BR" || pt["page"] != "epibot.md" {
		t.Errorf("Portuguese: %v", pt)
	}

	// A query with nothing to look for is a field error with a sentence; no match is an empty list.
	bad := admin.do("GET", "/guide/search?q=a", nil)
	e.expect(bad, 400, "guide_query_too_short")
	if msg, _ := bad.body["message"].(string); msg == "" || msg == "guide_query_too_short" {
		t.Errorf("the error has no sentence: %v", bad.body)
	}
	e.expect(admin.do("GET", "/guide/search?q=", nil), 400, "guide_query_too_short")
	e.expect(admin.do("GET", "/guide/search?q=the", nil), 400, "guide_query_too_short")
	e.expect(admin.do("GET", "/guide/search?q="+strings.Repeat("host+", 120), nil), 400, "ai_too_long")
	none := admin.do("GET", "/guide/search?q=zzzqqqxxx", nil)
	e.expect(none, 200, "")
	if l, _ := none.body["sections"].([]any); len(l) != 0 || none.body["total"].(float64) != 0 {
		t.Errorf("no match: %v", none.body)
	}
	e.expect(admin.do("GET", "/guide/search?q=access&limit=2", nil), 200, "")
	e.expect(admin.do("GET", "/guide/search?q=access&limit=x", nil), 400, "invalid_input")

	// A viewer and a read token, whatever the role.
	e.expect(admin.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", "/guide/search?q=access", nil), 200, "")
	reader := tokenClient(t, e, admin, "read")
	e.expect(reader.do("GET", "/guide/search?q=access", nil), 200, "")

	// A panel shows only the overview.
	p := admin.do("POST", "/panels", map[string]any{"name": "office TV"})
	e.expect(p, 201, "")
	link, _ := p.body["link"].(string)
	tv := e.client()
	e.expect(tv.do("POST", "/panels/claim", map[string]string{"code": link[strings.Index(link, "#")+1:]}), 204, "")
	e.expect(tv.do("GET", "/guide/search?q=access", nil), 403, "panel_read_only")
	e.expect(tv.do("GET", "/guide/sections/"+url.PathEscape(id), nil), 403, "panel_read_only")
}

// TestGuideTools: the two tools call the routes, so an MCP client and the agent read the guide as
// a person does; the section's id survives the trip through the tool.
func TestGuideTools(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	s := a.do("GET", "/settings", nil)
	e.expect(a.do("PATCH", "/settings", map[string]any{"mcp_enabled": true}, "If-Match", fmt.Sprint(s.body["version"])), 200, "")
	reader := tokenClient(t, e, a, "read")
	call := func(name string, args map[string]any) map[string]any {
		_, out := reader.rpc("tools/call", map[string]any{"name": name, "arguments": args})
		res := out["result"].(map[string]any)
		if res["isError"] == true {
			t.Fatalf("%s: %v", name, out)
		}
		var body map[string]any
		_ = json.Unmarshal([]byte(res["content"].([]any)[0].(map[string]any)["text"].(string)), &body)
		return body
	}
	found := call("search_guide", map[string]any{"q": "access to a host", "lang": "en"})
	secs := found["sections"].([]any)
	if len(secs) == 0 {
		t.Fatalf("search_guide: %v", found)
	}
	id := secs[0].(map[string]any)["id"].(string)
	sec := call("read_guide", map[string]any{"id": id})
	if sec["id"] != id || sec["text"] == "" {
		t.Errorf("read_guide: %v", sec)
	}
}
