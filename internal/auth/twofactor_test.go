// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
)

// TestTOTPVectors (spec 089, SC-001): RFC 6238 appendix B, SHA-1, eight digits.
func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	} {
		if got := hotp(secret, totpStepAt(time.Unix(unix, 0)), 8); got != want {
			t.Errorf("T=%d: %s, want %s", unix, got, want)
		}
	}
	// Six digits, the window, and what is not a code.
	now := time.Unix(1111111111, 0)
	code := hotp(secret, totpStepAt(now), 6)
	for name, tc := range map[string]struct {
		code string
		at   time.Time
		ok   bool
	}{
		"now":              {code, now, true},
		"with a space":     {code[:3] + " " + code[3:], now, true},
		"one step later":   {code, now.Add(totpStep), true},
		"two steps later":  {code, now.Add(2 * totpStep), false},
		"one step earlier": {code, now.Add(-totpStep), true},
		"five digits":      {code[:5], now, false},
		"letters":          {"abcdef", now, false},
	} {
		if got := matchTOTP(secret, tc.code, tc.at) != 0; got != tc.ok {
			t.Errorf("%s: %v", name, got)
		}
	}
	if u := otpauthURI("ana", secret); !strings.HasPrefix(u, "otpauth://totp/Epiak:ana?") || !strings.Contains(u, "secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ") {
		t.Errorf("uri: %s", u)
	}
}

// enrolled is an administrator with two-factor on, and a way to read its current code.
type enrolled struct {
	s      *Service
	clk    *clock.Fake
	id     int64
	secret []byte
}

func (e enrolled) code() string { return hotp(e.secret, totpStepAt(e.clk.Now()), totpDigits) }

// next moves past the current step, so a new code is accepted (a code works once).
func (e enrolled) next() string {
	e.clk.Advance(totpStep)
	return e.code()
}

// ahead is the next step's code without moving the clock, which the window accepts too.
func (e enrolled) ahead() string { return hotp(e.secret, totpStepAt(e.clk.Now())+1, totpDigits) }

func newEnrolled(t *testing.T) (enrolled, []string) {
	t.Helper()
	s, clk := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	in, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	id := in.Principal.User.ID
	setup, err := s.SetUpTwoFactor(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := b32.DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	e := enrolled{s: s, clk: clk, id: id, secret: secret}
	if _, err := s.EnableTwoFactor(ctx, id, "000000", NewSession{}); !errors.Is(err, ErrInvalidCode) && e.code() != "000000" {
		t.Fatalf("a wrong code turned it on: %v", err)
	}
	on, err := s.EnableTwoFactor(ctx, id, e.code(), NewSession{Source: "192.0.2.1"})
	if err != nil || len(on.RecoveryCodes) != recoveryCodes || on.Session == "" {
		t.Fatalf("enable: %+v %v", on, err)
	}
	if _, err := s.Session(ctx, in.Session); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the session from before survived turning it on: %v", err)
	}
	if _, err := s.SetUpTwoFactor(ctx, id); !errors.Is(err, ErrTwoFactorOn) {
		t.Errorf("set-up while on: %v", err)
	}
	return e, on.RecoveryCodes
}

// TestSecondStep (SC-002): the right password opens no session for an account with two-factor;
// the right code does.
func TestSecondStep(t *testing.T) {
	e, _ := newEnrolled(t)
	in, err := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1", UserAgent: "test"})
	if err != nil || in.Session != "" || in.Pending == "" || in.Device != "" {
		t.Fatalf("password step: %+v %v", in, err)
	}
	if _, err := e.s.Session(ctx, in.Pending); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("the pending token works as a session: %v", err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: "12345x"}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("a wrong code: %v", err)
	}
	done, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next(), Source: "192.0.2.1", UserAgent: "test"})
	if err != nil || done.Session == "" || done.Device == "" {
		t.Fatalf("second step: %+v %v", done, err)
	}
	p, err := e.s.Session(ctx, done.Session)
	if err != nil || p.SecondFactor != "totp" || !p.Reauthenticated(e.clk.Now()) || p.MustSetUp {
		t.Fatalf("session: %+v %v", p, err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next()}); !errors.Is(err, ErrSignInExpired) {
		t.Errorf("a pending token used twice: %v", err)
	}
}

// TestCodeReplayRefused (SC-003): a code accepted once is refused again inside its window, at the
// sign-in and at re-authentication.
func TestCodeReplayRefused(t *testing.T) {
	e, _ := newEnrolled(t)
	code := e.next()
	first, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	done, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: first.Pending, Code: code})
	if err != nil {
		t.Fatal(err)
	}
	again, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: again.Pending, Code: code}); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("replay at sign-in: %v", err)
	}
	e.clk.Advance(10 * time.Second) // same step still
	p, _ := e.s.Session(ctx, done.Session)
	if _, _, err := e.s.Reauthenticate(ctx, p, goodPassword, code, ""); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("replay at re-authentication: %v", err)
	}
}

// TestSecondStepThrottleNotResetByPassword (SC-004).
func TestSecondStepThrottleNotResetByPassword(t *testing.T) {
	e, _ := newEnrolled(t)
	var th *ThrottledError
	wrong := func(pending string) error {
		return func() error {
			_, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: pending, Code: "999999"})
			return err
		}()
	}
	// One pending sign-in takes five codes, then answers expired.
	in, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	for range pendingAttempts {
		if err := wrong(in.Pending); !errors.Is(err, ErrInvalidCode) && !errors.As(err, &th) {
			t.Fatalf("wrong code: %v", err)
		}
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.ahead()}); !errors.Is(err, ErrSignInExpired) {
		t.Fatalf("after five codes: %v", err)
	}
	// The user's counter is blocked now, and a correct password does not unblock it.
	in2, err := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if err != nil || in2.Pending == "" {
		t.Fatalf("password again: %+v %v", in2, err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in2.Pending, Code: e.ahead()}); !errors.As(err, &th) {
		t.Fatalf("the right code while blocked, after a correct password: %v", err)
	}
	// After the wait the right code passes, and clears the counter.
	e.clk.Advance(th.RetryAfter)
	in3, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in3.Pending, Code: e.next()}); err != nil {
		t.Fatalf("after the wait: %v", err)
	}
}

// TestPendingIsNotASession (SC-006): expired after five minutes, and bound to the device cookie
// shown with the password.
func TestPendingIsNotASession(t *testing.T) {
	e, _ := newEnrolled(t)
	in, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	e.clk.Advance(PendingLifetime)
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.code()}); !errors.Is(err, ErrSignInExpired) {
		t.Errorf("after five minutes: %v", err)
	}
	in, _ = e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Device: "a-cookie"})
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next(), Device: "another"}); !errors.Is(err, ErrSignInExpired) {
		t.Errorf("another device cookie: %v", err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: "made-up", Code: e.next()}); !errors.Is(err, ErrSignInExpired) {
		t.Errorf("a made-up token: %v", err)
	}
}

// TestReauthNotResetByPassword (SC-005, the rival's flaw I-1): alternating the right password with
// wrong codes reaches the block; only a full success clears it.
func TestReauthNotResetByPassword(t *testing.T) {
	e, _ := newEnrolled(t)
	in, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	done, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next()})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.s.Session(ctx, done.Session)
	if _, _, err := e.s.Reauthenticate(ctx, p, goodPassword, "", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("no code: %v", err)
	}
	var th *ThrottledError
	blocked := false
	for range freeAttempts + 1 {
		_, _, err := e.s.Reauthenticate(ctx, p, goodPassword, "999999", "")
		if errors.As(err, &th) {
			blocked = true
			break
		}
		if !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("right password, wrong code: %v", err)
		}
	}
	if !blocked {
		t.Fatal("right password with wrong codes never blocked")
	}
	if _, _, err := e.s.Reauthenticate(ctx, p, goodPassword, e.ahead(), ""); !errors.As(err, &th) {
		t.Fatalf("right everything while blocked: %v", err)
	}
	e.clk.Advance(th.RetryAfter)
	until, _, err := e.s.Reauthenticate(ctx, p, goodPassword, e.next(), "")
	if err != nil || !until.After(e.clk.Now()) {
		t.Fatalf("after the wait: %v %v", until, err)
	}
	if p, _ = e.s.Session(ctx, done.Session); !p.Reauthenticated(e.clk.Now()) {
		t.Error("window not open")
	}
	e.clk.Advance(ReauthWindow)
	if p, _ = e.s.Session(ctx, done.Session); p.Reauthenticated(e.clk.Now()) {
		t.Error("window still open after ten minutes")
	}
}

// TestRecoveryCodes (SC-009).
func TestRecoveryCodes(t *testing.T) {
	e, codes := newEnrolled(t)
	in, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	done, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, RecoveryCode: strings.ToUpper(strings.ReplaceAll(codes[3], "-", " "))})
	if err != nil || done.RecoveryLeft != recoveryCodes-1 {
		t.Fatalf("recovery code: %+v %v", done, err)
	}
	in, _ = e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, RecoveryCode: codes[3]}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("a recovery code used twice: %v", err)
	}
	fresh, err := e.s.RegenerateRecoveryCodes(ctx, e.id)
	if err != nil || len(fresh) != recoveryCodes {
		t.Fatal(err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, RecoveryCode: codes[4]}); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("an old set's code after regenerating: %v", err)
	}
	st, _ := e.s.TwoFactor(ctx, e.id)
	if st.RecoveryCodesLeft != recoveryCodes || !st.Enabled {
		t.Errorf("state: %+v", st)
	}
	var stored int
	_ = e.s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE hash = ?`, []byte(fresh[0])).Scan(&stored)
	if stored != 0 {
		t.Error("a recovery code stored in clear")
	}
}

// TestSessionsEnded (SC-010) and the policy's effect at once (SC-008 in this package).
func TestSessionsEnded(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTwoFactorPolicy(ctx, PolicyOff); err != nil {
		t.Fatal(err)
	}
	var values []string
	var me Principal
	for i := range 3 {
		in, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword, Source: "192.0.2.1", UserAgent: "ua"})
		if err != nil || in.Principal.MustSetUp {
			t.Fatalf("%d: %+v %v", i, in.Principal, err)
		}
		values, me = append(values, in.Session), in.Principal
	}
	list, err := s.ListSessions(ctx, me.User.ID, me.SessionID)
	if err != nil || len(list) != 3 || list[0].UserAgent != "ua" {
		t.Fatalf("list: %+v %v", list, err)
	}
	current := 0
	for _, si := range list {
		if si.Current {
			current++
		}
	}
	if current != 1 {
		t.Errorf("%d sessions marked current", current)
	}
	first, _ := s.Session(ctx, values[0])
	if err := s.EndSession(ctx, me.User.ID, first.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, values[0]); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("ended session still works: %v", err)
	}
	if n, err := s.EndSessions(ctx, me.User.ID, me.SessionID); err != nil || n != 1 {
		t.Errorf("end others: %d %v", n, err)
	}
	if _, err := s.Session(ctx, values[2]); err != nil {
		t.Errorf("the caller's session ended: %v", err)
	}
	if err := s.EndSession(ctx, me.User.ID+1, me.SessionID); !errors.Is(err, ErrNotFound) {
		t.Errorf("ending someone else's session as another user: %v", err)
	}
	// The policy applies at once to open sessions.
	if err := s.SetTwoFactorPolicy(ctx, PolicyAdmins); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Session(ctx, values[2]); !p.MustSetUp {
		t.Error("an administrator without two-factor is not sent to the set-up")
	}
}

// TestDisableAndReset: off is refused while the policy requires it; a reset by an administrator or
// the command line clears it and ends every session.
func TestDisableAndReset(t *testing.T) {
	e, _ := newEnrolled(t) // a new database: required of administrators
	if st, err := e.s.TwoFactor(ctx, e.id); err != nil || !st.Required || st.Policy != PolicyAdmins {
		t.Fatalf("state under the default policy: %+v %v", st, err)
	}
	if _, err := e.s.DisableTwoFactor(ctx, e.id, NewSession{}); !errors.Is(err, ErrTwoFactorRequired) {
		t.Fatalf("off while required: %v", err)
	}
	if err := e.s.SetTwoFactorPolicy(ctx, PolicyOff); err != nil {
		t.Fatal(err)
	}
	in, _ := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	done, _ := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next()})
	off, err := e.s.DisableTwoFactor(ctx, e.id, NewSession{})
	if err != nil || off.Session == "" {
		t.Fatal(err)
	}
	if _, err := e.s.Session(ctx, done.Session); !errors.Is(err, ErrUnauthenticated) {
		t.Error("the session from before survived turning it off")
	}
	plain, err := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if err != nil || plain.Session == "" {
		t.Fatalf("password only after off: %+v %v", plain, err)
	}
	if had, err := e.s.ResetTwoFactor(ctx, e.id); err != nil || had {
		t.Errorf("reset of an account without it: %v %v", had, err)
	}
	if _, err := e.s.Session(ctx, plain.Session); !errors.Is(err, ErrUnauthenticated) {
		t.Error("a reset left a session")
	}
}

// A sign-in waiting for its code ends with a password change: it was opened with the old password
// (review of spec 089, finding 5).
func TestPasswordChangeEndsPendingSignIns(t *testing.T) {
	e, _ := newEnrolled(t)
	in, err := e.s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if err != nil || in.Pending == "" {
		t.Fatalf("password: %+v %v", in, err)
	}
	if _, err := e.s.ChangePassword(ctx, e.id, goodPassword, "another-good-password", "192.0.2.1", false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.CompleteSignIn(ctx, SecondStep{Pending: in.Pending, Code: e.next()}); !errors.Is(err, ErrSignInExpired) {
		t.Errorf("the pending sign-in outlived the password change: %v", err)
	}
}

// Turning two-factor on writes it only for the secret the code was checked against, while it is
// still off: a new set-up in between, or a second request that checked a code at the same time,
// changes nothing (review of spec 089, finding 3).
func TestTurnOnOnlyForTheCheckedSecret(t *testing.T) {
	s, _ := newService(t)
	if _, err := s.Bootstrap(ctx, goodPassword); err != nil {
		t.Fatal(err)
	}
	in, err := s.SignIn(ctx, Attempt{Username: DefaultAdminName, Password: goodPassword})
	if err != nil {
		t.Fatal(err)
	}
	id := in.Principal.User.ID
	sealed := func() []byte {
		var b []byte
		if err := s.db.Read().QueryRow(`SELECT totp_sealed FROM users WHERE id = ?`, id).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	if _, err := s.SetUpTwoFactor(ctx, id); err != nil {
		t.Fatal(err)
	}
	checked := sealed() // the secret a code was checked against
	if _, err := s.SetUpTwoFactor(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.turnOn(ctx, id, checked); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("a replaced secret turned on: %v", err)
	}
	now := sealed()
	if _, err := s.turnOn(ctx, id, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.turnOn(ctx, id, now); !errors.Is(err, ErrTwoFactorOn) {
		t.Errorf("a second turn-on replaced the recovery codes: %v", err)
	}
}

// A user agent cut to its bound stays valid UTF-8 (review of spec 089, finding 7).
func TestClipKeepsWholeCharacters(t *testing.T) {
	ua := strings.Repeat("a", userAgentMax-1) + "é"
	if got := clip(ua); !utf8.ValidString(got) || len(got) != userAgentMax-1 {
		t.Errorf("clip: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

// TestCodeAfterTheClockSteppedBack (#668): a code taken while the clock was a day ahead does not
// refuse every code until the clock catches up; a code is still taken only once.
func TestCodeAfterTheClockSteppedBack(t *testing.T) {
	e, _ := newEnrolled(t)
	if _, _, err := e.s.verifySecondFactor(ctx, e.id, e.next(), ""); err != nil {
		t.Fatal(err)
	}
	back := clock.NewFake(e.clk.Now().Add(-24 * time.Hour))
	e.s.clock = back
	code := hotp(e.secret, totpStepAt(back.Now()), totpDigits)
	if _, _, err := e.s.verifySecondFactor(ctx, e.id, code, ""); err != nil {
		t.Errorf("a day back: %v", err)
	}
	if _, _, err := e.s.verifySecondFactor(ctx, e.id, code, ""); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("the same code twice: %v", err)
	}
}
