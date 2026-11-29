// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"strings"
	"testing"
)

func statusSecret(link string) string { return link[strings.LastIndex(link, "/")+1:] }

// TestStatusPage walks spec 055: publish, read without a login, never leak, revoke at once.
func TestStatusPage(t *testing.T) {
	e, admin, _ := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "secret-web1", "address": "192.0.2.10",
		"labels": map[string]string{"env": "prod-secret"}}), 201, "")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web2", "address": "192.0.2.11",
		"labels": map[string]string{"env": "prod-secret"}}), 201, "")

	anon := e.client()
	e.expect(anon.do("GET", "/status-pages", nil), 401, "unauthenticated")
	e.expect(anon.do("GET", "/public/status", nil), 404, "not_found") // off by default

	bad := map[string]any{"name": "Services", "entries": []any{map[string]any{"kind": "host", "ref": "secret-web1"}}}
	e.expect(admin.do("POST", "/status-pages", bad), 400, "invalid_input") // a display name is required
	r := admin.do("POST", "/status-pages", map[string]any{"name": "Services", "entries": []any{
		map[string]any{"kind": "host", "ref": "secret-web1", "display_name": "Website"},
		map[string]any{"kind": "label", "ref": "env=prod-secret", "display_name": "Everything"},
	}})
	e.expect(r, 201, "")
	link, _ := r.body["link"].(string)
	secret := statusSecret(link)
	if secret == "" || !strings.Contains(link, "/status/") {
		t.Fatalf("link: %v", r.body)
	}
	id := strconv.FormatInt(int64(r.body["id"].(float64)), 10)

	pub := anon.do("GET", "/public/status/"+secret, nil)
	e.expect(pub, 200, "")
	for _, leak := range []string{"secret-web1", "web2", "192.0.2", "prod-secret", "env"} {
		if strings.Contains(pub.raw, leak) {
			t.Errorf("the public page leaks %q: %s", leak, pub.raw)
		}
	}
	if pub.header.Get("Cache-Control") != "no-store" || pub.header.Get("Set-Cookie") != "" {
		t.Errorf("headers: %v", pub.header)
	}
	entries := pub.body["entries"].([]any)
	if len(entries) != 2 || entries[0].(map[string]any)["name"] != "Website" || len(entries[0].(map[string]any)["days"].([]any)) != 90 {
		t.Errorf("entries: %v", entries)
	}

	// The list never carries the secret.
	if l := admin.do("GET", "/status-pages", nil); strings.Contains(l.raw, secret) {
		t.Errorf("list leaks the secret: %s", l.raw)
	}
	e.expect(anon.do("GET", "/public/status/not-the-secret", nil), 404, "not_found")

	// Open without a secret: only one page, only when chosen.
	if r := admin.do("PATCH", "/status-pages/"+id, map[string]any{"name": "Services", "open": true, "entries": entriesOf(r)}); r.status != 200 {
		t.Fatalf("open: %d %v", r.status, r.body)
	}
	e.expect(anon.do("GET", "/public/status", nil), 200, "")
	e.expect(admin.do("POST", "/status-pages", map[string]any{"name": "Other", "open": true, "entries": []any{
		map[string]any{"kind": "host", "ref": "web2", "display_name": "Two"}}}), 409, "status_page_open_taken")

	// A new link ends the old one at once.
	rot := admin.do("PATCH", "/status-pages/"+id, map[string]any{"name": "Services", "open": true, "entries": entriesOf(r), "rotate": true})
	e.expect(rot, 200, "")
	newSecret := statusSecret(rot.body["link"].(string))
	e.expect(anon.do("GET", "/public/status/"+secret, nil), 404, "not_found")
	e.expect(anon.do("GET", "/public/status/"+newSecret, nil), 200, "")

	// Revoking ends the link and the open switch on the next request, with the cache warm.
	e.expect(admin.do("DELETE", "/status-pages/"+id, nil), 204, "")
	e.expect(anon.do("GET", "/public/status/"+newSecret, nil), 404, "not_found")
	e.expect(anon.do("GET", "/public/status", nil), 404, "not_found")

	seen := map[string]bool{}
	for _, row := range admin.do("GET", "/audit?limit=50", nil).list {
		seen[row.(map[string]any)["action"].(string)] = true
	}
	for _, a := range []string{"status_page.create", "status_page.update", "status_page.rotate", "status_page.revoke"} {
		if !seen[a] {
			t.Errorf("audit lacks %s: %v", a, seen)
		}
	}
}

func entriesOf(r resp) []any {
	out := []any{}
	for _, x := range r.body["entries"].([]any) {
		m := x.(map[string]any)
		out = append(out, map[string]any{"kind": m["kind"], "ref": m["ref"], "display_name": m["display_name"]})
	}
	return out
}

// TestStatusPageRateLimit: the 31st request in a minute from one address is refused (SC-003).
func TestStatusPageRateLimit(t *testing.T) {
	e := newEnv(t, "")
	anon := e.client()
	for i := 0; i < 30; i++ {
		e.expect(anon.do("GET", "/public/status/x", nil), 404, "not_found")
	}
	r := anon.do("GET", "/public/status/x", nil)
	e.expect(r, 429, "status_page_rate_limited")
	if r.header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
}
