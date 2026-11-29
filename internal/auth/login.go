// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"
)

// dummyHash is verified when the username does not exist, so the answer takes as long as for a
// real account and does not reveal which usernames exist.
var dummyHash, _ = hashPassword("not-a-real-password-for-timing")

// Attempt is one sign-in: the name and password typed, where it comes from, and the device cookie
// an earlier login of this browser left ("" for none).
type Attempt struct {
	Username, Password string
	Source             string // the client address
	Device             string
	UserAgent          string // kept with the session, for the session list (spec 089)
}

// SignedIn is a successful sign-in: the session cookie value (never stored in clear), a new device
// cookie value for this browser, and the caller. For an account with two-factor, the password
// step opens no session: Pending is the token the second step takes, until PendingExpires.
type SignedIn struct {
	Session, Device string
	Principal       Principal

	Pending        string
	PendingExpires time.Time
	// RecoveryLeft is how many recovery codes are left after a sign-in that used one; -1 otherwise.
	RecoveryLeft int
}

// Sign-in limits of spec 089.
const (
	PendingLifetime = 5 * time.Minute  // between the password and the code
	pendingAttempts = 5                // codes one pending sign-in accepts
	ReauthWindow    = 10 * time.Minute // re-authentication, opened by a sign-in too
	userAgentMax    = 256
)

// Login checks a username and password from source (the client address) and opens a session.
// It returns the session value for the cookie, never stored in clear.
func (s *Service) Login(ctx context.Context, username, password, source string) (string, Principal, error) {
	in, err := s.SignIn(ctx, Attempt{Username: username, Password: password, Source: source})
	return in.Session, in.Principal, err
}

// SignIn checks an attempt and opens a session, or, for an account with two-factor, a pending
// sign-in. The attempt is counted before the password is verified, so a burst cannot pass a check
// that the first failures have not written yet (spec 082, E7); a blocked attempt is refused
// without verifying anything.
func (s *Service) SignIn(ctx context.Context, a Attempt) (SignedIn, error) {
	keys, device, err := s.throttleKeys(ctx, a)
	if err != nil {
		return SignedIn{}, err
	}
	if err := s.countAttempt(ctx, keys); err != nil {
		return SignedIn{}, err
	}
	var hash string
	row := s.db.Read().QueryRowContext(ctx, `SELECT `+userColumns("")+`, password_hash FROM users WHERE username = ?`, a.Username)
	var u User
	err = row.Scan(append(userFields(&u), &hash)...)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = verifyPassword(a.Password, dummyHash)
		return SignedIn{}, ErrInvalidCredentials
	}
	if err != nil {
		return SignedIn{}, fmt.Errorf("auth: login: %w", err)
	}
	ok, err := verifyPassword(a.Password, hash)
	if err != nil {
		return SignedIn{}, err
	}
	if !ok || u.Disabled {
		return SignedIn{}, ErrInvalidCredentials
	}
	// The password's counters clear here; the second step has counters of its own, which only a
	// correct code clears (ADR-0020; the rival's flaw I-1).
	if err := s.clearFailures(ctx, keys); err != nil {
		return SignedIn{}, err
	}
	if u.TwoFactor {
		return s.openPending(ctx, u.ID, a)
	}
	value, csrf, err := s.createSession(ctx, u.ID, NewSession{Source: a.Source, UserAgent: a.UserAgent, Reauth: true})
	if err != nil {
		return SignedIn{}, err
	}
	newDevice, err := s.rememberDevice(ctx, u.ID, device)
	if err != nil {
		return SignedIn{}, err
	}
	p, err := s.Session(ctx, value)
	if err != nil {
		return SignedIn{}, err
	}
	p.CSRFToken = csrf
	return SignedIn{Session: value, Device: newDevice, Principal: p, RecoveryLeft: -1}, nil
}

// openPending records the half of a sign-in that passed the password. Everything about it is the
// server's: the client holds only the random value. device is the hash of the device cookie the
// browser showed, valid or not, so the second step must come with the same one.
func (s *Service) openPending(ctx context.Context, userID int64, a Attempt) (SignedIn, error) {
	value, err := randomString(32)
	if err != nil {
		return SignedIn{}, err
	}
	var device any
	if a.Device != "" {
		device = hashSecret(a.Device)
	}
	expires := s.clock.Now().Add(PendingLifetime)
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO login_pending (hash, user_id, source, user_agent, device, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`, hashSecret(value), userID, a.Source, clip(a.UserAgent), device, formatTime(expires))
		return err
	})
	if err != nil {
		return SignedIn{}, fmt.Errorf("auth: pending sign-in: %w", err)
	}
	return SignedIn{Pending: value, PendingExpires: expires, Principal: Principal{User: User{ID: userID}}, RecoveryLeft: -1}, nil
}

// SecondStep is the code (or a recovery code) given for a pending sign-in, with the device cookie
// and address of the request that carries it.
type SecondStep struct {
	Pending, Code, RecoveryCode string
	Device, Source, UserAgent   string
}

// CompleteSignIn finishes a pending sign-in with its second factor (spec 089, FR-006). It is
// counted before anything is checked, on the user's second-step counter, or on the browser's when
// it carries a valid device cookie of the user; a correct code alone clears it. A pending sign-in
// that is unknown, expired, used up, or shown with another device cookie than at the password is
// ErrSignInExpired.
func (s *Service) CompleteSignIn(ctx context.Context, st SecondStep) (SignedIn, error) {
	ph := hashSecret(st.Pending)
	var userID int64
	var device []byte
	var expires string
	err := s.db.Read().QueryRowContext(ctx, `SELECT user_id, device, expires_at FROM login_pending WHERE hash = ?`, ph).
		Scan(&userID, &device, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return SignedIn{}, ErrSignInExpired
	}
	if err != nil {
		return SignedIn{}, fmt.Errorf("auth: pending sign-in: %w", err)
	}
	var shown []byte
	if st.Device != "" {
		shown = hashSecret(st.Device)
	}
	if t, err := parseTime(expires); err != nil || !s.clock.Now().Before(t) || !bytes.Equal(device, shown) {
		_ = s.dropPending(ctx, ph)
		return SignedIn{}, ErrSignInExpired
	}
	keys, err := s.secondStepKeys(ctx, userID, shown)
	if err != nil {
		return SignedIn{}, err
	}
	if err := s.countAttempt(ctx, keys); err != nil {
		return SignedIn{}, err
	}
	// Each pending sign-in takes a few codes, then the password is asked again.
	var attempts int
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `UPDATE login_pending SET attempts = attempts + 1 WHERE hash = ? RETURNING attempts`, ph).Scan(&attempts)
	})
	if errors.Is(err, sql.ErrNoRows) { // used by a request that ran alongside
		return SignedIn{}, ErrSignInExpired
	}
	if err != nil {
		return SignedIn{}, fmt.Errorf("auth: pending sign-in: %w", err)
	}
	if attempts > pendingAttempts {
		_ = s.dropPending(ctx, ph)
		return SignedIn{}, ErrSignInExpired
	}
	kind, left, err := s.verifySecondFactor(ctx, userID, st.Code, st.RecoveryCode)
	if err != nil {
		if attempts == pendingAttempts {
			_ = s.dropPending(ctx, ph)
		}
		return SignedIn{}, err
	}
	if err := s.clearFailures(ctx, keys); err != nil {
		return SignedIn{}, err
	}
	if err := s.dropPending(ctx, ph); err != nil {
		return SignedIn{}, err
	}
	value, csrf, err := s.createSession(ctx, userID, NewSession{Source: st.Source, UserAgent: st.UserAgent, SecondFactor: kind, Reauth: true})
	if err != nil {
		return SignedIn{}, err
	}
	newDevice, err := s.rememberDevice(ctx, userID, shown)
	if err != nil {
		return SignedIn{}, err
	}
	p, err := s.Session(ctx, value)
	if err != nil {
		return SignedIn{}, err
	}
	p.CSRFToken = csrf
	return SignedIn{Session: value, Device: newDevice, Principal: p, RecoveryLeft: left}, nil
}

// secondStepKeys are the counters of a code given at sign-in: the browser's own, when it showed a
// valid device cookie of this user (someone else's guesses cannot lock it out), the user's
// otherwise.
func (s *Service) secondStepKeys(ctx context.Context, userID int64, device []byte) ([]string, error) {
	if device != nil {
		var expires string
		err := s.db.Read().QueryRowContext(ctx, `SELECT expires_at FROM login_devices WHERE hash = ? AND user_id = ?`, device, userID).Scan(&expires)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, fmt.Errorf("auth: device: %w", err)
		default:
			if t, err := parseTime(expires); err == nil && s.clock.Now().Before(t) {
				return []string{"second-device:" + hex.EncodeToString(device)}, nil
			}
		}
	}
	return []string{"second:" + strconv.FormatInt(userID, 10)}, nil
}

func (s *Service) dropPending(ctx context.Context, hash []byte) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM login_pending WHERE hash = ?`, hash)
		return err
	})
}

// NewSession is what a new session starts with.
type NewSession struct {
	Source, UserAgent string
	SecondFactor      string // "totp", "recovery" or ""
	Reauth            bool   // the re-authentication window opens with it (a sign-in, a password just typed)
}

func (s *Service) createSession(ctx context.Context, userID int64, ns NewSession) (value, csrf string, err error) {
	if value, err = randomString(32); err != nil {
		return "", "", err
	}
	if csrf, err = randomString(32); err != nil {
		return "", "", err
	}
	public, err := randomString(16)
	if err != nil {
		return "", "", err
	}
	now := s.clock.Now()
	var reauth any
	if ns.Reauth {
		reauth = formatTime(now.Add(s.reauthWindow()))
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (id_hash, user_id, csrf_token, source, created_at, last_seen_at,
			public_id, user_agent, reauth_until, second_factor) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			hashSecret(value), userID, csrf, ns.Source, formatTime(now), formatTime(now), public, clip(ns.UserAgent), reauth, ns.SecondFactor)
		return err
	})
	if err != nil {
		return "", "", fmt.Errorf("auth: create session: %w", err)
	}
	return value, csrf, nil
}

// clip keeps the first bytes of a user agent, which the client chooses.
func clip(ua string) string {
	if len(ua) <= userAgentMax {
		return ua
	}
	n := userAgentMax
	for n > 0 && !utf8.RuneStart(ua[n]) { // never half a character (review of spec 089, finding 7)
		n--
	}
	return ua[:n]
}

// lastSeenEvery limits writes: last_seen_at moves at most once a minute per session.
const lastSeenEvery = time.Minute

// Session returns the caller of a session cookie value, or ErrUnauthenticated when it is unknown,
// expired (idle or absolute limit) or its user is disabled.
func (s *Service) Session(ctx context.Context, value string) (Principal, error) {
	hash := hashSecret(value)
	var created, lastSeen, csrf, public, secondFactor, policy string
	var reauth sql.NullString
	row := s.db.Read().QueryRowContext(ctx, `SELECT s.created_at, s.last_seen_at, s.csrf_token, COALESCE(s.public_id, ''),
		s.reauth_until, s.second_factor, (SELECT two_factor_policy FROM settings WHERE id = 1), `+userColumns("u.")+`
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id_hash = ?`, hash)
	var u User
	err := row.Scan(append([]any{&created, &lastSeen, &csrf, &public, &reauth, &secondFactor, &policy}, userFields(&u)...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("auth: session: %w", err)
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return Principal{}, err
	}
	lastSeenAt, err := parseTime(lastSeen)
	if err != nil {
		return Principal{}, err
	}
	now := s.clock.Now()
	if u.Disabled || now.Sub(lastSeenAt) > s.sessionIdle || now.Sub(createdAt) > s.sessionAbsolute {
		_ = s.deleteSession(ctx, hash)
		return Principal{}, ErrUnauthenticated
	}
	if now.Sub(lastSeenAt) >= lastSeenEvery {
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, formatTime(now), hash)
			return err
		})
		if err != nil {
			return Principal{}, fmt.Errorf("auth: session: %w", err)
		}
	}
	p := Principal{User: u, Scope: ScopeReadWrite, CSRFToken: csrf, SessionID: public, SecondFactor: secondFactor,
		MustSetUp: Policy(policy).Requires(u.Role) && !u.TwoFactor}
	if reauth.Valid {
		if p.ReauthUntil, err = parseTime(reauth.String); err != nil {
			return Principal{}, err
		}
	}
	return p, nil
}

// Logout ends the session with this cookie value. Ending an unknown session is not an error.
func (s *Service) Logout(ctx context.Context, value string) error {
	return s.deleteSession(ctx, hashSecret(value))
}

func (s *Service) deleteSession(ctx context.Context, hash []byte) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, hash)
		return err
	})
}
