// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/demo"
	"github.com/rbferreira/epiak/internal/mcp"
)

// TestEveryToolAndReadRouteAnswers calls every MCP tool and every GET route on the whole server,
// wired by run, with the demo's homelab in it (#445). Nothing is skipped: a tool or a route with an
// argument that is not in the tables below fails the test, so a new one comes with its call. It
// exists because query_metrics asked an address that did not exist, and the tests that compare
// tools with routes left it out by name (#443).
func TestEveryToolAndReadRouteAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip("writes two days of samples")
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	dir, now := t.TempDir(), time.Now().UTC()
	seeded, err := demo.Seed(ctx, demo.Options{DataDir: dir, Now: now, Span: 48 * time.Hour, Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String()
	_ = ln.Close()
	const password = "reads-admin-password"
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, config{dataDir: dir, listen: strings.TrimPrefix(base, "http://"), adminPassword: password, insecureHTTP: true,
			demo: seeded, twoFactor: auth.PolicyOff}, quiet, clock.Real())
	}()
	t.Cleanup(func() { // before the temporary directory goes
		cancel()
		select {
		case <-done:
		case <-time.After(time.Minute):
			t.Error("run did not stop")
		}
	})

	jar, _ := cookiejar.New(nil)
	browser, csrf := &http.Client{Jar: jar, Timeout: time.Minute}, ""
	do := func(method, path string, body any, headers ...string) (int, []byte) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, base+path, rd)
		req.Header.Set("X-Epiak-CSRF", csrf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		client := browser
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
			if headers[i] == "Authorization" {
				client = http.DefaultClient
			}
		}
		res, err := client.Do(req)
		if err != nil {
			return 0, []byte(err.Error())
		}
		defer func() { _ = res.Body.Close() }()
		if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			return res.StatusCode, nil // it never ends
		}
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	for range 600 {
		if code, _ := do("GET", "/healthz", nil); code == http.StatusOK {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// must sends a request that has to work and returns a field of its answer, as text.
	must := func(field, method, path string, body any, headers ...string) string {
		t.Helper()
		code, raw := do(method, "/api/v1"+path, body, headers...)
		if code < 200 || code > 299 {
			t.Fatalf("%s %s: %d %.300s", method, path, code, raw)
		}
		return field1(raw, field)
	}
	csrf = must("csrf_token", "POST", "/auth/login", map[string]any{"username": "admin", "password": password})
	must("", "PATCH", "/settings", map[string]any{"mcp_enabled": true}, "If-Match", must("version", "GET", "/settings", nil))
	token := must("value_once", "POST", "/tokens", map[string]any{"name": "reads", "scope": "read-write"})

	// What the routes and tools are asked about. The demo has the first ones; the rest is made here.
	host, container := "docker1", "adminer"
	object := "host:" + host
	incident := must("id", "GET", "/incidents?state=all", nil)
	open := must("id", "GET", "/incidents?state=open", nil)
	check := must("id", "GET", "/checks", nil)
	threshold := must("id", "GET", "/thresholds", nil)
	section := must("id", "GET", "/guide/search?q=backup", nil)
	channel := must("id", "POST", "/channels", map[string]any{"name": "reads", "kind": "webhook", "url": "http://127.0.0.1:9/x"})
	rule := must("id", "POST", "/alert-rules", map[string]any{"name": "reads", "expr": "node_load1 > 99", "for_s": 60, "severity": "info"})
	report := must("id", "POST", "/health-reports", map[string]any{"kind": "report"})
	entry := must("id", "POST", "/knowledge", map[string]any{"type": "note", "title": "Reads", "body": "disk", "subjects": []string{object}})
	must("", "POST", "/targets", map[string]any{"name": "reads", "url": "http://127.0.0.1:9/metrics", "interval_s": 60})
	backup := must("id", "POST", "/backups", map[string]any{"parts": []string{"config"}, "password": "reads-backup-password"})
	for range 300 {
		if must("state", "GET", "/backups/"+backup, nil) == "done" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	span := "from=" + url.QueryEscape(now.Add(-24*time.Hour).Format(time.RFC3339)) + "&to=" + url.QueryEscape(now.Format(time.RFC3339))

	t.Run("routes", func(t *testing.T) {
		at := map[string]string{ // the routes that need an argument
			"/ai/features/{feature}/preview":              "/ai/features/probable_cause/preview",
			"/alert-rules/{id}":                           "/alert-rules/" + rule,
			"/availability":                               "/availability?check=" + check + "&" + span,
			"/backups/{id}":                               "/backups/" + backup,
			"/backups/{id}/download":                      "/backups/" + backup + "/download",
			"/channels/{id}":                              "/channels/" + channel,
			"/chart-events":                               "/chart-events?object=" + object + "&" + span,
			"/checks/{id}":                                "/checks/" + check,
			"/context/incidents/{id}":                     "/context/incidents/" + incident,
			"/context/objects/{key...}":                   "/context/objects/" + object,
			"/coolify/instances/{name}":                   "/coolify/instances/" + must("name", "GET", "/coolify/instances", nil),
			"/discovery/agents":                           "/discovery/agents?cidr=192.168.1.0/24",
			"/discovery/estimate":                         "/discovery/estimate?cidr=192.168.1.0/24",
			"/guide/search":                               "/guide/search?q=backup",
			"/guide/sections/{id}":                        "/guide/sections/" + url.PathEscape(section),
			"/health-reports/{id}":                        "/health-reports/" + report,
			"/hosts/{name}":                               "/hosts/" + host,
			"/hosts/{name}/actions":                       "/hosts/" + host + "/actions",
			"/hosts/{name}/agent":                         "/hosts/" + host + "/agent",
			"/hosts/{name}/containers":                    "/hosts/" + host + "/containers",
			"/hosts/{name}/containers/{container}/charts": "/hosts/" + host + "/containers/" + container + "/charts",
			"/hosts/{name}/dependency-suggestions":        "/hosts/" + host + "/dependency-suggestions",
			"/hosts/{name}/health":                        "/hosts/" + host + "/health",
			"/hosts/{name}/package-preview":               "/hosts/" + host + "/package-preview?package=linux",
			"/hosts/{name}/ports":                         "/hosts/" + host + "/ports",
			"/hosts/{name}/services":                      "/hosts/" + host + "/services",
			"/hosts/{name}/rename-preview":                "/hosts/" + host + "/rename-preview?name=docker2",
			"/hosts/{name}/thresholds":                    "/hosts/" + host + "/thresholds",
			"/incidents/{id}":                             "/incidents/" + incident,
			"/incidents/{id}/investigations":              "/incidents/" + incident + "/investigations",
			"/insights":                                   "/insights?" + span,
			"/knowledge/retrieve":                         "/knowledge/retrieve?object=" + object,
			"/knowledge/{id}":                             "/knowledge/" + entry,
			"/panels/{id}/charts":                         "/panels/" + must("id", "GET", "/panels", nil) + "/charts",
			"/proxmox/clusters/{name}":                    "/proxmox/clusters/" + must("name", "GET", "/proxmox/clusters", nil),
			"/public/status/{slug}":                       "/public/status/no-such-page",
			"/targets/{name}":                             "/targets/reads",
			"/thresholds/{id}":                            "/thresholds/" + threshold,
			"/thresholds/{id}/backtest":                   "/thresholds/" + threshold + "/backtest?value=1&for_s=60",
			"/thresholds/{id}/hosts/{name}":               "/thresholds/" + threshold + "/hosts/" + host,
			"/users/{id}/sessions":                        "/users/1/sessions",
			"/action-runs/{id}":                           "/action-runs/1",
			"/ai/host-accesses/{id}":                      "/ai/host-accesses/1",
			"/conversations/{id}":                         "/conversations/1",
			"/investigations/{id}":                        "/investigations/1",
			"/plans/{id}":                                 "/plans/1",
			"/plugins/{name}":                             "/plugins/none",
		}
		refused := map[string]int{ // right to refuse here, and why
			"/action-runs/{id}":              404, // the demo's hosts run no action
			"/ai/host-access":                404, // these six exist only with an agent plugin on
			"/ai/host-accesses":              404,
			"/ai/host-accesses/{id}":         404,
			"/conversations":                 404,
			"/conversations/{id}":            404,
			"/incidents/{id}/investigations": 404,
			"/investigations/{id}":           404,
			"/ai/provider":                   404, // no provider is set
			"/panel/charts":                  403, // for a wall panel's session
			"/plans/{id}":                    404, // no agent has asked for anything
			"/plugins/{name}":                404, // none is installed
			"/public/status/{slug}":          404, // the demo's page is the one of the address with no slug
		}
		raw, err := os.ReadFile("../../internal/api/testdata/routes.txt")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for line := range strings.Lines(string(raw)) {
			_, route, ok := strings.Cut(strings.TrimSpace(line), "GET /api/v1")
			if !ok {
				continue
			}
			n++
			path := at[route]
			if path == "" {
				if path = route; strings.Contains(route, "{") {
					t.Errorf("GET %s needs an argument: add its call to this test", route)
					continue
				}
			}
			want := refused[route]
			if code, body := do("GET", "/api/v1"+path, nil); code != want && (want != 0 || code < 200 || code > 299) {
				t.Errorf("GET %s: %d %.300s", path, code, body)
			}
		}
		if n < 100 {
			t.Errorf("%d routes read", n)
		}
	})

	t.Run("tools", func(t *testing.T) {
		number := func(s string) int { n, _ := strconv.Atoi(s); return n }
		type args = map[string]any
		calls := map[string][]args{
			"get_status":             {{}},
			"get_health_score":       {{}},
			"list_incidents":         {{}, {"state": "all", "limit": 5}, {"state": "all", "object": object}},
			"get_incident":           {{"id": number(incident)}},
			"get_incident_context":   {{"id": number(incident)}, {"id": number(incident), "format": "json"}},
			"list_hosts":             {{}},
			"get_host":               {{"name": host}},
			"list_containers":        {{}, {"view": "all", "host": host, "q": container}},
			"list_checks":            {{}, {"host": host}},
			"list_maintenance":       {{}, {"object": object}},
			"list_outages":           {{}, {"since": now.Add(-time.Hour).Format(time.RFC3339)}},
			"query_metrics":          {{"query": "node_load1"}, {"query": "node_load1", "start": fmt.Sprint(now.Unix() - 600), "end": fmt.Sprint(now.Unix()), "step": "1m"}},
			"get_insights":           {{}, {"label": "env=prod"}},
			"insights_overview":      {{}},
			"insights_reliability":   {{}},
			"insights_by_object":     {{"limit": 3}},
			"insights_by_label":      {{"label_key": "env"}},
			"insights_noise":         {{}},
			"search_guide":           {{"q": "backup"}, {"q": "cópia", "lang": "pt-BR"}},
			"read_guide":             {{"id": section}},
			"search_knowledge":       {{}, {"q": "disk"}},
			"get_knowledge_entry":    {{"id": number(entry)}},
			"create_knowledge_draft": {{"type": "note", "title": "From a tool", "body": "x", "subjects": []string{object}}},
			"acknowledge_incident":   {{"id": number(open)}},
			"start_maintenance":      {{"object": object, "minutes": 5}},
			"end_maintenance":        {{}}, // the window start_maintenance opened, filled in below
			"set_on_demand":          {{"host": host, "on": true}, {"host": host, "on": false}},
		}
		holds := map[string]string{ // an answer that is empty is not an answer
			"query_metrics": `"values?":\[`, "list_containers": container, "search_knowledge": "Reads", "search_guide": `"id"`,
		}
		for _, tool := range mcp.Tools {
			if len(calls[tool.Name]) == 0 {
				t.Errorf("%s is never called: add its call to this test", tool.Name)
			}
			for _, a := range calls[tool.Name] {
				code, raw := do("POST", "/api/v1/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
					"params": map[string]any{"name": tool.Name, "arguments": a}}, "Authorization", "Bearer "+token)
				var out struct {
					Result struct {
						IsError bool
						Content []struct{ Text string }
					}
				}
				if err := json.Unmarshal(raw, &out); err != nil || code != http.StatusOK || out.Result.IsError || len(out.Result.Content) != 1 {
					t.Errorf("%s %v: %d %.300s", tool.Name, a, code, raw)
					continue
				}
				text := out.Result.Content[0].Text
				if want := holds[tool.Name]; want != "" && len(a) > 0 && !regexp.MustCompile(want).MatchString(text) {
					t.Errorf("%s %v does not hold %s: %.300s", tool.Name, a, want, text)
				}
				if tool.Name == "start_maintenance" {
					calls["end_maintenance"][0]["id"] = number(field1([]byte(text), "id"))
				}
			}
		}
	})
}

// field1 is the first value of a field in a JSON answer, at the top or in the first object of a
// list, as text.
func field1(raw []byte, field string) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if key, ok := tok.(string); ok && key == field {
			if v, err := dec.Token(); err == nil {
				return fmt.Sprint(v)
			}
		}
	}
}
