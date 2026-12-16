// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/mcp"
)

// routesFile classifies every route: public (no authentication), token (a session or an API token,
// as the role and scope allow) or session (never an API token), spec 082, E2; then, for a route
// that needs the re-authentication window, "reauth" (always) or "reauth-some" (the handler asks
// for some changes only), spec 089.
const routesFile = "testdata/routes.txt"

var updateRoutes = flag.Bool("update-routes", false, "rewrite "+routesFile+" from the registered routes")

func routeClass(acc access) string {
	class := "token"
	switch {
	case acc.public:
		class = "public"
	case acc.sessionOnly:
		class = "session"
	}
	switch acc.reauth {
	case reauthAlways:
		class += " reauth"
	case reauthSome:
		class += " reauth-some"
	}
	return class
}

// TestTokensReachOnlyTheirRoutes (SC-003): every route is classified in testdata/routes.txt, so a
// new route fails until someone decides whether a token may reach it; the classes match what the
// routes enforce; an administrator's read-write token is refused on every session route; and no
// MCP tool sits on a route a token cannot reach.
func TestTokensReachOnlyTheirRoutes(t *testing.T) {
	e := newEnv(t, newPassword)
	got := map[string]string{}
	for route, acc := range e.api.access {
		got[route] = routeClass(acc)
	}
	if *updateRoutes {
		lines := make([]string, 0, len(got))
		for route, class := range got {
			lines = append(lines, class+" "+route)
		}
		sort.Slice(lines, func(i, j int) bool { return routeKey(lines[i]) < routeKey(lines[j]) })
		if err := os.WriteFile(routesFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(routesFile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	line := regexp.MustCompile(`^((?:public|token|session)(?: reauth| reauth-some)?) ([A-Z]+ /\S+)$`)
	for i, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Errorf("%s:%d: %q is not \"<public|token|session> [reauth|reauth-some] METHOD /path\"", routesFile, i+1, l)
			continue
		}
		want[m[2]] = m[1]
		if strings.Contains(m[1], "reauth") && !strings.HasPrefix(m[1], "session") {
			t.Errorf("%s needs the re-authentication window, but a token reaches it", m[2])
		}
	}
	for route, class := range got {
		switch w, ok := want[route]; {
		case !ok:
			t.Errorf("%s is not classified in %s: may an API token reach it?", route, routesFile)
		case w != class:
			t.Errorf("%s is %s in %s but %s in the code", route, w, routesFile, class)
		}
	}
	for route := range want {
		if _, ok := got[route]; !ok {
			t.Errorf("%s: listed in %s but not a route", route, routesFile)
		}
	}

	a := e.client()
	a.login(auth.DefaultAdminName, newPassword)
	r := a.do("POST", "/tokens", map[string]any{"name": "ci", "scope": "read-write"})
	tok := e.client()
	tok.token, _ = r.body["value_once"].(string)
	param := regexp.MustCompile(`\{[^}]+\}`)
	for route, class := range got {
		if !strings.HasPrefix(class, "session") {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		path = param.ReplaceAllString(strings.TrimPrefix(path, Prefix), "1")
		if r := tok.do(method, path, map[string]any{}); r.status != 403 || r.body["code"] != "session_required" {
			t.Errorf("%s with an admin token: %d %v", route, r.status, r.body["code"])
		}
	}
	// The account takeover of the audit, spelled out: a token resets its own owner's password.
	users := a.do("GET", "/users", nil)
	id := fmt.Sprint(int(users.list[0].(map[string]any)["id"].(float64)))
	e.expect(tok.do("PATCH", "/users/"+id, map[string]any{"password": "taken-over-password"}, "If-Match", "1"), 403, "session_required")

	for _, tool := range mcp.Tools {
		if tool.Path == "/query" { // the Prometheus API, its own package, token-authenticated: e2e.TestMCPQueryMetrics
			continue
		}
		route := tool.Method + " " + Prefix + tool.Path
		if got[route] != "token" {
			t.Errorf("MCP tool %s calls %s, which a token cannot reach (%q)", tool.Name, route, got[route])
		}
	}
}

// TestReauthRoutes (spec 089, SC-007): every route marked reauth answers reauth_required to a
// session whose window has closed, and not once the window is open again; PATCH /users/{id} asks
// for it with a password or a role, not for a preference.
func TestReauthRoutes(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.client()
	a.login(auth.DefaultAdminName, newPassword)
	e.clock.Advance(auth.ReauthWindow + time.Second)
	param := regexp.MustCompile(`\{[^}]+\}`)
	marked := 0
	call := func(route string) resp {
		method, path, _ := strings.Cut(route, " ")
		path = param.ReplaceAllString(strings.TrimPrefix(path, Prefix), "1")
		return a.do(method, path, map[string]any{}, "If-Match", "1")
	}
	for route, acc := range e.api.access {
		if acc.reauth != reauthAlways {
			continue
		}
		marked++
		if r := call(route); r.status != 403 || r.body["code"] != "reauth_required" {
			t.Errorf("%s outside the window: %d %v", route, r.status, r.body["code"])
		}
	}
	if marked < 20 {
		t.Errorf("only %d routes need the window", marked)
	}
	users := a.do("GET", "/users", nil)
	id := fmt.Sprint(int(users.list[0].(map[string]any)["id"].(float64)))
	e.expect(a.do("PATCH", "/users/"+id, map[string]any{"password": "another-long-password"}, "If-Match", "1"), 403, "reauth_required")
	e.expect(a.do("PATCH", "/users/"+id, map[string]any{"role": "admin"}, "If-Match", "1"), 403, "reauth_required")
	// Disabling an account can lock the other administrators out (review of spec 089).
	e.expect(a.do("PATCH", "/users/"+id, map[string]any{"disabled": true}, "If-Match", "1"), 403, "reauth_required")
	e.expect(a.do("PATCH", "/users/"+id, map[string]any{"utc": true}, "If-Match", "1"), 200, "") // a preference is not a takeover

	e.expect(a.do("POST", "/auth/reauth", map[string]any{"password": "wrong-password!"}), 401, "invalid_credentials")
	r := a.do("POST", "/auth/reauth", map[string]any{"password": newPassword})
	if r.status != 200 || r.body["active"] != true {
		t.Fatalf("reauth: %d %v", r.status, r.body)
	}
	for route, acc := range e.api.access {
		if acc.reauth == reauthAlways {
			if r := call(route); r.body["code"] == "reauth_required" {
				t.Errorf("%s inside the window: still reauth_required", route)
			}
		}
	}
}

// routeKey sorts routes by path, then method.
func routeKey(line string) string {
	f := strings.Fields(line)
	if len(f) < 3 {
		return line
	}
	return f[len(f)-1] + " " + f[len(f)-2]
}
