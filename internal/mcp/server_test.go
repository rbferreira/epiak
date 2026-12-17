// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// stub is an API that echoes what it was asked, with the If-Match it got.
func stub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/maintenance") && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"id": 3, "kind": "weekly", "version": 2}, {"id": 4, "kind": "once", "version": 5, "active_now": true},
				{"id": 6, "kind": "once", "version": 1, "active_now": false}]`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code": "unauthenticated", "message": "no"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"method": r.Method, "url": r.URL.String(), "if_match": r.Header.Get("If-Match")})
	})
}

func post(t *testing.T, s *Server, body string, mayAct bool) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Serve(rec, httptest.NewRequest("POST", "/api/v1/mcp", strings.NewReader(body)), "Bearer t", mayAct)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func text(out map[string]any) string {
	return out["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestProtocol(t *testing.T) {
	s := &Server{API: stub, Version: "0.0.4"}
	if code, _ := post(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, false); code != http.StatusAccepted {
		t.Errorf("notification: %d", code)
	}
	if _, out := post(t, s, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, false); out["error"].(map[string]any)["code"].(float64) != codeInvalidRequest {
		t.Errorf("batch: %v", out)
	}
	if _, out := post(t, s, `{"id":1,"method":"ping"}`, false); out["error"] == nil {
		t.Errorf("not JSON-RPC 2.0: %v", out)
	}
	if _, out := post(t, s, `{"jsonrpc":"2.0","id":"a","method":"ping"}`, false); out["id"] != "a" || out["error"] != nil {
		t.Errorf("ping: %v", out)
	}
	_, out := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_host","arguments":{"name":"web 01"}}}`, false)
	if got := text(out); !strings.Contains(got, `"url":"/api/v1/hosts/web%2001"`) {
		t.Errorf("get_host: %s", got)
	}
	_, out = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"query_metrics","arguments":{"query":"up","start":"1","end":"2","step":"1m"}}}`, false)
	if got := text(out); !strings.Contains(got, `"url":"/prometheus/api/v1/query_range?end=2`) {
		t.Errorf("range query: %s", got)
	}
	_, out = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_incident","arguments":{"id":"x"}}}`, false)
	if res := out["result"].(map[string]any); res["isError"] != true {
		t.Errorf("bad id: %v", out)
	}
}

// TestAsksTheWiderQuestion: a host's key asks for everything on the host, a time with no state for
// every state, and words no entry has all of for the entries with any of them (#464).
func TestAsksTheWiderQuestion(t *testing.T) {
	var asked []string
	s := &Server{API: func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, strings.TrimPrefix(r.URL.String(), "/api/v1"))
			total := 0
			if q := r.URL.Query(); q.Get("words") == "any" || q.Get("q") == "disk" {
				total = 1
			}
			_ = json.NewEncoder(w).Encode(map[string]int{"total": total})
		})
	}}
	for _, c := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"list_incidents", map[string]any{"object": "host:db 1", "state": "all"}, []string{"/incidents?host=db+1&state=all"}},
		{"list_incidents", map[string]any{"object": "host:"}, []string{"/incidents?object=host%3A"}}, // never every host's
		{"list_incidents", map[string]any{"object": "check:7"}, []string{"/incidents?object=check%3A7"}},
		{"list_incidents", map[string]any{"until": "2026-10-26T05:30:00Z"}, []string{"/incidents?state=all&until=2026-10-26T05%3A30%3A00Z"}},
		{"list_incidents", map[string]any{"until": "2026-10-26T05:30:00Z", "state": "open"}, []string{"/incidents?state=open&until=2026-10-26T05%3A30%3A00Z"}},
		{"search_knowledge", map[string]any{"q": "disk"}, []string{"/knowledge?limit=20&q=disk"}},
		{"search_knowledge", map[string]any{"q": "ordem order"}, []string{"/knowledge?limit=20&q=ordem+order", "/knowledge?limit=20&q=ordem+order&words=any"}},
		{"search_knowledge", map[string]any{"type": "runbook"}, []string{"/knowledge?limit=20&type=runbook"}},
	} {
		asked = nil
		if _, err := s.RunRead(t.Context(), c.tool, c.args); err != nil {
			t.Errorf("%s %v: %v", c.tool, c.args, err)
		}
		if !slices.Equal(asked, c.want) {
			t.Errorf("%s %v asked %v, want %v", c.tool, c.args, asked, c.want)
		}
	}
}

func TestEndMaintenance(t *testing.T) {
	s := &Server{API: stub}
	_, out := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"end_maintenance","arguments":{"id":3}}}`, true)
	if res := out["result"].(map[string]any); res["isError"] != true || !strings.Contains(text(out), "maintenance_recurring") {
		t.Errorf("recurring: %v", out)
	}
	_, out = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"end_maintenance","arguments":{"id":4}}}`, true)
	if got := text(out); !strings.Contains(got, `"method":"PATCH"`) || !strings.Contains(got, `"if_match":"5"`) {
		t.Errorf("once: %s", got)
	}
	// One that is over is not ended again: that would stretch its record to now.
	_, out = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"end_maintenance","arguments":{"id":6}}}`, true)
	if res := out["result"].(map[string]any); res["isError"] != true || !strings.Contains(text(out), "maintenance_not_running") {
		t.Errorf("over: %v", out)
	}
}

func TestToolsAreDescribed(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range Tools {
		if seen[tool.Name] || tool.Description == "" || tool.Method == "" || tool.Path == "" || tool.Run == nil {
			t.Errorf("tool %q is incomplete or repeated", tool.Name)
		}
		seen[tool.Name] = true
		if s := tool.Schema(); s["type"] != "object" {
			t.Errorf("%s: schema %v", tool.Name, s)
		}
	}
	if n := len(list(false)); n != 21 {
		t.Errorf("read tools: %d", n)
	}
}

// Spec 081, FR-027: the containers tool hands back names, states, images, health, the Compose
// project and the open incident, and nothing else the API says, whatever it says.
func TestListContainersKeepsToWhatMayLeave(t *testing.T) {
	api := func() http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("view") != "all" || r.URL.Query().Get("q") != "web1" {
				t.Errorf("asked %s", r.URL)
			}
			_, _ = w.Write([]byte(`[
			 {"host":"web1","name":"web","engine_name":"web-1","image":"nginx:1","state":"running","health":"healthy","compose_project":"shop","compose_service":"web","coolify":"app","restart_count":2,"expected":true,"incident":9,
			  "ports":[{"ip":"0.0.0.0","private":80,"public":8080,"proto":"tcp"}],"labels":{"secret":"x"},"id":"abcdef","env":["TOKEN=1"],"first_seen":"2026-11-01T00:00:00Z"},
			 {"host":"web10","name":"other","image":"redis:7","state":"exited","expected":false}]`))
		})
	}
	s := &Server{API: api}
	_, out := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_containers","arguments":{"view":"all","host":"web1"}}}`, false)
	got := text(out)
	var res struct {
		Count      int              `json:"count"`
		Containers []map[string]any `json:"containers"`
	}
	if err := json.Unmarshal([]byte(got), &res); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if res.Count != 1 || len(res.Containers) != 1 {
		t.Fatalf("the exact host only: %s", got)
	}
	for _, leaked := range []string{`"ports"`, `"labels"`, `"env"`, `"id"`, `"engine_name"`, `"coolify"`, `"restart_count"`, `"first_seen"`, `"compose_service"`, "TOKEN", "secret", "8080"} {
		if strings.Contains(got, leaked) {
			t.Errorf("%q left through the tool: %s", leaked, got)
		}
	}
	for _, kept := range []string{"web1", "nginx:1", "running", "healthy", "shop", `"incident":9`} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q missing: %s", kept, got)
		}
	}
	_, out = post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_containers","arguments":{"view":"sideways"}}}`, false)
	if res := out["result"].(map[string]any); res["isError"] != true {
		t.Errorf("a view that does not exist: %v", out)
	}
}
