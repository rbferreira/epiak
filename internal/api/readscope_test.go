// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strconv"
	"strings"
	"testing"
)

// readOnlyPosts are the non-GET routes a read-scope token may still call, because they change
// nothing. Every other change is refused to it, whatever permission the route asks for.
var readOnlyPosts = map[string]bool{
	"POST " + Prefix + "/channels/{id}/preview": true,
}

// TestReadTokenCannotWrite: a leaked read token must not revoke tokens, change its owner or
// touch charts; and a sweep over every registered route keeps new ones honest.
func TestReadTokenCannotWrite(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := e.client()
	e.expect(admin.login("admin", newPassword), 200, "")

	r := admin.do("POST", "/tokens", map[string]any{"name": "automation", "scope": "read-write"})
	e.expect(r, 201, "")
	other := int64(r.body["id"].(float64))
	ro := tokenClient(t, e, admin, "read")

	e.expect(ro.do("DELETE", "/tokens/"+strconv.FormatInt(other, 10), nil), 403, "session_required") // no token revokes (spec 082)
	if l := admin.do("GET", "/tokens", nil); len(l.list) != 2 {
		t.Fatalf("the read token revoked a token: %v", l.list)
	}
	e.expect(ro.do("PATCH", "/users/1", map[string]any{"language": "pt-BR"}, "If-Match", "1"), 403, "session_required")

	for _, route := range e.api.Routes() {
		method, path, _ := strings.Cut(route, " ")
		if method == "GET" || method == "HEAD" || e.api.access[route].public { // the sign-in steps and a panel's claim
			continue
		}
		path = strings.TrimPrefix(path, Prefix)
		for _, p := range []string{"{id}", "{name}", "{action}", "{feature}", "{key...}"} {
			path = strings.ReplaceAll(path, p, "1")
		}
		got := ro.do(method, path, map[string]any{}, "If-Match", "1")
		if readOnlyPosts[route] {
			if got.status == 403 {
				t.Errorf("%s refused to a read token", route)
			}
			continue
		}
		if got.status != 403 {
			t.Errorf("%s answered %d to a read token, want 403", route, got.status)
		}
	}
}
