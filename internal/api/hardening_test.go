// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/auth"
)

// TestLoginRefusesCrossSiteForms (spec 082, SC-008): a cross-site HTML form can send text/plain,
// which can be made to parse as JSON; the login takes only a body declared JSON, from the same
// site, so no page elsewhere can sign a browser in to another account.
func TestLoginRefusesCrossSiteForms(t *testing.T) {
	e := newEnv(t, newPassword)
	c := e.client()
	send := func(contentType, fetchSite string) int {
		req, _ := http.NewRequest("POST", e.ts.URL+Prefix+"/auth/login",
			strings.NewReader(`{"username":"admin","password":"`+newPassword+`"}`))
		req.Header.Set("Content-Type", contentType)
		if fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		res, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if got := send("text/plain", ""); got != 415 {
		t.Errorf("text/plain: %d", got)
	}
	if got := send("application/x-www-form-urlencoded", ""); got != 415 {
		t.Errorf("a form: %d", got)
	}
	if got := send("application/json", "cross-site"); got != 403 {
		t.Errorf("cross-site: %d", got)
	}
	if got := send("application/json; charset=utf-8", "same-origin"); got != 200 {
		t.Errorf("the screen's own login: %d", got)
	}
}

// TestLoginLeavesADeviceCookie (spec 082, E7): the cookie that tells a known browser apart goes
// only to the login route and is never readable by scripts.
func TestLoginLeavesADeviceCookie(t *testing.T) {
	e := newEnv(t, newPassword)
	r := e.client().login(auth.DefaultAdminName, newPassword)
	var device *http.Cookie
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == DeviceCookie {
			device = c
		}
	}
	if device == nil || device.Value == "" || device.Path != Prefix+"/auth/login" || !device.HttpOnly || !device.Secure ||
		device.SameSite != http.SameSiteStrictMode {
		t.Fatalf("device cookie: %+v", device)
	}
}

// TestClientAddressBehindTrustedProxy (spec 082, SC-007): X-Forwarded-For names the client only
// when the peer is a trusted proxy, and then the rightmost address that is not one.
func TestClientAddressBehindTrustedProxy(t *testing.T) {
	trusted, err := ParseTrustedProxies("192.0.2.10, 198.51.100.0/24")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		peer, forwarded, want string
	}{
		"no proxy configured is not trusted": {"203.0.113.5:4000", "192.0.2.99", "203.0.113.5"},
		"trusted proxy":                      {"192.0.2.10:4000", "203.0.113.7", "203.0.113.7"},
		"a client's own forged hop":          {"192.0.2.10:4000", "10.0.0.1, 203.0.113.7", "203.0.113.7"},
		"two trusted proxies":                {"192.0.2.10:4000", "203.0.113.8, 198.51.100.4", "203.0.113.8"},
		"trusted proxy, no header":           {"192.0.2.10:4000", "", "192.0.2.10"},
		"garbage hop":                        {"192.0.2.10:4000", "not-an-address", "192.0.2.10"},
		"garbage hop, forged address before": {"192.0.2.10:4000", "203.0.113.66, unknown", "192.0.2.10"},
		"trailing comma":                     {"192.0.2.10:4000", "203.0.113.7,", "203.0.113.7"},
		"doubled comma":                      {"192.0.2.10:4000", "10.0.0.1,, 203.0.113.7", "203.0.113.7"},
		"mapped IPv4":                        {"192.0.2.10:4000", "::ffff:203.0.113.9", "203.0.113.9"},
		"IPv6 client":                        {"192.0.2.10:4000", "2001:db8::7", "2001:db8::7"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-For", tc.forwarded)
		}
		list := trusted
		if strings.HasPrefix(name, "no proxy") {
			list = nil
		}
		if got := ClientAddress(r, list); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if _, err := ParseTrustedProxies("proxy.example.com"); err == nil {
		t.Error("a name accepted")
	}
}

// TestThrottlingBehindAProxy: behind a trusted proxy two clients are throttled apart; without
// trusting it, the proxy's address is everyone's.
func TestThrottlingBehindAProxy(t *testing.T) {
	e := newEnv(t, newPassword)
	e.api.TrustedProxies, _ = ParseTrustedProxies("127.0.0.1, ::1")
	attacker, fromAttacker := e.client(), []string{"X-Forwarded-For", "203.0.113.66"}
	for range 5 {
		e.expect(attacker.do("POST", "/auth/login", map[string]string{"username": "nobody", "password": "wrong-password!"}, fromAttacker...), 401, "invalid_credentials")
	}
	e.expect(attacker.do("POST", "/auth/login", map[string]string{"username": "nobody2", "password": "wrong-password!"}, fromAttacker...), 429, "too_many_attempts")
	owner := e.client()
	e.expect(owner.do("POST", "/auth/login", map[string]string{"username": "admin", "password": newPassword}, "X-Forwarded-For", "203.0.113.1"), 200, "")
	// Not trusting the proxy, the attacker's failures are everyone's: the owner is throttled too.
	e.api.TrustedProxies = nil
	for range 5 {
		_ = attacker.do("POST", "/auth/login", map[string]string{"username": "nobody3", "password": "wrong-password!"}, fromAttacker...)
	}
	e.expect(e.client().do("POST", "/auth/login", map[string]string{"username": "admin", "password": newPassword}, "X-Forwarded-For", "203.0.113.1"), 429, "too_many_attempts")
	// ...except in a browser that signed in before: its device cookie has a counter of its own.
	e.expect(owner.do("POST", "/auth/login", map[string]string{"username": "admin", "password": newPassword}), 200, "")
}

// TestTrustedProxiesForAdministratorsOnly (review finding 18): /status names the trusted proxies to
// an administrator, and to nobody else.
func TestTrustedProxiesForAdministratorsOnly(t *testing.T) {
	e := newEnv(t, newPassword)
	e.api.TrustedProxies, _ = ParseTrustedProxies("192.0.2.10")
	admin := e.client()
	admin.login("admin", newPassword)
	if got := admin.do("GET", "/status", nil).body["trusted_proxies"]; fmt.Sprint(got) != "[192.0.2.10/32]" {
		t.Errorf("administrator: %v", got)
	}
	e.expect(admin.do("POST", "/users", map[string]any{"username": "vera", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	viewer.login("vera", newPassword)
	if r := viewer.do("GET", "/status", nil); r.status != 200 || r.body["trusted_proxies"] != nil {
		t.Errorf("viewer: %d %v", r.status, r.body["trusted_proxies"])
	}
}
