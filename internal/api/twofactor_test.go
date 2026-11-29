// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/events"
)

// totpCode computes the six digits an authenticator app shows for a base32 secret at t, as a
// person's phone does: the test does not call Epiak's own code for it.
func totpCode(t testing.TB, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/30)) //nolint:gosec // a positive time
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[off:off+4])&0x7fffffff)%1_000_000)
}

// enrol turns two-factor on for a signed-in client and returns the secret and recovery codes.
func enrol(t *testing.T, e *env, c *client) (string, []string) {
	t.Helper()
	r := c.do("POST", "/me/two-factor/setup", map[string]any{})
	e.expect(r, 200, "")
	secret, _ := r.body["secret"].(string)
	if !strings.HasPrefix(r.body["uri"].(string), "otpauth://totp/Epiak:") || secret == "" {
		t.Fatalf("setup: %v", r.body)
	}
	e.expect(c.do("POST", "/me/two-factor/enable", map[string]any{"code": "000000"}), 401, "invalid_code")
	r = c.do("POST", "/me/two-factor/enable", map[string]any{"code": totpCode(t, secret, e.clock.Now())})
	e.expect(r, 200, "")
	c.csrf, _ = r.body["csrf_token"].(string)
	var codes []string
	for _, v := range r.body["recovery_codes"].([]any) {
		codes = append(codes, v.(string))
	}
	if len(codes) != 10 {
		t.Fatalf("recovery codes: %v", codes)
	}
	return secret, codes
}

// TestTwoFactorOverHTTP walks US1 and US2 (SC-002, SC-006, SC-013).
func TestTwoFactorOverHTTP(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.client()
	a.login("admin", newPassword)
	secret, codes := enrol(t, e, a)
	e.expect(a.do("GET", "/me", nil), 200, "") // the caller moved to the new session
	if r := a.do("GET", "/me/two-factor", nil); r.body["enabled"] != true || r.body["recovery_codes_left"] != float64(10) {
		t.Fatalf("state: %v", r.body)
	}

	b := e.client()
	r := b.do("POST", "/auth/login", map[string]string{"username": "admin", "password": newPassword})
	pending, _ := r.body["pending"].(string)
	if r.status != 200 || pending == "" || r.header.Get("Set-Cookie") != "" {
		t.Fatalf("password step: %d %v %q", r.status, r.body, r.header.Get("Set-Cookie"))
	}
	e.expect(b.do("GET", "/me", nil), 401, "unauthenticated")
	bearer := e.client()
	bearer.token = pending
	e.expect(bearer.do("GET", "/me", nil), 401, "unauthenticated")
	e.expect(b.do("POST", "/auth/login/second-factor", map[string]string{"pending": pending, "code": "12345"}), 401, "invalid_code")
	e.clock.Advance(30 * time.Second)
	r = b.do("POST", "/auth/login/second-factor", map[string]string{"pending": pending, "code": totpCode(t, secret, e.clock.Now())})
	e.expect(r, 200, "")
	b.csrf, _ = r.body["csrf_token"].(string)
	if me := b.do("GET", "/me", nil); me.body["two_factor"] != true {
		t.Errorf("me: %v", me.body)
	}
	e.expect(b.do("POST", "/auth/login/second-factor", map[string]string{"pending": pending, "code": "123456"}), 401, "sign_in_expired")

	// A recovery code, then how many are left.
	c := e.client()
	r = c.do("POST", "/auth/login", map[string]string{"username": "admin", "password": newPassword})
	r = c.do("POST", "/auth/login/second-factor", map[string]string{"pending": r.body["pending"].(string), "recovery_code": codes[0]})
	if r.status != 200 || r.body["recovery_codes_left"] != float64(9) {
		t.Fatalf("recovery code: %d %v", r.status, r.body)
	}

	// Re-authentication with a code.
	e.clock.Advance(auth.ReauthWindow + 30*time.Second)
	e.expect(b.do("POST", "/tokens", map[string]any{"name": "x", "scope": "read"}), 403, "reauth_required")
	e.expect(b.do("POST", "/auth/reauth", map[string]any{"password": newPassword}), 401, "invalid_code")
	e.expect(b.do("POST", "/auth/reauth", map[string]any{"password": newPassword, "code": totpCode(t, secret, e.clock.Now())}), 200, "")
	e.expect(b.do("POST", "/tokens", map[string]any{"name": "x", "scope": "read"}), 201, "")

	// SC-013: no audit entry holds the secret, a code or a recovery code.
	entries, err := e.audit.List(context.Background(), audit.Filter{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, en := range entries {
		actions[en.Action] = true
		raw, _ := json.Marshal(en)
		for _, s := range append([]string{secret, pending}, codes...) {
			if strings.Contains(string(raw), s) {
				t.Errorf("audit entry %s holds a secret", en.Action)
			}
		}
	}
	for _, want := range []string{"two_factor.enable", "two_factor.recovery_used", "login.failed", "reauth", "reauth.failed"} {
		if !actions[want] {
			t.Errorf("no audit entry %s", want)
		}
	}
	if s := a.rawGet("/me/two-factor"); strings.Contains(s, secret) {
		t.Error("the state shows the secret")
	}
}

// TestEnrolmentStage (SC-008): under a policy that requires it, an administrator without it can
// only set it up; the policy cannot be required by someone who has none.
func TestEnrolmentStage(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.client()
	a.login("admin", newPassword)
	e.expect(a.do("PUT", "/settings/two-factor", map[string]any{"policy": "admins"}), 409, "two_factor_enable_first")
	e.expect(a.do("POST", "/users", map[string]any{"username": "olga", "password": newPassword, "role": "admin"}), 201, "")
	enrol(t, e, a)
	e.expect(a.do("PUT", "/settings/two-factor", map[string]any{"policy": "sometimes"}), 400, "invalid_choice")
	e.expect(a.do("PUT", "/settings/two-factor", map[string]any{"policy": "admins"}), 200, "")

	o := e.client()
	r := o.login("olga", newPassword)
	if r.status != 200 || r.body["must_set_up_two_factor"] != true {
		t.Fatalf("login: %d %v", r.status, r.body)
	}
	e.expect(o.do("GET", "/settings", nil), 403, "two_factor_setup_required")
	e.expect(o.do("GET", "/users", nil), 403, "two_factor_setup_required")
	e.expect(o.do("GET", "/me/sessions", nil), 403, "two_factor_setup_required")
	if me := o.do("GET", "/me", nil); me.body["must_set_up_two_factor"] != true {
		t.Errorf("me: %v", me.body)
	}
	enrol(t, e, o)
	e.expect(o.do("GET", "/settings", nil), 200, "")
	e.expect(o.do("POST", "/me/two-factor/disable", map[string]any{}), 409, "two_factor_required")

	// An administrator resets olga's: her sessions end, and she sets it up at the next sign-in.
	users := a.do("GET", "/users", nil)
	var olga string
	for _, u := range users.list {
		if m := u.(map[string]any); m["username"] == "olga" {
			olga = fmt.Sprint(int(m["id"].(float64)))
			if m["two_factor"] != true {
				t.Errorf("users list: %v", m)
			}
		}
	}
	e.expect(a.do("POST", "/users/"+olga+"/two-factor/reset", map[string]any{}), 204, "")
	e.expect(o.do("GET", "/me", nil), 401, "unauthenticated")
	if r := o.login("olga", newPassword); r.body["must_set_up_two_factor"] != true {
		t.Errorf("after the reset: %v", r.body)
	}
	e.expect(a.do("POST", "/users/1/two-factor/reset", map[string]any{}), 400, "reset_own_two_factor")
}

// TestSessionsEndedOverHTTP (SC-010): a session ended from another one answers 401 at once.
func TestSessionsEndedOverHTTP(t *testing.T) {
	e := newEnv(t, newPassword)
	phone, desk := e.client(), e.client()
	phone.login("admin", newPassword)
	desk.login("admin", newPassword)
	list := desk.do("GET", "/me/sessions", nil)
	if len(list.list) != 2 {
		t.Fatalf("sessions: %v", list.list)
	}
	var other string
	for _, s := range list.list {
		if m := s.(map[string]any); m["current"] != true {
			other = m["id"].(string)
		}
	}
	e.expect(desk.do("DELETE", "/me/sessions/"+other, nil), 204, "")
	e.expect(phone.do("GET", "/me", nil), 401, "unauthenticated")
	e.expect(desk.do("DELETE", "/me/sessions/nope", nil), 404, "not_found")

	phone.login("admin", newPassword)
	r := desk.do("POST", "/me/sessions/end-others", map[string]any{})
	if r.status != 200 || r.body["ended"] != float64(1) {
		t.Fatalf("end others: %d %v", r.status, r.body)
	}
	e.expect(phone.do("GET", "/me", nil), 401, "unauthenticated")
	e.expect(desk.do("GET", "/me", nil), 200, "")

	// An administrator ends another user's sessions.
	e.expect(desk.do("POST", "/users", map[string]any{"username": "vic", "password": newPassword, "role": "viewer"}), 201, "")
	v := e.client()
	v.login("vic", newPassword)
	e.expect(v.do("GET", "/users/1/sessions", nil), 403, "forbidden")
	users := desk.do("GET", "/users", nil)
	for _, u := range users.list {
		if m := u.(map[string]any); m["username"] == "vic" {
			id := fmt.Sprint(int(m["id"].(float64)))
			if l := desk.do("GET", "/users/"+id+"/sessions", nil); len(l.list) != 1 {
				t.Errorf("vic's sessions: %v", l.list)
			}
			e.expect(desk.do("DELETE", "/users/"+id+"/sessions", nil), 200, "")
		}
	}
	e.expect(v.do("GET", "/me", nil), 401, "unauthenticated")
}

// A session ended from another browser loses its live stream within seconds, not at its next
// request (review of spec 089, finding 2).
func TestEndedSessionEndsItsStream(t *testing.T) {
	e := newEnv(t, newPassword)
	e.api.Events = events.NewHub(4)
	phone, desk := e.client(), e.client()
	phone.login("admin", newPassword)
	desk.login("admin", newPassword)
	lines := stream(t, e, phone)
	var other string
	for _, s := range desk.do("GET", "/me/sessions", nil).list {
		if m := s.(map[string]any); m["current"] != true {
			other = m["id"].(string)
		}
	}
	e.expect(desk.do("DELETE", "/me/sessions/"+other, nil), 204, "")
	deadline := time.After(recheck + 5*time.Second)
	for done := false; !done; {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream closed without its bye")
			}
			done = l == "event: bye"
		case <-deadline:
			t.Fatal("the ended session's stream is still open")
		}
	}
}
