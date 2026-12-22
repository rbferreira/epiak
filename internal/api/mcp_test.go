// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/mcp"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// rpc posts one JSON-RPC request to the MCP endpoint with a client's token (or cookie).
func (c *client) rpc(method string, params any) (int, map[string]any) {
	c.e.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", c.e.ts.URL+MCPPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.csrf != "" {
		req.Header.Set(CSRFHeader, c.csrf)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func toolNames(t *testing.T, out map[string]any) []string {
	t.Helper()
	res, _ := out["result"].(map[string]any)
	var names []string
	for _, x := range res["tools"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	return names
}

func tokenClient(t *testing.T, e *env, owner *client, scope string) *client {
	t.Helper()
	r := owner.do("POST", "/tokens", map[string]any{"name": "mcp-" + scope, "scope": scope})
	e.expect(r, 201, "")
	c := e.client()
	c.token = r.body["value_once"].(string)
	return c
}

// TestMCP is spec 010's story 5 and SC-007.
func TestMCP(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	reader := tokenClient(t, e, a, "read")
	writer := tokenClient(t, e, op, "read-write")

	if status, out := reader.rpc("initialize", nil); status != 403 || out["code"] != "mcp_disabled" {
		t.Fatalf("switched off: %d %v", status, out)
	}
	s := a.do("GET", "/settings", nil)
	e.expect(a.do("PATCH", "/settings", map[string]any{"mcp_enabled": true}, "If-Match", fmt.Sprint(s.body["version"])), 200, "")
	if r := a.do("GET", "/ai/status", nil); r.body["mcp"] != true {
		t.Errorf("status: %v", r.body)
	}
	if status, out := a.rpc("initialize", nil); status != 401 || out["code"] != "token_required" {
		t.Errorf("a session: %d %v", status, out)
	}

	_, out := reader.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if res := out["result"].(map[string]any); res["protocolVersion"] != "2025-06-18" || res["serverInfo"].(map[string]any)["name"] != "epiak" {
		t.Errorf("initialize: %v", out)
	}
	_, out = reader.rpc("initialize", map[string]any{"protocolVersion": "1999-01-01"})
	if out["result"].(map[string]any)["protocolVersion"] != mcp.Versions[0] {
		t.Errorf("unknown version: %v", out)
	}
	_, out = reader.rpc("nope", nil)
	if out["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Errorf("unknown method: %v", out)
	}

	_, out = reader.rpc("tools/list", nil)
	if names := toolNames(t, out); len(names) != 21 || slices.Contains(names, "acknowledge_incident") || !slices.Contains(names, "list_maintenance") {
		t.Errorf("a read token lists %v", names)
	}
	_, out = writer.rpc("tools/list", nil)
	if names := toolNames(t, out); len(names) != 26 || !slices.Contains(names, "set_on_demand") {
		t.Errorf("an operator's read-write token lists %v", names)
	}

	id := openIncident(t, e, a)
	_, out = reader.rpc("tools/call", map[string]any{"name": "get_incident", "arguments": map[string]any{"id": id}})
	text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var viaMCP, viaAPI map[string]any
	_ = json.Unmarshal([]byte(text), &viaMCP)
	direct := reader.do("GET", fmt.Sprintf("/incidents/%d", id), nil)
	_ = json.Unmarshal([]byte(direct.raw), &viaAPI)
	// The one difference is the host-sourced reason, fenced for the client (spec 034).
	if r, _ := viaAPI["reason"].(string); viaMCP["reason"] != untrusted.Fence(r) {
		t.Errorf("the reason is not fenced: %v", viaMCP["reason"])
	}
	viaMCP["reason"] = viaAPI["reason"]
	for _, ev := range viaMCP["timeline"].([]any) {
		if d, ok := ev.(map[string]any)["detail"].(map[string]any); ok && d["reason"] != nil {
			d["reason"] = strings.TrimSuffix(strings.TrimPrefix(d["reason"].(string), untrusted.Open+" "+untrusted.Notice+"\n"), "\n"+untrusted.Close)
		}
	}
	if fmt.Sprint(viaMCP) != fmt.Sprint(viaAPI) {
		t.Errorf("the tool's answer differs from the API's:\n%v\n%v", viaMCP, viaAPI)
	}
	_, out = reader.rpc("tools/call", map[string]any{"name": "get_incident_context", "arguments": map[string]any{"id": id}})
	if text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string); !strings.Contains(text, "epiak.context/v1") {
		t.Errorf("context: %.200s", text)
	}

	_, out = reader.rpc("tools/call", map[string]any{"name": "acknowledge_incident", "arguments": map[string]any{"id": id}})
	if res := out["result"].(map[string]any); res["isError"] != true || !strings.Contains(fmt.Sprint(res["content"]), "forbidden") {
		t.Errorf("a read token acknowledged: %v", out)
	}
	_, out = writer.rpc("tools/call", map[string]any{"name": "acknowledge_incident", "arguments": map[string]any{"id": id}})
	if res := out["result"].(map[string]any); res["isError"] == true {
		t.Fatalf("operator token: %v", out)
	}
	if r := a.do("GET", fmt.Sprintf("/incidents/%d", id), nil); r.body["acknowledged_by"] != "op" {
		t.Errorf("acknowledged by %v", r.body["acknowledged_by"])
	}
	au := a.do("GET", "/audit?action=incident.acknowledge", nil)
	if len(au.list) != 1 || au.list[0].(map[string]any)["actor_kind"] != "token" {
		t.Errorf("audit: %v", au.list)
	}

	_, out = writer.rpc("tools/call", map[string]any{"name": "start_maintenance", "arguments": map[string]any{"object": "host:pve1", "minutes": 30}})
	if res := out["result"].(map[string]any); res["isError"] == true {
		t.Fatalf("maintenance: %v", out)
	}
	var w map[string]any
	_ = json.Unmarshal([]byte(out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)), &w)
	_, out = reader.rpc("tools/call", map[string]any{"name": "list_maintenance", "arguments": map[string]any{"object": "host:pve1"}})
	if text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string); !strings.Contains(text, fmt.Sprintf(`"id":%v`, w["id"])) {
		t.Errorf("list_maintenance: %s", text)
	}
	_, out = reader.rpc("tools/call", map[string]any{"name": "list_maintenance", "arguments": map[string]any{"object": "host:nope"}})
	if text := out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string); text != "[]" {
		t.Errorf("list_maintenance of another object: %s", text)
	}
	e.clock.Advance(time.Minute) // the window starts at the server's clock, which a test holds still
	_, out = writer.rpc("tools/call", map[string]any{"name": "end_maintenance", "arguments": map[string]any{"id": w["id"]}})
	if res := out["result"].(map[string]any); res["isError"] == true {
		t.Errorf("end maintenance: %v", out)
	}
	// On demand is the host's page's, which only an administrator changes (spec 113).
	_, out = writer.rpc("tools/call", map[string]any{"name": "set_on_demand", "arguments": map[string]any{"host": "pve1", "on": true}})
	if res := out["result"].(map[string]any); res["isError"] != true || !strings.Contains(fmt.Sprint(res["content"]), "forbidden") {
		t.Errorf("an operator's token marked a host On demand: %v", out)
	}
	owner := tokenClient(t, e, a, "read-write")
	for _, on := range []bool{true, false} {
		_, out = owner.rpc("tools/call", map[string]any{"name": "set_on_demand", "arguments": map[string]any{"host": "pve1", "on": on}})
		if res := out["result"].(map[string]any); res["isError"] == true {
			t.Fatalf("on demand %v: %v", on, out)
		}
		if r := a.do("GET", "/hosts/pve1", nil); r.body["stopped_normal"] != on {
			t.Errorf("on demand %v: the host says %v", on, r.body["stopped_normal"])
		}
	}
	_, out = owner.rpc("tools/call", map[string]any{"name": "set_on_demand", "arguments": map[string]any{"host": "pve1"}})
	if res := out["result"].(map[string]any); res["isError"] != true {
		t.Errorf("on demand without on: %v", out)
	}
	_, out = writer.rpc("tools/call", map[string]any{"name": "create_knowledge_draft", "arguments": map[string]any{
		"type": "note", "title": "pve1 flaps after backups", "subjects": []string{"host:pve1"}, "model": "claude"}})
	if res := out["result"].(map[string]any); res["isError"] == true || !strings.Contains(fmt.Sprint(res["content"]), `"status":"draft"`) {
		t.Errorf("knowledge draft: %v", out)
	}

	req, _ := http.NewRequest("GET", e.ts.URL+MCPPath, nil)
	res, err := reader.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != 405 {
		t.Errorf("GET: %d", res.StatusCode)
	}
}

// TestMCPToolsHaveRoutesAndScreens: every tool calls a route the API has, and every tool that
// writes calls a route with a screen (spec 006's map), so MCP never offers what the UI cannot do.
func TestMCPToolsHaveRoutesAndScreens(t *testing.T) {
	e := newEnv(t, newPassword)
	routes := e.api.Routes()
	raw, err := os.ReadFile("../../web/app/src/api/screens.json")
	if err != nil {
		t.Fatal(err)
	}
	var screens map[string]string
	if err := json.Unmarshal(raw, &screens); err != nil {
		t.Fatal(err)
	}
	for _, tool := range mcp.Tools {
		route := tool.Method + " " + tool.Path
		if tool.Path == "/query" { // the Prometheus API, registered by its own package: e2e.TestMCPQueryMetrics
			continue
		}
		if !slices.Contains(routes, tool.Method+" "+Prefix+tool.Path) {
			t.Errorf("%s calls %s, which is not a route", tool.Name, route)
		}
		if tool.Writes && screens[route] == "" {
			t.Errorf("%s writes through %s, which has no screen", tool.Name, route)
		}
	}
}
