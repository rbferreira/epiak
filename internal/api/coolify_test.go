// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/bench/coolifysim/sim"
	"github.com/rbferreira/epiak/internal/coolify"
)

type noCoolifyReaders struct{}

func (noCoolifyReaders) Status(string) coolify.Status { return coolify.Status{Health: "unknown"} }

// Adding a Coolify instance (spec 012): a certificate to confirm, a token Coolify refuses, a
// test that changes nothing, the token never returned, and a change of host that needs the token.
func TestCoolifyInstances(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	s := sim.New()
	plain := httptest.NewServer(s)
	t.Cleanup(plain.Close)
	in := map[string]any{"name": "lab", "url": plain.URL, "secret": sim.Token}

	// The test reads it and says what would happen, changing nothing.
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "node-b", "address": "192.0.2.12"}), 201, "")
	r := a.do("POST", "/coolify/test", in)
	e.expect(r, 200, "")
	if r.body["servers"] != 3.0 || r.body["resources"] != 8.0 || r.body["skipped"] != 1.0 || r.body["version"] != "4.7.5" {
		t.Fatalf("test: %v", r.body)
	}
	if adopt := r.body["would_adopt"].([]any); len(adopt) != 1 || adopt[0] != "node-b" {
		t.Fatalf("would adopt %v", adopt)
	}
	if add := r.body["would_add"].([]any); len(add) != 10 { // 2 servers and 8 resources
		t.Fatalf("would add %d: %v", len(add), add)
	}
	if hs := a.do("GET", "/hosts", nil).list; len(hs) != 1 {
		t.Fatalf("the test changed the hosts: %v", hs)
	}
	if cs := a.do("GET", "/coolify/instances", nil).list; len(cs) != 0 {
		t.Fatalf("the test saved the instance: %v", cs)
	}

	// A token Coolify refuses, an address that does not parse, a name that is not one.
	bad := map[string]any{"name": "lab", "url": plain.URL, "secret": "1|wrong"}
	e.expect(a.do("POST", "/coolify/test", bad), 422, "coolify_token_refused")
	e.expect(a.do("POST", "/coolify/instances", bad), 422, "coolify_token_refused")
	e.expect(a.do("POST", "/coolify/instances", map[string]any{"name": "lab", "url": "https://u:p@x", "secret": "1|a"}), 400, "invalid_coolify_url")
	e.expect(a.do("POST", "/coolify/instances", map[string]any{"name": "Lab", "url": plain.URL, "secret": "1|a"}), 400, "invalid_name")
	e.expect(a.do("POST", "/coolify/instances", map[string]any{"name": "lab", "url": plain.URL}), 400, "secret_required")
	if n := s.NonGET(); len(n) != 0 {
		t.Fatalf("a request that is not GET reached Coolify: %v", n)
	}

	// An unknown certificate: its fingerprint comes back to be confirmed, then pinned.
	tls := httptest.NewTLSServer(sim.New())
	t.Cleanup(tls.Close)
	secure := map[string]any{"name": "lab", "url": tls.URL, "secret": sim.Token}
	r = a.do("POST", "/coolify/test", secure)
	e.expect(r, 422, "coolify_tls_unknown")
	fp := coolify.Fingerprint(tls.Certificate().Raw)
	if r.body["params"].(map[string]any)["fingerprint"] != fp {
		t.Fatalf("fingerprint %v, want %s", r.body, fp)
	}
	e.expect(a.do("POST", "/coolify/test", map[string]any{"name": "lab", "url": tls.URL, "secret": sim.Token, "tls_fingerprint": fp}), 200, "")

	// Saved; the token never comes back.
	r = a.do("POST", "/coolify/instances", in)
	e.expect(r, 201, "")
	if r.body["has_secret"] != true || r.body["secret"] != nil || r.body["interval_s"] != 60.0 {
		t.Fatalf("created: %v", r.body)
	}
	for _, path := range []string{"/coolify/instances", "/coolify/instances/lab"} {
		if raw := a.do("GET", path, nil).raw; strings.Contains(raw, sim.Token) || strings.Contains(raw, "simulated-read-token") {
			t.Fatalf("%s returned the token: %s", path, raw)
		}
	}
	e.expect(a.do("POST", "/coolify/instances", in), 409, "name_taken")
	e.expect(a.do("POST", "/coolify/instances/lab/test", nil), 200, "")

	// A changed token is contacted again before it is saved; the name cannot change; an address
	// on another host needs the token again, and nothing is contacted before that is refused.
	e.expect(a.do("PATCH", "/coolify/instances/lab", map[string]any{"secret": "1|wrong"}, "If-Match", "1"), 422, "coolify_token_refused")
	e.expect(a.do("PATCH", "/coolify/instances/lab", map[string]any{"interval_s": 120}, "If-Match", "1"), 200, "")
	e.expect(a.do("PATCH", "/coolify/instances/lab", map[string]any{"name": "other"}, "If-Match", "2"), 400, "coolify_rename")
	before := len(s.Requests())
	e.expect(a.do("PATCH", "/coolify/instances/lab", map[string]any{"url": "http://attacker.example:8000"}, "If-Match", "2"), 400, "new_address_needs_key")
	if len(s.Requests()) != before {
		t.Fatal("the stored token was sent before the new address was refused")
	}

	// Removed.
	e.expect(a.do("DELETE", "/coolify/instances/lab", nil, "If-Match", "1"), 409, "version_conflict")
	e.expect(a.do("DELETE", "/coolify/instances/lab", nil, "If-Match", "2"), 204, "")
	e.expect(a.do("GET", "/coolify/instances/lab", nil), 404, "not_found")
}
