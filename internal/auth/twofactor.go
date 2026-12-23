// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Two-factor sign-in (spec 089, ADR-0020): a TOTP secret sealed per user, single-use recovery
// codes, the installation's policy, and re-authentication.

// Policy says who must sign in with two-factor.
type Policy string

// The policies.
const (
	PolicyOff      Policy = "off"
	PolicyAdmins   Policy = "admins"
	PolicyEveryone Policy = "everyone"
)

// Valid reports whether p is one of the policies.
func (p Policy) Valid() bool { return p == PolicyOff || p == PolicyAdmins || p == PolicyEveryone }

// Requires reports whether p requires two-factor of a user with role r.
func (p Policy) Requires(r Role) bool {
	return p == PolicyEveryone || (p == PolicyAdmins && r == RoleAdmin)
}

// TwoFactorPolicy returns the installation's policy.
func (s *Service) TwoFactorPolicy(ctx context.Context) (Policy, error) {
	var p string
	if err := s.db.Read().QueryRowContext(ctx, `SELECT two_factor_policy FROM settings WHERE id = 1`).Scan(&p); err != nil {
		return "", fmt.Errorf("auth: two-factor policy: %w", err)
	}
	return Policy(p), nil
}

// SetTwoFactorPolicy changes the installation's policy.
func (s *Service) SetTwoFactorPolicy(ctx context.Context, p Policy) error {
	if !p.Valid() {
		return ErrInvalidInput
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE settings SET two_factor_policy = ? WHERE id = 1`, string(p))
		return err
	})
}

// TwoFactorState is a user's two-factor, as their settings show it.
type TwoFactorState struct {
	Enabled           bool       `json:"enabled"`
	EnabledAt         *time.Time `json:"enabled_at,omitempty"`
	Required          bool       `json:"required"` // the policy requires it of this user
	Policy            Policy     `json:"policy"`   // the installation's policy, so the screen can say who requires it
	RecoveryCodesLeft int        `json:"recovery_codes_left"`
}

// TwoFactor returns a user's state.
func (s *Service) TwoFactor(ctx context.Context, userID int64) (TwoFactorState, error) {
	var st TwoFactorState
	var role, policy string
	var at sql.NullString
	err := s.db.Read().QueryRowContext(ctx, `SELECT u.totp_enabled, u.totp_enabled_at, u.role,
		(SELECT two_factor_policy FROM settings WHERE id = 1),
		(SELECT COUNT(*) FROM recovery_codes r WHERE r.user_id = u.id AND r.used_at IS NULL)
		FROM users u WHERE u.id = ?`, userID).Scan(&st.Enabled, &at, &role, &policy, &st.RecoveryCodesLeft)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, fmt.Errorf("auth: two-factor: %w", err)
	}
	if at.Valid {
		if t, err := parseTime(at.String); err == nil {
			st.EnabledAt = &t
		}
	}
	st.Policy = Policy(policy)
	st.Required = st.Policy.Requires(Role(role))
	return st, nil
}

// Setup is a new secret, shown once: as base32 text, as the link an authenticator app reads, and
// with the server's time, so a phone whose clock is off can be told apart.
type Setup struct {
	Secret     string    `json:"secret"`
	URI        string    `json:"uri"`
	ServerTime time.Time `json:"server_time"`
}

func totpAD(userID int64) []byte { return []byte("users/" + strconv.FormatInt(userID, 10) + "/totp") }

// SetUpTwoFactor gives a user without two-factor a new secret, sealed at rest. Nothing changes at
// sign-in until EnableTwoFactor confirms it with a code.
func (s *Service) SetUpTwoFactor(ctx context.Context, userID int64) (Setup, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return Setup{}, err
	}
	if u.TwoFactor {
		return Setup{}, ErrTwoFactorOn
	}
	secret, err := newTOTPSecret()
	if err != nil {
		return Setup{}, err
	}
	sealed, err := s.sealer.Seal(secret, totpAD(userID))
	if err != nil {
		return Setup{}, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET totp_sealed = ?, totp_last_step = 0 WHERE id = ? AND totp_enabled = 0`, sealed, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrTwoFactorOn
		}
		return nil
	})
	if err != nil {
		return Setup{}, wrap("two-factor set-up", err)
	}
	return Setup{Secret: b32.EncodeToString(secret), URI: otpauthURI(u.Username, secret), ServerTime: s.clock.Now()}, nil
}

// Rotated is the caller's new session after a change that ended the user's sessions, and the
// recovery codes when the change made some.
type Rotated struct {
	Session, CSRF string
	RecoveryCodes []string
}

// EnableTwoFactor turns on the secret of the set-up once code matches it. The user gets new
// recovery codes, every session of the user ends, and the caller gets a new one.
func (s *Service) EnableTwoFactor(ctx context.Context, userID int64, code string, ns NewSession) (Rotated, error) {
	var sealed []byte
	var enabled bool
	err := s.db.Read().QueryRowContext(ctx, `SELECT totp_sealed, totp_enabled FROM users WHERE id = ?`, userID).Scan(&sealed, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Rotated{}, ErrNotFound
	}
	if err != nil {
		return Rotated{}, fmt.Errorf("auth: enable two-factor: %w", err)
	}
	if enabled {
		return Rotated{}, ErrTwoFactorOn
	}
	if len(sealed) == 0 {
		return Rotated{}, ErrTwoFactorNotSetUp
	}
	if err := s.checkTOTP(ctx, userID, sealed, code); err != nil {
		return Rotated{}, err
	}
	codes, err := s.turnOn(ctx, userID, sealed)
	if err != nil {
		return Rotated{}, err
	}
	ns.SecondFactor, ns.Reauth = "totp", true
	value, csrf, err := s.createSession(ctx, userID, ns)
	if err != nil {
		return Rotated{}, err
	}
	return Rotated{Session: value, CSRF: csrf, RecoveryCodes: codes}, nil
}

// turnOn writes two-factor on with new recovery codes, for the secret the code was checked against:
// only while it is still the stored one and still off. A second request that checked a code at the
// same time, or a new set-up in between, finds 0 rows and changes nothing, so the recovery codes
// the person saved are the ones that work and no secret is on that a code did not confirm (review
// of spec 089, finding 3).
func (s *Service) turnOn(ctx context.Context, userID int64, sealed []byte) ([]string, error) {
	codes, hashes, err := newRecoveryCodes(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_enabled_at = ?, version = version + 1, updated_at = ?
			WHERE id = ? AND totp_enabled = 0 AND totp_sealed = ?`, s.now(), s.now(), userID, sealed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			// On meanwhile, or the code was for a secret a new set-up has replaced since.
			var on bool
			if err := tx.QueryRowContext(ctx, `SELECT totp_enabled FROM users WHERE id = ?`, userID).Scan(&on); err != nil {
				return err
			}
			if on {
				return ErrTwoFactorOn
			}
			return ErrInvalidCode
		}
		if err := replaceRecoveryCodes(ctx, tx, userID, hashes); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
		return err
	})
	if errors.Is(err, ErrTwoFactorOn) || errors.Is(err, ErrInvalidCode) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("auth: enable two-factor: %w", err)
	}
	return codes, nil
}

// DisableTwoFactor turns a user's own two-factor off, unless the policy requires it of them. Every
// session of the user ends and the caller gets a new one.
func (s *Service) DisableTwoFactor(ctx context.Context, userID int64, ns NewSession) (Rotated, error) {
	st, err := s.TwoFactor(ctx, userID)
	if err != nil {
		return Rotated{}, err
	}
	if !st.Enabled {
		return Rotated{}, ErrTwoFactorOff
	}
	if st.Required {
		return Rotated{}, ErrTwoFactorRequired
	}
	if err := s.clearTwoFactor(ctx, userID, false); err != nil {
		return Rotated{}, err
	}
	ns.SecondFactor, ns.Reauth = "", true
	value, csrf, err := s.createSession(ctx, userID, ns)
	if err != nil {
		return Rotated{}, err
	}
	return Rotated{Session: value, CSRF: csrf}, nil
}

// ResetTwoFactor removes another user's two-factor, by an administrator or from the server's
// command line: the secret and the recovery codes go, every session of the user ends, and the
// browsers they signed in from lose their standing. Under a policy that requires it, they set it
// up again at their next sign-in. It reports whether the user had two-factor.
func (s *Service) ResetTwoFactor(ctx context.Context, userID int64) (bool, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return false, err
	}
	return u.TwoFactor, s.clearTwoFactor(ctx, userID, true)
}

func (s *Service) clearTwoFactor(ctx context.Context, userID int64, devices bool) error {
	return wrap("two-factor off", s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_sealed = NULL, totp_enabled = 0, totp_enabled_at = NULL,
			totp_last_step = 0, version = version + 1, updated_at = ? WHERE id = ?`, s.now(), userID); err != nil {
			return err
		}
		qs := []string{
			`DELETE FROM recovery_codes WHERE user_id = ?`,
			`DELETE FROM sessions WHERE user_id = ?`,
			`DELETE FROM login_pending WHERE user_id = ?`,
		}
		if devices {
			qs = append(qs, `DELETE FROM login_devices WHERE user_id = ?`)
		}
		for _, q := range qs {
			if _, err := tx.ExecContext(ctx, q, userID); err != nil {
				return err
			}
		}
		if devices { // a reset: whoever held the account no longer holds its Telegram
			return endTelegramLink(ctx, tx, userID, true)
		}
		return nil
	}))
}

// RegenerateRecoveryCodes replaces a user's recovery codes; the old ones stop working.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID int64) ([]string, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !u.TwoFactor {
		return nil, ErrTwoFactorOff
	}
	codes, hashes, err := newRecoveryCodes(userID)
	if err != nil {
		return nil, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error { return replaceRecoveryCodes(ctx, tx, userID, hashes) })
	if err != nil {
		return nil, fmt.Errorf("auth: recovery codes: %w", err)
	}
	return codes, nil
}

// verifySecondFactor checks a TOTP code or, when given, a recovery code of a user with two-factor
// on, using it up. It says which kind passed and, for a recovery code, how many are left (-1 for a
// TOTP code).
func (s *Service) verifySecondFactor(ctx context.Context, userID int64, code, recovery string) (string, int, error) {
	if strings.TrimSpace(recovery) != "" {
		left, err := s.useRecoveryCode(ctx, userID, recovery)
		return "recovery", left, err
	}
	var sealed []byte
	var enabled bool
	err := s.db.Read().QueryRowContext(ctx, `SELECT totp_sealed, totp_enabled FROM users WHERE id = ?`, userID).Scan(&sealed, &enabled)
	if err != nil {
		return "", -1, fmt.Errorf("auth: second factor: %w", err)
	}
	if !enabled || len(sealed) == 0 {
		return "", -1, ErrInvalidCode
	}
	return "totp", -1, s.checkTOTP(ctx, userID, sealed, code)
}

// checkTOTP opens a user's secret and accepts code once: only a step later than the last one
// accepted passes, recorded in one conditional update, so a code seen once is useless (FR-003). A
// last step later than any accepted now was taken before the clock stepped back: it refuses nothing,
// or every code would be refused until the clock caught up (#668).
func (s *Service) checkTOTP(ctx context.Context, userID int64, sealed []byte, code string) error {
	secret, err := s.sealer.Open(sealed, totpAD(userID))
	if err != nil {
		return fmt.Errorf("auth: open the two-factor secret: %w", err)
	}
	step := matchTOTP(secret, code, s.clock.Now())
	if step == 0 {
		return ErrInvalidCode
	}
	var n int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND (totp_last_step < ? OR totp_last_step > ?)`,
			step, userID, step, totpStepAt(s.clock.Now())+totpSkew)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return fmt.Errorf("auth: second factor: %w", err)
	}
	if n == 0 {
		return ErrInvalidCode // already used, or an earlier step than one used
	}
	return nil
}

// Recovery codes: 10, of 16 base32 characters (80 bits), shown in groups of four.
const (
	recoveryCodes   = 10
	recoveryLetters = 16
)

// newRecoveryCodes makes a set of codes and their stored hashes.
func newRecoveryCodes(userID int64) ([]string, [][]byte, error) {
	codes := make([]string, recoveryCodes)
	hashes := make([][]byte, recoveryCodes)
	for i := range codes {
		raw := make([]byte, recoveryLetters*5/8)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("auth: recovery code: %w", err)
		}
		c := strings.ToLower(b32.EncodeToString(raw))
		codes[i] = c[0:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:16]
		hashes[i] = recoveryHash(userID, c)
	}
	return codes, hashes, nil
}

// recoveryHash is the stored form of a normalized code. 80 random bits make a fast hash enough
// (ADR-0020); the user id keeps one user's code from matching another's row.
func recoveryHash(userID int64, normalized string) []byte {
	sum := sha256.Sum256([]byte("epiak-recovery\x00" + strconv.FormatInt(userID, 10) + "\x00" + normalized))
	return sum[:]
}

// normalizeRecovery ignores case, spaces and dashes.
func normalizeRecovery(c string) string { return strings.ToLower(normalizeCode(c)) }

func replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID int64, hashes [][]byte) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return nil
}

// useRecoveryCode marks a code used, in one update, and says how many are left.
func (s *Service) useRecoveryCode(ctx context.Context, userID int64, code string) (int, error) {
	h := recoveryHash(userID, normalizeRecovery(code))
	var n int64
	left := -1
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND hash = ? AND used_at IS NULL`, s.now(), userID, h)
		if err != nil {
			return err
		}
		if n, err = res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&left)
	})
	if err != nil {
		return -1, fmt.Errorf("auth: recovery code: %w", err)
	}
	if n == 0 {
		return -1, ErrInvalidCode
	}
	return left, nil
}

// Reauthenticate opens a session's re-authentication window after the password and, for a user
// with two-factor, a code or a recovery code (FR-007). Every attempt counts on the user's
// re-authentication counter before anything is checked, and only a full success clears it: a
// correct password with a wrong code counts like any failure (the rival's flaw I-1). It returns
// the end of the window and, after a recovery code, how many are left (-1 otherwise).
func (s *Service) Reauthenticate(ctx context.Context, p Principal, password, code, recovery string) (time.Time, int, error) {
	if p.SessionID == "" {
		return time.Time{}, -1, ErrUnauthenticated
	}
	keys := []string{"reauth:" + strconv.FormatInt(p.User.ID, 10)}
	if err := s.countAttempt(ctx, keys); err != nil {
		return time.Time{}, -1, err
	}
	var hash string
	var enabled bool
	if err := s.db.Read().QueryRowContext(ctx, `SELECT password_hash, totp_enabled FROM users WHERE id = ?`, p.User.ID).Scan(&hash, &enabled); err != nil {
		return time.Time{}, -1, fmt.Errorf("auth: re-authenticate: %w", err)
	}
	ok, err := verifyPassword(password, hash)
	if err != nil {
		return time.Time{}, -1, err
	}
	if !ok {
		return time.Time{}, -1, ErrInvalidCredentials
	}
	left := -1
	if enabled {
		if strings.TrimSpace(code) == "" && strings.TrimSpace(recovery) == "" {
			return time.Time{}, -1, ErrInvalidCode
		}
		if _, left, err = s.verifySecondFactor(ctx, p.User.ID, code, recovery); err != nil {
			return time.Time{}, -1, err
		}
	}
	if err := s.clearFailures(ctx, keys); err != nil {
		return time.Time{}, -1, err
	}
	until := s.clock.Now().Add(s.reauthWindow())
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE sessions SET reauth_until = ? WHERE public_id = ? AND user_id = ?`, formatTime(until), p.SessionID, p.User.ID)
		return err
	})
	if err != nil {
		return time.Time{}, -1, fmt.Errorf("auth: re-authenticate: %w", err)
	}
	return until, left, nil
}

// SessionInfo is one active session, as the session list shows it.
type SessionInfo struct {
	ID           string    `json:"id"`
	CreatedAt    time.Time `json:"created_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	Source       string    `json:"source"`
	UserAgent    string    `json:"user_agent"`
	SecondFactor string    `json:"second_factor"`
	Current      bool      `json:"current"`
}

// ListSessions returns a user's active sessions, the most recently used first; current is the
// caller's public id, marked.
func (s *Service) ListSessions(ctx context.Context, userID int64, current string) ([]SessionInfo, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT COALESCE(public_id, ''), created_at, last_seen_at, source, user_agent, second_factor
		FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC, created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	now := s.clock.Now()
	out := []SessionInfo{}
	for rows.Next() {
		var si SessionInfo
		var created, seen string
		if err := rows.Scan(&si.ID, &created, &seen, &si.Source, &si.UserAgent, &si.SecondFactor); err != nil {
			return nil, fmt.Errorf("auth: sessions: %w", err)
		}
		if si.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		if si.LastSeenAt, err = parseTime(seen); err != nil {
			return nil, err
		}
		if now.Sub(si.LastSeenAt) > s.sessionIdle || now.Sub(si.CreatedAt) > s.sessionAbsolute {
			continue // expired: gone at its next use, not active
		}
		si.Current = si.ID != "" && si.ID == current
		out = append(out, si)
	}
	return out, rows.Err()
}

// EndSession ends one session of a user, at once.
func (s *Service) EndSession(ctx context.Context, userID int64, id string) error {
	var n int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND public_id = ?`, userID, id)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return fmt.Errorf("auth: end session: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// EndSessions ends every session of a user but the one whose public id is keep ("" for none), and
// says how many ended.
func (s *Service) EndSessions(ctx context.Context, userID int64, keep string) (int, error) {
	var n int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND COALESCE(public_id, '') != ?`, userID, keep)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("auth: end sessions: %w", err)
	}
	return int(n), nil
}

// UserByName finds an account by its name (the command line's reset).
func (s *Service) UserByName(ctx context.Context, name string) (User, error) {
	return scanUser(s.db.Read().QueryRowContext(ctx, `SELECT `+userColumns("")+` FROM users WHERE username = ?`, name))
}
