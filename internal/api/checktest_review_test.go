// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// A test leaves exactly one audit entry: who, the kind, the address without its query string or
// credentials, and whether it was up. Never the secret, never the answer.
func TestCheckTestAudit(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	tg := newTarget(t, `{"status":"the-body-must-not-be-logged"}`)
	r := a.do("POST", "/checks", map[string]any{"name": "site", "type": "http",
		"params": map[string]any{"url": tg.URL + "/health?token=in-the-query", "auth_kind": "bearer"}, "secret": "tok-stored"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	before := len(a.do("GET", "/audit", nil).list)

	in := httpTest(tg.URL+"/health?token=in-the-query#frag", map[string]any{"auth_kind": "bearer", "json_path": "status", "json_op": "exists"})
	in["id"] = id
	in["secret"] = "tok-typed"
	e.expect(a.do("POST", "/checks/test", in), 200, "")
	in["id"] = nil // a check not saved yet
	e.expect(a.do("POST", "/checks/test", in), 200, "")

	entries := a.do("GET", "/audit", nil).list
	var tests []map[string]any
	for _, x := range entries {
		if m, _ := x.(map[string]any); m["action"] == "check.test" {
			tests = append(tests, m)
		}
	}
	if len(tests) != 2 || len(a.do("GET", "/audit", nil).list) != before+2 {
		t.Fatalf("two tests, two entries: %d of check.test, %d in all, was %d", len(tests), len(a.do("GET", "/audit", nil).list), before)
	}
	for _, m := range tests {
		raw, _ := json.Marshal(m)
		for _, leak := range []string{"tok-stored", "tok-typed", "in-the-query", "frag", "the-body-must-not-be-logged"} {
			if strings.Contains(string(raw), leak) {
				t.Errorf("the audit entry carries %q: %s", leak, raw)
			}
		}
		d, _ := m["detail"].(map[string]any)
		if d["target"] != tg.URL+"/health" || d["type"] != "http" || d["ok"] != true {
			t.Errorf("the entry's detail: %v", d)
		}
	}
	// Each entry says what it tested: the saved check's key, or nothing for a check not saved yet.
	got := map[string]bool{}
	for _, m := range tests {
		o, _ := m["object"].(string)
		got[o] = true
	}
	if !got[fmt.Sprintf("check:%d", id)] || !got[""] || len(got) != 2 {
		t.Errorf("objects: %v", got)
	}
}

// The stored secret is used only for the address it was typed for, whatever trick the address
// plays: nothing is sent to any other.
func TestCheckTestStoredSecretAddressTricks(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	tg := newTarget(t, `{}`)
	other := newTarget(t, `{}`)
	port := tg.URL[strings.LastIndex(tg.URL, ":")+1:]
	stored := "http://localhost:" + port + "/health"
	r := a.do("POST", "/checks", map[string]any{"name": "site", "type": "http",
		"params": map[string]any{"url": stored, "auth_kind": "bearer"}, "secret": "tok-stored"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	test := func(url string, extra map[string]any) resp {
		in := httpTest(url, map[string]any{"auth_kind": "bearer"})
		in["id"] = id
		for k, v := range extra {
			in[k] = v
		}
		return a.do("POST", "/checks/test", in)
	}
	otherPort := other.URL[strings.LastIndex(other.URL, ":")+1:]

	// The address as it is stored, its host in another case, and another path or query on it: the
	// same endpoint, where saving keeps the secret too (spec 082, US3).
	same := []string{stored, "http://LocalHost:" + port + "/health", "http://localhost:" + port + "/other", stored + "?x=1"}
	for _, u := range same {
		e.expect(test(u, nil), 200, "")
	}
	if got := tg.seen(); len(got) != len(same) || slices.ContainsFunc(got, func(h string) bool { return h != "Bearer tok-stored" }) {
		t.Fatalf("the stored secret for the same endpoint: %v", got)
	}
	// Anything else is another address: the secret must be typed again, and nothing is sent.
	for name, c := range map[string]struct {
		url   string
		extra map[string]any
		code  string
	}{
		"another port":           {"http://localhost:" + otherPort + "/health", nil, "auth_incomplete"},
		"a trailing dot":         {"http://localhost.:" + port + "/health", nil, "auth_incomplete"},
		"another scheme":         {"https://localhost:" + port + "/health", nil, "auth_incomplete"},
		"another host":           {"http://127.0.0.1:" + port + "/health", nil, "auth_incomplete"},
		"credentials in the URL": {"http://u:p@localhost:" + port + "/health", nil, "invalid_url"},
		"the secret cleared":     {stored, map[string]any{"secret": ""}, "auth_incomplete"},
	} {
		if r := test(c.url, c.extra); r.status != 400 || r.body["code"] != c.code {
			t.Errorf("%s: %d %v, want 400 %s", name, r.status, r.body, c.code)
		}
	}
	if got := tg.seen(); len(got) != len(same) {
		t.Errorf("a refused test sent a request: %v", got)
	}
	if got := other.seen(); len(got) != 0 {
		t.Errorf("the stored secret went to another address: %v", got)
	}
}

// A redirect does not carry the secret to another port, scheme or host: only the stored address
// sees it.
func TestCheckTestRedirectKeepsTheSecretHome(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	landing := newTarget(t, `{}`)
	var to atomic.Value
	to.Store(landing.URL + "/landed")
	home := newTarget(t, `{}`)
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		home.mu.Lock()
		home.auth = append(home.auth, r.Header.Get("Authorization"))
		home.mu.Unlock()
		if r.URL.Path == "/old" {
			http.Redirect(w, r, to.Load().(string), http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer hop.Close()

	r := a.do("POST", "/checks", map[string]any{"name": "site", "type": "http",
		"params": map[string]any{"url": hop.URL + "/old", "auth_kind": "bearer"}, "secret": "tok-stored"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	test := func() resp {
		in := httpTest(hop.URL+"/old", map[string]any{"auth_kind": "bearer"})
		in["id"] = id
		return a.do("POST", "/checks/test", in)
	}
	// Another port of the very same host name: Go alone would forward the header there.
	e.expect(test(), 200, "")
	if got := landing.seen(); len(got) != 1 || got[0] != "" {
		t.Errorf("the redirect target saw %v, want one request with no Authorization", got)
	}
	// Another name for the same machine.
	to.Store(strings.Replace(landing.URL, "127.0.0.1", "localhost", 1) + "/landed")
	e.expect(test(), 200, "")
	if got := landing.seen(); len(got) != 2 || got[1] != "" {
		t.Errorf("the redirect to another name saw %v", got)
	}
	// Back to the same address: it keeps what it was typed for.
	to.Store(hop.URL + "/new")
	e.expect(test(), 200, "")
	got := home.seen()
	if len(got) < 2 || got[len(got)-1] != "Bearer tok-stored" {
		t.Errorf("a redirect inside the stored address lost the secret: %v", got)
	}
	// A loop ends: the redirect limit still holds.
	to.Store(hop.URL + "/old")
	loop := test()
	e.expect(loop, 200, "")
	if loop.body["state"] != "down" {
		t.Errorf("a redirect loop: %v", loop.body)
	}
}

// What the path found is carried as it is: an empty string is a value, a "|" does not move the
// reason's parameters, and a long value is cut.
func TestCheckTestFoundValues(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	long := strings.Repeat("é", 300)
	tg := newTarget(t, `{"empty":"","pipe":"x|y","long":"`+long+`"}`)

	r := a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "empty", "json_op": "exists"}))
	e.expect(r, 200, "")
	d, _ := r.body["detail"].(map[string]any)
	if v, ok := d["json_found"]; !ok || v != "" {
		t.Errorf("an empty string is a value found: %v", d)
	}

	r = a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "pipe", "json_op": "equals", "json_value": "a|b"}))
	e.expect(r, 200, "")
	reason, _ := r.body["reason"].(map[string]any)
	params, _ := reason["params"].([]any)
	if reason["code"] != "http_json_equals" || len(params) != 3 || params[0] != "pipe" || params[1] != "a|b" || params[2] != "x|y" {
		t.Errorf("the parameters with a | in them: %v", reason)
	}

	r = a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "long", "json_op": "exists"}))
	e.expect(r, 200, "")
	d, _ = r.body["detail"].(map[string]any)
	if v, _ := d["json_found"].(string); utf8.RuneCountInString(v) != 101 || !strings.HasSuffix(v, "…") {
		t.Errorf("a long value is cut at 100 characters: %d", utf8.RuneCountInString(v))
	}

	// A missing path has nothing to show.
	r = a.do("POST", "/checks/test", httpTest(tg.URL, map[string]any{"json_path": "nowhere"}))
	if d, _ = r.body["detail"].(map[string]any); d["json_found"] != nil {
		t.Errorf("a missing path: %v", d)
	}
}

// The default body of the guide runs: with no timeout and no interval the test still has a real
// deadline. A speed check cannot be tested.
func TestCheckTestDefaultsAndSpeed(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	tg := newTarget(t, `{"queue":{"depth":3}}`)
	r := a.do("POST", "/checks/test", map[string]any{"name": "queue", "type": "http",
		"params": map[string]any{"url": tg.URL, "json_path": "queue.depth", "json_op": "less_than", "json_value": "100"}})
	e.expect(r, 200, "")
	if r.body["state"] != "up" {
		t.Errorf("the guide's body: %v", r.body)
	}
	// The largest timeout a check may have is still cut at 15 seconds.
	for in, want := range map[time.Duration]time.Duration{0: maxTestTimeout, -time.Second: maxTestTimeout, time.Second: time.Second,
		maxTestTimeout: maxTestTimeout, time.Hour: maxTestTimeout} {
		if got := testTimeout(in); got != want {
			t.Errorf("testTimeout(%v) = %v, want %v", in, got, want)
		}
	}
	e.expect(a.do("POST", "/checks/test", map[string]any{"name": "speed", "type": "speed",
		"params": map[string]any{"plan_down_mbps": 100}}), 400, "invalid_choice")
}

// block starts a server that holds every request until release is closed, and says when one is in.
func block(t *testing.T) (url string, entered chan struct{}, release func()) {
	t.Helper()
	entered, done := make(chan struct{}, 16), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-done:
		case <-r.Context().Done():
		}
	}))
	var once atomic.Bool
	rel := func() {
		if once.CompareAndSwap(false, true) {
			close(done)
		}
	}
	t.Cleanup(func() { rel(); srv.Close() })
	return srv.URL, entered, rel
}

// One test in flight per user, whatever the sessions and tokens it holds; another user is not held
// up by it; and only a limited number of tests go out in a minute.
func TestCheckTestLimits(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	url, entered, release := block(t)
	token := tokenClient(t, e, a, "read-write")
	e.expect(a.do("POST", "/users", map[string]any{"username": "sam", "password": newPassword, "role": "admin"}), 201, "")
	sam := e.client()
	e.expect(sam.login("sam", newPassword), 200, "")
	quick := newTarget(t, `{}`)

	done := make(chan resp, 1)
	go func() { done <- a.do("POST", "/checks/test", httpTest(url, nil)) }()
	<-entered
	// The same user through a token: still the one in flight.
	e.expect(token.do("POST", "/checks/test", httpTest(quick.URL, nil)), 429, "check_test_busy")
	e.expect(a.do("POST", "/checks/test", httpTest(quick.URL, nil)), 429, "check_test_busy")
	// Another user is not held up.
	e.expect(sam.do("POST", "/checks/test", httpTest(quick.URL, nil)), 200, "")
	release()
	e.expect(<-done, 200, "")
	e.expect(token.do("POST", "/checks/test", httpTest(quick.URL, nil)), 200, "") // the slot came back

	// Twelve a minute for each user, counting the ones above; a refused one does not count.
	e.expect(a.do("POST", "/checks/test", httpTest("ftp://example.test/", nil)), 400, "invalid_url")
	used := 2 // the first and the last above, for a and its token
	for ; used < checkTestsPerMinute; used++ {
		e.expect(a.do("POST", "/checks/test", httpTest(quick.URL, nil)), 200, "")
	}
	over := a.do("POST", "/checks/test", httpTest(quick.URL, nil))
	e.expect(over, 429, "check_test_rate")
	if !strings.Contains(fmt.Sprint(over.body["message"]), "seconds") {
		t.Errorf("the message says how long to wait: %v", over.body["message"])
	}
	e.expect(sam.do("POST", "/checks/test", httpTest(quick.URL, nil)), 200, "")
	e.clock.Advance(61 * time.Second)
	e.expect(a.do("POST", "/checks/test", httpTest(quick.URL, nil)), 200, "")
}

// A client that leaves does not leave a test running with its slot taken, nor does it get a second
// one while the first is still going: the slot comes back when the probe stops.
func TestCheckTestClientLeaves(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	url, entered, release := block(t)
	defer release()
	quick := newTarget(t, `{}`)

	ctx, cancel := context.WithCancel(context.Background())
	body, _ := json.Marshal(httpTest(url, nil))
	req, _ := http.NewRequestWithContext(ctx, "POST", e.ts.URL+Prefix+"/checks/test", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(CSRFHeader, a.csrf)
	gone := make(chan error, 1)
	go func() {
		res, err := a.http.Do(req)
		if err == nil {
			_ = res.Body.Close()
		}
		gone <- err
	}()
	<-entered
	e.expect(a.do("POST", "/checks/test", httpTest(quick.URL, nil)), 429, "check_test_busy")
	cancel()
	if err := <-gone; err == nil {
		t.Fatal("the request was cancelled and still answered")
	}
	// The probe stops with the request: the slot is free again within moments, never held until
	// the check's own timeout.
	deadline := time.Now().Add(5 * time.Second)
	for {
		r := a.do("POST", "/checks/test", httpTest(quick.URL, nil))
		if r.status == 200 {
			break
		}
		if r.status != 429 || time.Now().After(deadline) {
			t.Fatalf("after the client left: %d %v", r.status, r.body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
