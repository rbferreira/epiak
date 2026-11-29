// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/targets"
)

// TestViewerReadsNoSecret (spec 082, SC-005): a viewer, an operator and a read token never read the
// heartbeat address, a check's header values, body or query string, nor a webhook's query; an
// administrator still reads what they edit, except the heartbeat address, which is never sent.
func TestViewerReadsNoSecret(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := e.client()
	admin.login(auth.DefaultAdminName, newPassword)

	set := admin.do("GET", "/settings", nil)
	e.expect(admin.do("PATCH", "/settings", map[string]any{"heartbeat_url": "https://hc.example.test/ping/hb-secret"},
		"If-Match", fmt.Sprint(set.body["version"])), 200, "")
	chk := admin.do("POST", "/checks", map[string]any{"name": "site", "type": "http", "params": map[string]any{
		"url": "https://app.example.com/health?token=q-secret#f-secret", "method": "POST", "body": "b-secret",
		"headers": map[string]string{"X-API-Key": "h-secret"}}})
	e.expect(chk, 201, "")
	hook := admin.do("POST", "/channels", map[string]any{"name": "hook", "kind": "webhook", "url": "https://hooks.example.com/in?key=w-secret"})
	e.expect(hook, 201, "")
	e.expect(admin.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(admin.do("POST", "/users", map[string]any{"username": "otto", "password": newPassword, "role": "operator"}), 201, "")

	viewer := e.client()
	viewer.login("vera", newPassword)
	operator := e.client()
	operator.login("otto", newPassword)
	r := viewer.do("POST", "/tokens", map[string]any{"name": "dash", "scope": "read"})
	readToken := e.client()
	readToken.token, _ = r.body["value_once"].(string)

	checkID := fmt.Sprint(int(chk.body["id"].(float64)))
	hookID := fmt.Sprint(int(hook.body["id"].(float64)))
	paths := []string{"/settings", "/checks", "/checks/" + checkID, "/channels", "/channels/" + hookID}
	secrets := []string{"hb-secret", "q-secret", "f-secret", "b-secret", "h-secret", "w-secret"}
	for who, c := range map[string]*client{"viewer": viewer, "operator": operator, "read token": readToken} {
		for _, p := range paths {
			raw := c.do("GET", p, nil).raw
			for _, s := range secrets {
				if strings.Contains(raw, s) {
					t.Errorf("%s reads %s in %s: %s", who, s, p, raw)
				}
			}
		}
	}
	got := viewer.do("GET", "/checks/"+checkID, nil).body["params"].(map[string]any)
	if got["url"] != "https://app.example.com/health" || got["headers"].(map[string]any)["X-API-Key"] != "(hidden)" || got["body"] != "(hidden)" {
		t.Errorf("a viewer's check: %v", got)
	}
	s := viewer.do("GET", "/settings", nil).body
	if s["has_heartbeat_url"] != true || s["heartbeat_host"] != "https://hc.example.test" {
		t.Errorf("a viewer's settings: %v", s)
	}

	// The administrator edits checks, targets and channels, so reads them whole; never the heartbeat.
	for p, want := range map[string]string{"/checks/" + checkID: "h-secret", "/channels/" + hookID: "w-secret"} {
		if !strings.Contains(admin.do("GET", p, nil).raw, want) {
			t.Errorf("the administrator does not read %s in %s", want, p)
		}
	}
	if strings.Contains(admin.do("GET", "/settings", nil).raw, "hb-secret") {
		t.Error("the administrator's settings carry the heartbeat address")
	}
}

// TestTargetQueryHiddenBelowAdmin: a target's query string, often an exporter's token, is cut for
// anyone who cannot edit targets (spec 082, SC-005).
func TestTargetQueryHiddenBelowAdmin(t *testing.T) {
	v := targetView{Target: targets.Target{Name: "node", URL: "http://192.0.2.10:9100/metrics?token=t-secret"}}
	for who, p := range map[string]auth.Principal{
		"viewer":                        {User: auth.User{Role: auth.RoleViewer}, Scope: auth.ScopeReadWrite},
		"an administrator's read token": {User: auth.User{Role: auth.RoleAdmin}, Scope: auth.ScopeRead, TokenID: 1},
	} {
		if got := targetFor(p, v).URL; got != "http://192.0.2.10:9100/metrics" {
			t.Errorf("%s: %q", who, got)
		}
	}
	if got := targetFor(auth.Principal{User: auth.User{Role: auth.RoleAdmin}, Scope: auth.ScopeReadWrite}, v).URL; got != v.URL {
		t.Errorf("administrator: %q", got)
	}
}
