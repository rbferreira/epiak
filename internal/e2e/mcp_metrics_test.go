// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
)

// TestMCPQueryMetrics runs query_metrics on the server with the Prometheus API mounted as
// cmd/epiak mounts it; the route tests of internal/api cannot see that API (#443).
func TestMCPQueryMetrics(t *testing.T) {
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "# TYPE node_load1 gauge\nnode_load1 0.25\n")
	}))
	defer exporter.Close()
	s := newStack(t)
	version := s.call("GET", "/api/v1/settings", nil)["version"].(float64)
	s.call("PATCH", "/api/v1/settings", map[string]any{"mcp_enabled": true}, "If-Match", itoa(int(version)))
	s.call("POST", "/api/v1/targets", map[string]any{"name": "node-a", "url": exporter.URL + "/metrics", "interval_s": 10})
	s.collectOnce("node-a", "up")
	s.collectOnce("node-a", "up")

	tool := func(args map[string]any) (text string, isError bool) {
		t.Helper()
		code, out := s.raw(s.ts.Client(), "POST", "/api/v1/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "query_metrics", "arguments": args}}, "Authorization", "Bearer "+s.token)
		res, _ := out["result"].(map[string]any)
		content, _ := res["content"].([]any)
		if code != http.StatusOK || len(content) != 1 {
			t.Fatalf("tools/call %v: %d %v", args, code, out)
		}
		text, _ = content[0].(map[string]any)["text"].(string)
		isError, _ = res["isError"].(bool)
		return text, isError
	}
	now := s.clock.Now().Unix()
	at, from := strconv.FormatInt(now, 10), strconv.FormatInt(now-60, 10)
	if got, isError := tool(map[string]any{"query": "node_load1", "time": at}); isError || !strings.Contains(got, `"0.25"`) {
		t.Errorf("instant: %s", got)
	}
	if got, isError := tool(map[string]any{"query": "node_load1", "start": from, "end": at, "step": "10s"}); isError ||
		!strings.Contains(got, `"matrix"`) || !strings.Contains(got, `"0.25"`) {
		t.Errorf("range: %s", got)
	}
	// Epibot's tools run in process, as the person who asks, with no token.
	person := agentloop.Person{ID: 1, Name: "admin", Role: agentapi.RoleAdmin, Language: "en"}
	if got, _, _, err := s.agent.Run(t.Context(), person, "query_metrics", json.RawMessage(`{"query":"node_load1","time":"`+at+`"}`)); err != nil || !strings.Contains(got, `"0.25"`) {
		t.Errorf("as Epibot: %s %v", got, err)
	}
	if got, isError := tool(map[string]any{"query": "sum("}); !isError || !strings.Contains(got, "parse error") || !strings.Contains(got, "(bad_data)") {
		t.Errorf("a query written wrong: %s", got)
	}
}
