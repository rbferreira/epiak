// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

const goodPassword = "correct-horse-battery"

func newService(t *testing.T) (*Service, *clock.Fake) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	return New(d, clk, sealer), clk
}

func TestPasswordHashing(t *testing.T) {
	h, err := hashPassword(goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash format: %s", h)
	}
	h2, _ := hashPassword(goodPassword)
	if h == h2 {
		t.Error("two hashes of the same password are equal (salt not random)")
	}
	if ok, err := verifyPassword(goodPassword, h); !ok || err != nil {
		t.Errorf("right password: ok=%v err=%v", ok, err)
	}
	if ok, _ := verifyPassword(goodPassword+"x", h); ok {
		t.Error("wrong password accepted")
	}
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=1,t=1,p=1$c2FsdA$aGFzaA", "$argon2id$v=19$m=x$a$b"} {
		if _, err := verifyPassword(goodPassword, bad); err == nil {
			t.Errorf("malformed hash %q accepted", bad)
		}
	}
	if err := ValidatePassword("elevenchars"); !errors.Is(err, ErrPasswordTooShort) {
		t.Errorf("11 characters: %v", err)
	}
	if err := ValidatePassword("çãõéíóúâêôàx"); err != nil {
		t.Errorf("12 non-ASCII characters rejected: %v", err)
	}
}

// TestFirstStartNoDefaultPassword (spec 082, SC-001): a first start without an unattended
// password has no fixed password; the one-time password works once to log in, must be changed,
// and every start before the change replaces it.
func TestFirstStartNoDefaultPassword(t *testing.T) {
	s, _ := newService(t)
	first, err := s.Bootstrap(ctx, "")
	if err != nil || !first.Created || len(first.OneTimePassword) < 26 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	if _, _, err := s.Login(ctx, DefaultAdminName, "admin", "192.0.2.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("admin/admin: %v", err)
	}
	cookie, p, err := s.Login(ctx, DefaultAdminName, first.OneTimePassword, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if !p.User.MustChangePassword || p.User.Role != RoleAdmin {
		t.Errorf("first admin: %+v", p.User)
	}
	var stored string
	if err := s.db.Read().QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, p.User.ID).Scan(&stored); err != nil ||
		strings.Contains(stored, first.OneTimePassword) {
		t.Fatalf("stored %q, %v", stored, err)
	}

	// A restart before the change: a new password, the old one and its session gone.
	again, err := s.Bootstrap(ctx, "")
	if err != nil || again.Created || again.OneTimePassword == "" || again.OneTimePassword == first.OneTimePassword ||
		again.Username != DefaultAdminName { // the log names the account the password belongs to (review finding 4)
		t.Fatalf("second start: %+v, %v", again, err)
	}
	if _, err := s.Session(ctx, cookie); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("session of the old one-time password: %v", err)
	}
	if _, _, err := s.Login(ctx, DefaultAdminName, first.OneTimePassword, "192.0.2.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("old one-time password still works: %v", err)
	}
	_, p, err = s.Login(ctx, DefaultAdminName, again.OneTimePassword, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangePassword(ctx, p.User.ID, again.OneTimePassword, goodPassword, "192.0.2.1", false); err != nil {
		t.Fatal(err)
	}

	// Once the password is chosen, a start changes nothing.
	if third, err := s.Bootstrap(ctx, ""); third != (FirstStart{}) || err != nil {
		t.Errorf("start after the change: %+v, %v", third, err)
	}
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1"); err != nil {
		t.Errorf("chosen password: %v", err)
	}
}

func TestBootstrapUnattended(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, "short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("short unattended password: %v", err)
	}
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, DefaultAdminName, "admin", "192.0.2.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("default credentials work: %v", err)
	}
	_, p, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	if err != nil || p.User.MustChangePassword {
		t.Errorf("unattended login: %+v, %v", p.User, err)
	}
}

func TestForcedPasswordChange(t *testing.T) {
	s, _ := newService(t)
	first, err := s.Bootstrap(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	cookie, p, err := s.Login(ctx, DefaultAdminName, first.OneTimePassword, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangePassword(ctx, p.User.ID, "wrong-current-pass", goodPassword, "192.0.2.1", false); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong current password: %v", err)
	}
	changed, err := s.ChangePassword(ctx, p.User.ID, first.OneTimePassword, goodPassword, "192.0.2.1", false)
	if err != nil || !changed.Forced {
		t.Fatalf("changed=%+v err=%v", changed, err)
	}
	p2, err := s.Session(ctx, changed.Session)
	if err != nil || p2.User.MustChangePassword || p2.CSRFToken != changed.CSRF {
		t.Fatalf("session after change: %+v, %v", p2, err)
	}
	if _, err := s.Session(ctx, cookie); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the session of the one-time password survived the change: %v", err)
	}
	changed, err = s.ChangePassword(ctx, p.User.ID, goodPassword, goodPassword+"-2", "192.0.2.1", false)
	if err != nil || changed.Forced {
		t.Errorf("second change: %+v err=%v", changed, err)
	}
}

// TestPasswordChangeEndsEverySession (spec 082, E10): a password change ends every session of the
// user, the caller's included, and gives the caller a new one; the tokens go only when asked.
func TestPasswordChangeEndsEverySession(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	mine, p, _ := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	other, _, _ := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.2")
	tok, _, err := s.CreateToken(ctx, p.User.ID, "ci", ScopeRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := s.ChangePassword(ctx, p.User.ID, goodPassword, goodPassword+"-new", "192.0.2.1", false)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{"own": mine, "other": other} {
		if _, err := s.Session(ctx, v); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("%s session survived: %v", name, err)
		}
	}
	if _, err := s.Session(ctx, changed.Session); err != nil {
		t.Errorf("new session: %v", err)
	}
	if _, err := s.Token(ctx, tok); err != nil {
		t.Errorf("token revoked without being asked: %v", err)
	}
	if _, err := s.ChangePassword(ctx, p.User.ID, goodPassword+"-new", goodPassword+"-3", "192.0.2.1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("token survived revoke_tokens: %v", err)
	}
}

// TestPasswordChangeIsThrottled (spec 082, E10): a stolen session cannot guess the current password
// faster than a login could.
func TestPasswordChangeIsThrottled(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	_, p, _ := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	for range freeAttempts {
		if _, err := s.ChangePassword(ctx, p.User.ID, "wrong-current-pass", goodPassword+"-x", "192.0.2.1", false); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("wrong current password: %v", err)
		}
	}
	var th *ThrottledError
	if _, err := s.ChangePassword(ctx, p.User.ID, goodPassword, goodPassword+"-x", "192.0.2.1", false); !errors.As(err, &th) {
		t.Errorf("after five wrong guesses: %v", err)
	}
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1"); err != nil {
		t.Errorf("login is throttled apart: %v", err)
	}
}

func TestSessionExpiry(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	idle, _, _ := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	clk.Advance(DefaultSessionIdle + time.Second)
	if _, err := s.Session(ctx, idle); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("idle session still valid: %v", err)
	}

	active, _, _ := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	for elapsed := time.Duration(0); elapsed < DefaultSessionAbsolute-time.Hour; elapsed += 6 * time.Hour {
		if _, err := s.Session(ctx, active); err != nil {
			t.Fatalf("active session ended after %v: %v", elapsed, err)
		}
		clk.Advance(6 * time.Hour)
	}
	clk.Advance(2 * time.Hour)
	if _, err := s.Session(ctx, active); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("session past the absolute limit still valid: %v", err)
	}
	if err := s.Logout(ctx, "unknown"); err != nil {
		t.Errorf("logout of an unknown session: %v", err)
	}
}

// TestTimesAheadOfTheClock (#668): a session or a re-authentication opened while the clock was a
// day ahead is over once the clock is set back, instead of lasting a day more.
func TestTimesAheadOfTheClock(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	cookie, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	back := clk.Now().Add(-24 * time.Hour)
	s.clock = clock.NewFake(back)
	if _, err := s.Session(ctx, cookie); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("a session from a day ahead: %v", err)
	}
	if (Principal{ReauthUntil: clk.Now().Add(ReauthWindow)}).Reauthenticated(back) {
		t.Error("a re-authentication from a day ahead is open")
	}
}

func TestLoginThrottling(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	for i := range freeAttempts {
		if _, _, err := s.Login(ctx, DefaultAdminName, "wrong-password!", "192.0.2.9"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	// Blocked now, even with the right password and from another address (account key).
	var th *ThrottledError
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "198.51.100.7"); !errors.As(err, &th) {
		t.Fatalf("right password during the block: %v", err)
	}
	clk.Advance(th.RetryAfter)
	if _, _, err := s.Login(ctx, DefaultAdminName, goodPassword, "198.51.100.7"); err != nil {
		t.Fatalf("after the block: %v", err)
	}
	// Success cleared the counters: the next failure is a plain failure again.
	if _, _, err := s.Login(ctx, DefaultAdminName, "wrong-password!", "198.51.100.7"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("after reset: %v", err)
	}
	if got := blockFor(freeAttempts); got != time.Second {
		t.Errorf("first block = %v", got)
	}
	if got := blockFor(freeAttempts + 3); got != 8*time.Second {
		t.Errorf("fourth block = %v", got)
	}
	if got := blockFor(1000); got != maxBlock {
		t.Errorf("cap = %v", got)
	}
}

// TestLoginWaitsForAnArgonSlotThenAsksToRetry: when every Argon2 slot is taken, a login waits a
// second for one and then gets a throttled answer instead of queuing without limit.
func TestLoginWaitsForAnArgonSlotThenAsksToRetry(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	for range cap(argonSlots) {
		argonSlots <- struct{}{}
	}
	defer func() {
		for range cap(argonSlots) {
			<-argonSlots
		}
	}()
	var th *ThrottledError
	if _, _, err := s.Login(ctx, DefaultAdminName, "wrong-password!", "192.0.2.5"); !errors.As(err, &th) || th.RetryAfter != time.Second {
		t.Fatalf("all slots busy: %v", err)
	}
}

// TestLoginFailuresArePrunedAfterTheBlock: a failure counter whose last failure is older than the
// longest block is no longer needed and is deleted; recent ones stay.
func TestLoginFailuresArePrunedAfterTheBlock(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.Login(ctx, "nobody", "wrong-password!", "192.0.2.1")
	clk.Advance(maxBlock + time.Minute)
	_, _, _ = s.Login(ctx, "nobody-else", "wrong-password!", "192.0.2.2")
	if err := s.PruneLoginFailures(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM login_failures`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("rows after pruning = %d, want the 2 recent keys only", n)
	}
}

func TestUnknownUserLooksLikeWrongPassword(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "nobody", goodPassword, "192.0.2.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("unknown user: %v", err)
	}
}

func TestRolesAndScopes(t *testing.T) {
	for _, tc := range []struct {
		role  Role
		scope Scope
		perm  Permission
		want  bool
	}{
		{RoleViewer, ScopeReadWrite, PermRead, true},
		{RoleViewer, ScopeReadWrite, PermOperate, false},
		{RoleOperator, ScopeReadWrite, PermOperate, true},
		{RoleOperator, ScopeReadWrite, PermAdmin, false},
		{RoleAdmin, ScopeReadWrite, PermAdmin, true},
		{RoleAdmin, ScopeRead, PermAdmin, false},
		{RoleAdmin, ScopeRead, PermRead, true},
	} {
		p := Principal{User: User{Role: tc.role}, Scope: tc.scope}
		if got := p.Allows(tc.perm); got != tc.want {
			t.Errorf("%s/%s perm %d = %v, want %v", tc.role, tc.scope, tc.perm, got, tc.want)
		}
	}
}

func TestUsersAndLastAdmin(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	users, _ := s.ListUsers(ctx)
	admin := users[0]
	viewer, err := s.CreateUser(ctx, "ana", goodPassword, RoleViewer, "pt-BR")
	if err != nil || viewer.Role != RoleViewer || viewer.Language != "pt-BR" {
		t.Fatalf("create: %+v, %v", viewer, err)
	}
	if _, err := s.CreateUser(ctx, "ana", goodPassword, RoleViewer, ""); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate username: %v", err)
	}
	for _, bad := range []struct {
		name string
		role Role
		lang string
	}{{"Ana", RoleViewer, ""}, {"ok", "root", ""}, {"ok", RoleViewer, "fr"}, {"", RoleViewer, ""}} {
		if _, err := s.CreateUser(ctx, bad.name, goodPassword, bad.role, bad.lang); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreateUser(%+v): %v", bad, err)
		}
	}

	viewerRole := RoleViewer
	if _, err := s.UpdateUser(ctx, admin.ID, admin.Version, UserUpdate{Role: &viewerRole}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demote the last admin: %v", err)
	}
	if err := s.DeleteUser(ctx, admin.ID, admin.Version); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete the last admin: %v", err)
	}
	adminRole := RoleAdmin
	promoted, err := s.UpdateUser(ctx, viewer.ID, viewer.Version, UserUpdate{Role: &adminRole})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateUser(ctx, viewer.ID, viewer.Version, UserUpdate{Role: &viewerRole}); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	if _, err := s.UpdateUser(ctx, admin.ID, admin.Version, UserUpdate{Role: &viewerRole}); err != nil {
		t.Errorf("demote with another admin present: %v", err)
	}
	if err := s.DeleteUser(ctx, promoted.ID, promoted.Version); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete the new last admin: %v", err)
	}
}

func TestDisablingEndsSessionsAndTokens(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	u, _ := s.CreateUser(ctx, "bot", goodPassword, RoleOperator, "")
	cookie, _, _ := s.Login(ctx, "bot", goodPassword, "192.0.2.1")
	value, _, err := s.CreateToken(ctx, u.ID, "ci", ScopeReadWrite, nil)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := s.UpdateUser(ctx, u.ID, u.Version, UserUpdate{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, cookie); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("session of a disabled user: %v", err)
	}
	if _, err := s.Token(ctx, value); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("token of a disabled user: %v", err)
	}
	if _, _, err := s.Login(ctx, "bot", goodPassword, "192.0.2.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("login of a disabled user: %v", err)
	}
}

func TestTokens(t *testing.T) {
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	users, _ := s.ListUsers(ctx)
	admin := users[0]
	exp := clk.Now().Add(time.Hour)
	value, tok, err := s.CreateToken(ctx, admin.ID, "grafana", ScopeRead, &exp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(value, "epk_") || tok.Prefix != value[4:12] || tok.Scope != ScopeRead {
		t.Errorf("token: value %q, %+v", value, tok)
	}
	p, err := s.Token(ctx, value)
	if err != nil || p.Allows(PermAdmin) || !p.Allows(PermRead) || p.TokenID != tok.ID {
		t.Errorf("principal: %+v, %v", p, err)
	}
	list, _ := s.ListTokens(ctx, admin.ID)
	if len(list) != 1 || list[0].LastUsedAt == nil {
		t.Errorf("list after use: %+v", list)
	}
	if _, _, err := s.CreateToken(ctx, admin.ID, "grafana", ScopeRead, nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name: %v", err)
	}
	past := clk.Now().Add(-time.Minute)
	if _, _, err := s.CreateToken(ctx, admin.ID, "old", ScopeRead, &past); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("expiry in the past: %v", err)
	}
	clk.Advance(time.Hour)
	if _, err := s.Token(ctx, value); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("expired token accepted: %v", err)
	}
	for _, bad := range []string{"", "epk_", "epk_nope", "Bearer " + value, strings.TrimPrefix(value, "epk_")} {
		if _, err := s.Token(ctx, bad); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("token %q accepted: %v", bad, err)
		}
	}
	if err := s.RevokeToken(ctx, tok.ID, admin.ID+1); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke another user's token: %v", err)
	}
	if err := s.RevokeToken(ctx, tok.ID, admin.ID); err != nil {
		t.Errorf("revoke: %v", err)
	}
}
