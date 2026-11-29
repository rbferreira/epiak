// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

// target is a server a check can be pointed at: it answers a fixed body and keeps the
// Authorization it was sent, so a test can say whether a stored secret left Epiak.
type target struct {
	*httptest.Server
	mu   sync.Mutex
	auth []string
}

func newTarget(t *testing.T, body string) *target {
	t.Helper()
	tg := &target{}
	tg.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tg.mu.Lock()
		tg.auth = append(tg.auth, r.Header.Get("Authorization"))
		tg.mu.Unlock()
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(tg.Close)
	return tg
}

func (tg *target) seen() []string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return append([]string{}, tg.auth...)
}

// httpTest is the body of a test of an HTTP check against url.
func httpTest(url string, params map[string]any) map[string]any {
	p := map[string]any{"url": url}
	for k, v := range params {
		p[k] = v
	}
	return map[string]any{"name": "site", "type": "http", "params": p}
}

// Spec 088: a test runs the check once and stores nothing.
func TestCheckTest(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	tg := newTarget(t, `{"status":"degraded","queue":{"depth":120}}`)
	before := tableCounts(t, e)
	audited := len(a.do("GET", "/audit", nil).list)

	r := a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "status", "json_op": "equals", "json_value": "degraded"}))
	e.expect(r, 200, "")
	if r.body["state"] != "up" || r.body["reason"] != nil {
		t.Fatalf("a passing test: %v", r.body)
	}
	if _, ok := r.body["latency_ms"].(float64); !ok {
		t.Errorf("latency: %v", r.body["latency_ms"])
	}
	if d, _ := r.body["detail"].(map[string]any); d["json_found"] != "degraded" {
		t.Errorf("the value found: %v", r.body["detail"])
	}
	// Nothing was stored in any table but the audit log, which gained exactly one entry.
	after := tableCounts(t, e)
	for table, n := range before {
		if table != "audit_log" && after[table] != n {
			t.Errorf("a test changed %s: %d rows, was %d", table, after[table], n)
		}
	}
	if n := len(a.do("GET", "/audit", nil).list); n != audited+1 || after["audit_log"] != before["audit_log"]+1 {
		t.Errorf("audit entries: %d, was %d", n, audited)
	}
	if n := len(a.do("GET", "/incidents?state=all", nil).list); n != 0 {
		t.Errorf("a test opened an incident: %d", n)
	}
}

// tableCounts is the number of rows of every table: what a test must leave as it found it.
func tableCounts(t *testing.T, e *env) map[string]int {
	t.Helper()
	rows, err := e.api.DB.Read().Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, n := range names {
		var c int
		if err := e.api.DB.Read().QueryRow(`SELECT count(*) FROM "` + n + `"`).Scan(&c); err != nil {
			t.Fatal(err)
		}
		out[n] = c
	}
	return out
}

// A failing expectation answers the prober's own code with its parameters, the words the reader
// reads, and what the path found.
func TestCheckTestFailure(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	tg := newTarget(t, `{"status":"degraded"}`)
	r := a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "status", "json_op": "equals", "json_value": "ok"}))
	e.expect(r, 200, "")
	reason, _ := r.body["reason"].(map[string]any)
	if r.body["state"] != "down" || reason["code"] != "http_json_equals" {
		t.Fatalf("a failing expectation: %v", r.body)
	}
	params, _ := reason["params"].([]any)
	if len(params) != 3 || params[0] != "status" || params[1] != "ok" || params[2] != "degraded" {
		t.Errorf("the reason's parameters: %v", params)
	}
	d, _ := r.body["detail"].(map[string]any)
	if d["json_found"] != "degraded" || d["reason_text"] != "status is degraded, expected ok" {
		t.Errorf("detail: %v", d)
	}
	// A path that leads nowhere says so, and there is no value to show.
	r = a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "data.state"}))
	e.expect(r, 200, "")
	if reason, _ = r.body["reason"].(map[string]any); reason["code"] != "http_json_missing" {
		t.Fatalf("a missing path: %v", r.body)
	}
	if d, _ = r.body["detail"].(map[string]any); d["json_found"] != nil {
		t.Errorf("a missing path has no value: %v", d)
	}
}

// The input is refused exactly as creating the check refuses it, and only those who may edit a
// check may test one.
func TestCheckTestValidationAndRoles(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	bad := httpTest("ftp://web1.example.com/", nil)
	tested, created := a.do("POST", "/checks/test", bad), a.do("POST", "/checks", bad)
	e.expect(tested, 400, "invalid_url")
	e.expect(created, 400, "invalid_url")
	if fmt.Sprint(tested.body["params"]) != fmt.Sprint(created.body["params"]) || tested.body["message"] != created.body["message"] {
		t.Errorf("test: %v, create: %v", tested.body, created.body)
	}
	e.expect(a.do("POST", "/checks/test", map[string]any{"type": "http"}), 400, "invalid_input")
	e.expect(a.do("POST", "/checks/test", map[string]any{"id": 4242, "name": "site", "type": "tcp",
		"params": map[string]any{"address": "192.0.2.10", "port": 443}}), 404, "not_found")

	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	v := e.client()
	e.expect(v.login("ana", newPassword), 200, "")
	e.expect(v.do("POST", "/checks/test", httpTest("https://web1.example.com/", nil)), 403, "forbidden")
	ro := tokenClient(t, e, a, "read")
	e.expect(ro.do("POST", "/checks/test", httpTest("https://web1.example.com/", nil)), 403, "forbidden")

	raw, err := os.ReadFile(screensFile)
	if err != nil {
		t.Fatal(err)
	}
	var screens map[string]string
	if err := json.Unmarshal(raw, &screens); err != nil {
		t.Fatal(err)
	}
	if screens["POST /checks/test"] != "routes/CheckForm.tsx" {
		t.Errorf("the route's screen: %q", screens["POST /checks/test"])
	}
}

// The stored secret of the check being edited is used while the address is the stored one, and
// never sent to an address somebody has just written in the form.
func TestCheckTestStoredSecret(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	here, there := newTarget(t, `{"status":"ok"}`), newTarget(t, `{"status":"ok"}`)
	r := a.do("POST", "/checks", map[string]any{"name": "site", "type": "http",
		"params": map[string]any{"url": here.URL, "auth_kind": "bearer"}, "secret": "tok-stored"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	test := func(url, secret string) resp {
		in := httpTest(url, map[string]any{"auth_kind": "bearer"})
		in["id"] = id
		if secret != "" {
			in["secret"] = secret
		}
		return a.do("POST", "/checks/test", in)
	}

	e.expect(test(here.URL, ""), 200, "")
	if got := here.seen(); len(got) != 1 || got[0] != "Bearer tok-stored" {
		t.Errorf("the stored secret was not used: %v", got)
	}
	e.expect(test(there.URL, ""), 400, "auth_incomplete")
	if got := there.seen(); len(got) != 0 {
		t.Errorf("the stored secret went to another address: %v", got)
	}
	e.expect(test(there.URL, "tok-new"), 200, "")
	if got := there.seen(); len(got) != 1 || got[0] != "Bearer tok-new" {
		t.Errorf("the secret typed again: %v", got)
	}
	// None of it changed the check.
	if c := a.do("GET", fmt.Sprintf("/checks/%d", id), nil); c.body["version"] != float64(1) || c.body["has_secret"] != true {
		t.Errorf("the test changed the check: %v", c.body)
	}
}

// One test in flight per caller: a second concurrent one is refused, and the slot is free after.
func TestCheckTestOneAtATime(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}))
	defer srv.Close()
	in := httpTest(srv.URL, nil)
	var first resp
	done := make(chan struct{})
	go func() { first = a.do("POST", "/checks/test", in); close(done) }()
	<-entered
	e.expect(a.do("POST", "/checks/test", in), 429, "check_test_busy")
	close(release)
	<-done
	e.expect(first, 200, "")
	e.expect(a.do("POST", "/checks/test", in), 200, "")
}
