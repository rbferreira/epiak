// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// callTool calls one MCP tool and returns its text and whether it is an error.
func callTool(t *testing.T, c *client, name string, args map[string]any) (string, bool) {
	t.Helper()
	_, out := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	res, ok := out["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s: %v", name, out)
	}
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	return text, res["isError"] == true
}

func toolJSON(t *testing.T, c *client, name string, args map[string]any) map[string]any {
	t.Helper()
	text, isErr := callTool(t, c, name, args)
	if isErr {
		t.Fatalf("%s: %s", name, text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("%s: %v in %.200s", name, err, text)
	}
	return m
}

// TestMCPInsightsTools is spec 016: each Insights tool over seeded incidents, its limits and bad
// parameters, and the tokens that may not read.
func TestMCPInsightsTools(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	s := a.do("GET", "/settings", nil)
	e.expect(a.do("PATCH", "/settings", map[string]any{"mcp_enabled": true}, "If-Match", fmt.Sprint(s.body["version"])), 200, "")
	reader := tokenClient(t, e, a, "read")

	now := e.clock.Now()
	ts := func(ago time.Duration) string { return db.FormatTime(now.Add(-ago)) }
	if err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		for _, h := range []struct{ name, labels string }{{"web1", `{"site":"a"}`}, {"web2", `{"site":"b"}`}} {
			if _, err := tx.Exec(`INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES (?, '192.0.2.1', ?, ?, ?)`,
				h.name, h.labels, ts(time.Hour), ts(time.Hour)); err != nil {
				return err
			}
		}
		id := 100
		add := func(root, name string, openedAgo, downFor time.Duration) error {
			id++
			_, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, reason, notified, opened_at, resolved_at, resolution)
				VALUES (?, ?, ?, 'high', 'resolved', 'failed', 1, ?, ?, 'recovered')`, id, root, name, ts(openedAgo), db.FormatTime(now.Add(-openedAgo+downFor)))
			return err
		}
		for i := range 3 {
			if err := add("host:web1", "web1", time.Duration(i+2)*24*time.Hour, 5*time.Minute); err != nil {
				return err
			}
		}
		if err := add("host:web2", "web2", 3*24*time.Hour, 5*time.Hour); err != nil {
			return err
		}
		for i := range 2 {
			if err := add("host:db", "db", time.Duration(i+5)*24*time.Hour, 20*time.Minute); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	period := map[string]any{"from": now.Add(-30 * 24 * time.Hour).Format(time.RFC3339), "to": now.Format(time.RFC3339)}
	with := func(extra map[string]any) map[string]any {
		m := map[string]any{}
		for k, v := range period {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	names := func(m map[string]any) string {
		var out []string
		for _, r := range m["by_object"].([]any) {
			out = append(out, r.(map[string]any)["name"].(string))
		}
		return strings.Join(out, ",")
	}

	// By object: most incidents first, then by time down; the limit cuts and total counts.
	m := toolJSON(t, reader, "insights_by_object", with(nil))
	if got := names(m); got != "web1,db,web2" || m["total"].(float64) != 3 || m["range"] == nil {
		t.Errorf("by object: %v total %v", got, m["total"])
	}
	m = toolJSON(t, reader, "insights_by_object", with(map[string]any{"sort": "down", "limit": 2}))
	if got := names(m); got != "web2,db" || m["total"].(float64) != 3 {
		t.Errorf("by object, down, limit 2: %v total %v", got, m["total"])
	}
	m = toolJSON(t, reader, "insights_by_object", with(map[string]any{"search": "WEB", "label": "site=b"}))
	if got := names(m); got != "web2" {
		t.Errorf("by object, filtered: %v", got)
	}
	m = toolJSON(t, reader, "insights_by_object", map[string]any{"from": period["to"], "to": now.Add(time.Hour).Format(time.RFC3339)})
	if rows, ok := m["by_object"].([]any); !ok || len(rows) != 0 {
		t.Errorf("an empty period must give an empty list, not null: %v", m["by_object"])
	}

	// Overview: opened, without the heatmap or the noise.
	m = toolJSON(t, reader, "insights_overview", with(nil))
	ov := m["overview"].(map[string]any)
	if ov["opened"].(map[string]any)["value"].(float64) != 6 || ov["by_weekday_hour"] != nil || ov["noise"] != nil || len(ov["by_severity"].([]any)) == 0 {
		t.Errorf("overview: %v", ov)
	}
	// Reliability: the recoveries are measured.
	m = toolJSON(t, reader, "insights_reliability", with(nil))
	if m["reliability"].(map[string]any)["recover"].(map[string]any)["count"].(float64) != 6 || m["probable_cause"] == nil {
		t.Errorf("reliability: %v", m)
	}
	// Noise.
	m = toolJSON(t, reader, "insights_noise", with(nil))
	if _, ok := m["noise"].(map[string]any)["messages_sent"]; !ok || m["overview"] != nil {
		t.Errorf("noise: %v", m)
	}
	// By label.
	m = toolJSON(t, reader, "insights_by_label", with(map[string]any{"label_key": "site", "limit": 2}))
	bl := m["by_label"].(map[string]any)
	if bl["key"] != "site" || bl["total"].(float64) != 3 || len(bl["rows"].([]any)) != 2 || bl["series"] != nil || len(m["label_keys"].([]any)) == 0 {
		t.Errorf("by label: %v", m)
	}

	// Bad parameters: the tool's own rules, then the API's, unchanged.
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"insights_by_object", with(map[string]any{"limit": 51}), "from 1 to 50"},
		{"insights_by_object", with(map[string]any{"limit": 0}), "from 1 to 50"},
		{"insights_by_label", with(map[string]any{"label_key": "site", "limit": "many"}), "from 1 to 50"},
		{"insights_by_object", with(map[string]any{"sort": "name"}), "sort must be"},
		{"insights_by_label", with(nil), "label_key is required"},
		{"insights_overview", map[string]any{"to": "yesterday"}, "RFC 3339"},
		{"insights_noise", map[string]any{"from": "yesterday", "to": period["to"]}, "invalid_period"},
		{"insights_reliability", with(map[string]any{"label": "nodelimiter"}), "invalid_input"},
		{"insights_overview", map[string]any{"from": period["to"], "to": period["from"]}, "invalid_period"},
	} {
		if text, isErr := callTool(t, reader, c.tool, c.args); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %v: error %v, %q, want %q", c.tool, c.args, isErr, text, c.want)
		}
	}
	// Without a period the last 30 days apply; the test's clock is not the real one, so only that
	// the call is accepted is checked.
	if _, isErr := callTool(t, reader, "insights_overview", map[string]any{}); isErr {
		t.Error("no period: refused")
	}

	// A session is refused by the endpoint; the answer of a read token equals the API's cut of it.
	if status, out := a.rpc("tools/call", map[string]any{"name": "insights_overview"}); status != 401 || out["code"] != "token_required" {
		t.Errorf("a session: %d %v", status, out)
	}
	q := url.Values{"from": {period["from"].(string)}, "to": {period["to"].(string)}}
	direct := reader.do("GET", "/insights?"+q.Encode(), nil)
	e.expect(direct, 200, "")
	m = toolJSON(t, reader, "insights_noise", with(nil))
	want := direct.body["overview"].(map[string]any)["noise"]
	if fmt.Sprint(m["noise"]) != fmt.Sprint(want) {
		t.Errorf("the tool's noise differs from the API's:\n%v\n%v", m["noise"], want)
	}
	// A revoked token reads nothing.
	for _, x := range a.do("GET", "/tokens", nil).list {
		e.expect(a.do("DELETE", fmt.Sprintf("/tokens/%v", x.(map[string]any)["id"]), nil), 204, "")
	}
	if status, _ := reader.rpc("tools/call", map[string]any{"name": "insights_overview", "arguments": period}); status != 401 {
		t.Errorf("a revoked token: %d", status)
	}
}
