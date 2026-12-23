// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

// ValidUsername reports whether s has the shape of a username; no other name can exist.
func ValidUsername(s string) bool { return usernamePattern.MatchString(s) }

// validLanguage reports whether lang is an accepted language setting ("" means browser default).
func validLanguage(lang string) bool { return lang == "" || lang == "en" || lang == "pt-BR" }

// CreateUser adds an account.
func (s *Service) CreateUser(ctx context.Context, username, password string, role Role, language string) (User, error) {
	if !usernamePattern.MatchString(username) || !role.Valid() || !validLanguage(language) {
		return User{}, ErrInvalidInput
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return User{}, err
	}
	now := s.now()
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, language, created_at, updated_at)
			VALUES (?, ?, ?, NULLIF(?, ''), ?, ?)`, username, hash, role, language, now, now)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if isUniqueViolation(err) {
		return User{}, ErrNameTaken
	}
	if err != nil {
		return User{}, fmt.Errorf("auth: create user: %w", err)
	}
	return s.GetUser(ctx, id)
}

// GetUser returns one account.
func (s *Service) GetUser(ctx context.Context, id int64) (User, error) {
	return scanUser(s.db.Read().QueryRowContext(ctx, `SELECT `+userColumns("")+` FROM users WHERE id = ?`, id))
}

// ListUsers returns every account, ordered by username.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+userColumns("")+` FROM users ORDER BY username`)
	if err != nil {
		return nil, fmt.Errorf("auth: list users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var users []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: list users: %w", err)
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// UserUpdate holds the fields to change; nil means unchanged.
type UserUpdate struct {
	Role     *Role
	Language *string
	UTC      *bool
	Disabled *bool
	Password *string // set by an administrator; the user's sessions end
}

// UpdateUser changes an account if its version is still version (optimistic concurrency,
// research R8). It refuses to leave the system without an enabled administrator.
func (s *Service) UpdateUser(ctx context.Context, id, version int64, up UserUpdate) (User, error) {
	if (up.Role != nil && !up.Role.Valid()) || (up.Language != nil && !validLanguage(*up.Language)) {
		return User{}, ErrInvalidInput
	}
	var hash string
	if up.Password != nil {
		if err := ValidatePassword(*up.Password); err != nil {
			return User{}, err
		}
		var err error
		if hash, err = hashPassword(*up.Password); err != nil {
			return User{}, err
		}
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns("")+` FROM users WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if cur.Version != version {
			return ErrVersionConflict
		}
		next := cur
		if up.Role != nil {
			next.Role = *up.Role
		}
		if up.Language != nil {
			next.Language = *up.Language
		}
		if up.UTC != nil {
			next.UTC = *up.UTC
		}
		if up.Disabled != nil {
			next.Disabled = *up.Disabled
		}
		if cur.Role == RoleAdmin && !cur.Disabled && (next.Role != RoleAdmin || next.Disabled) {
			if err := ensureAnotherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, language = NULLIF(?, ''), utc = ?, disabled = ?,
			version = version + 1, updated_at = ? WHERE id = ?`,
			next.Role, next.Language, next.UTC, next.Disabled, s.now(), id); err != nil {
			return err
		}
		if hash != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = 0 WHERE id = ?`, hash, id); err != nil {
				return err
			}
		}
		if hash != "" || next.Disabled {
			// The browsers that signed in before lose their standing too: a device cookie copied
			// with a session must not keep its own throttle counter (review finding 5).
			// A sign-in waiting for its code ends too: it was opened with the old password (review of
			// spec 089, finding 5).
			for _, q := range []string{`DELETE FROM sessions WHERE user_id = ?`, `DELETE FROM login_devices WHERE user_id = ?`,
				`DELETE FROM login_pending WHERE user_id = ?`} {
				if _, err := tx.ExecContext(ctx, q, id); err != nil {
					return err
				}
			}
			if err := endTelegramLink(ctx, tx, id, next.Disabled); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return User{}, wrap("update user", err)
	}
	return s.GetUser(ctx, id)
}

// DeleteUser removes an account, its sessions and its tokens.
func (s *Service) DeleteUser(ctx context.Context, id, version int64) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		cur, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns("")+` FROM users WHERE id = ?`, id))
		if err != nil {
			return err
		}
		if cur.Version != version {
			return ErrVersionConflict
		}
		if cur.Role == RoleAdmin && !cur.Disabled {
			if err := ensureAnotherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
		return err
	})
	return wrap("delete user", err)
}

func ensureAnotherAdmin(ctx context.Context, tx *sql.Tx, exceptID int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, exceptID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// PasswordChanged is a password change that went through: whether it was the forced change of the
// first start, the caller's new session (its cookie value and CSRF token) and the caller's new
// device cookie.
type PasswordChanged struct {
	Forced                bool
	Session, CSRF, Device string
}

// ChangePasswordFrom sets a user's own password after checking the current one, which is throttled
// like a login, on its own key (spec 082, E10). Every session of the user ends, the caller's
// included, and the caller gets a new one that starts with ns, its re-authentication window open
// since the current password was just given; every device cookie of the user stops counting as a
// known browser, and the caller's browser gets a new one; with revokeTokens, the user's API tokens
// are revoked too.
func (s *Service) ChangePasswordFrom(ctx context.Context, userID int64, current, next string, ns NewSession, revokeTokens bool) (PasswordChanged, error) {
	if err := ValidatePassword(next); err != nil {
		return PasswordChanged{}, err
	}
	// The same password twice is a typing slip, refused before it counts as an attempt: it reveals
	// nothing, and five of them must not block the change (review finding 14).
	if current == next {
		return PasswordChanged{}, ErrInvalidInput
	}
	keys := []string{"password:" + strconv.FormatInt(userID, 10)}
	if err := s.countAttempt(ctx, keys); err != nil {
		return PasswordChanged{}, err
	}
	var hash string
	var forced bool
	err := s.db.Read().QueryRowContext(ctx, `SELECT password_hash, must_change_password FROM users WHERE id = ?`, userID).Scan(&hash, &forced)
	if errors.Is(err, sql.ErrNoRows) {
		return PasswordChanged{}, ErrNotFound
	}
	if err != nil {
		return PasswordChanged{}, fmt.Errorf("auth: change password: %w", err)
	}
	ok, err := verifyPassword(current, hash)
	if err != nil {
		return PasswordChanged{}, err
	}
	if !ok {
		return PasswordChanged{}, ErrInvalidCredentials
	}
	newHash, err := hashPassword(next)
	if err != nil {
		return PasswordChanged{}, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = 0,
			version = version + 1, updated_at = ? WHERE id = ?`, newHash, s.now(), userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_devices WHERE user_id = ?`, userID); err != nil {
			return err
		}
		// A sign-in waiting for its code was opened with the old password (review of spec 089).
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_pending WHERE user_id = ?`, userID); err != nil {
			return err
		}
		if err := endTelegramLink(ctx, tx, userID, false); err != nil {
			return err
		}
		if revokeTokens {
			if _, err := tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE user_id = ?`, userID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM login_failures WHERE key = ?`, keys[0])
		return err
	})
	if err != nil {
		return PasswordChanged{}, fmt.Errorf("auth: change password: %w", err)
	}
	ns.Reauth = true
	value, csrf, err := s.createSession(ctx, userID, ns)
	if err != nil {
		return PasswordChanged{}, err
	}
	device, err := s.rememberDevice(ctx, userID, nil)
	if err != nil {
		return PasswordChanged{}, err
	}
	return PasswordChanged{Forced: forced, Session: value, CSRF: csrf, Device: device}, nil
}

// endTelegramLink removes the link tokens waiting for a user and, with link, the user's Telegram
// link too. The tokens go with every change that ends the user's sessions, so a link started
// before it is not finished after it. The link goes with a disabled account and a two-factor reset
// (review of 2026-12-22, finding 1); a new password keeps it, since linking asks for the password
// and the person sees and removes the link in their profile (#825).
func endTelegramLink(ctx context.Context, tx *sql.Tx, userID int64, link bool) error {
	qs := []string{`DELETE FROM telegram_link_tokens WHERE user_id = ?`}
	if link {
		qs = append(qs, `DELETE FROM telegram_links WHERE user_id = ?`)
	}
	for _, q := range qs {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	return nil
}

// wrap adds context to unexpected errors and passes the package's own errors through unchanged.
func wrap(op string, err error) error {
	for _, known := range []error{ErrNotFound, ErrVersionConflict, ErrLastAdmin, ErrNameTaken, ErrInvalidInput, ErrTwoFactorOn} {
		if errors.Is(err, known) {
			return err
		}
	}
	if err != nil {
		return fmt.Errorf("auth: %s: %w", op, err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
