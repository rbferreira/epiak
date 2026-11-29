// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
)

// TestMeCarriesCSRF: a page reloaded with its session cookie gets its CSRF token back from GET /me
// (spec 004, research R3); a token caller gets none, since it needs none.
func TestMeCarriesCSRF(t *testing.T) {
	e := newEnv(t, "")
	admin := e.client()
	e.expect(admin.login(auth.DefaultAdminName, e.oneTime), 200, "")
	e.expect(admin.do("POST", "/auth/password", map[string]string{"current_password": e.oneTime, "new_password": newPassword}), 200, "")

	reloaded := *admin
	reloaded.csrf = "" // a reload: the cookie survives, the token in memory does not
	r := reloaded.do("GET", "/me", nil)
	e.expect(r, 200, "")
	if r.body["csrf_token"] != admin.csrf || r.body["kind"] != "user" || r.body["username"] != auth.DefaultAdminName {
		t.Fatalf("GET /me: %v", r.body)
	}

	r = admin.do("POST", "/tokens", map[string]any{"name": "script", "scope": "read"})
	e.expect(r, 201, "")
	script := e.client()
	script.token, _ = r.body["value_once"].(string)
	r = script.do("GET", "/me", nil)
	e.expect(r, 200, "")
	if _, ok := r.body["csrf_token"]; ok || r.body["kind"] != "user" {
		t.Fatalf("GET /me with a token: %v", r.body)
	}
}

// TestOwnPreferences: a viewer changes their own language and UTC switch, and nothing else.
func TestOwnPreferences(t *testing.T) {
	e := newEnv(t, "")
	admin := e.client()
	e.expect(admin.login(auth.DefaultAdminName, e.oneTime), 200, "")
	e.expect(admin.do("POST", "/auth/password", map[string]string{"current_password": e.oneTime, "new_password": newPassword}), 200, "")
	r := admin.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))

	vera := e.client()
	e.expect(vera.login("vera", newPassword), 200, "")
	me := vera.do("GET", "/me", nil)
	if me.body["utc"] != false {
		t.Fatalf("utc before: %v", me.body)
	}
	path := "/users/" + strconv.FormatInt(id, 10)
	r = vera.do("PATCH", path, map[string]any{"utc": true, "language": "pt-BR"}, "If-Match", "1")
	e.expect(r, 200, "")
	if r.body["utc"] != true || r.body["language"] != "pt-BR" {
		t.Fatalf("after: %v", r.body)
	}
	e.expect(vera.do("PATCH", path, map[string]any{"role": "admin"}, "If-Match", "2"), 403, "forbidden")
}
