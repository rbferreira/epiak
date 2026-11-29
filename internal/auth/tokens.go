// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Token describes an API token. The value itself is returned only by CreateToken.
type Token struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      Scope      `json:"scope"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// CreateToken issues a token for userID and returns its value, shown once (constitution 1.0.1).
func (s *Service) CreateToken(ctx context.Context, userID int64, name string, scope Scope, expiresAt *time.Time) (string, Token, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 || (scope != ScopeRead && scope != ScopeReadWrite) {
		return "", Token{}, ErrInvalidInput
	}
	if expiresAt != nil && !expiresAt.After(s.clock.Now()) {
		return "", Token{}, ErrInvalidInput
	}
	value, prefix, hash, err := newToken()
	if err != nil {
		return "", Token{}, err
	}
	var expires any
	if expiresAt != nil {
		expires = formatTime(*expiresAt)
	}
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO api_tokens (user_id, name, hash, prefix, scope, expires_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, userID, name, hash, prefix, scope, expires, s.now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if isUniqueViolation(err) {
		return "", Token{}, ErrNameTaken
	}
	if err != nil {
		return "", Token{}, fmt.Errorf("auth: create token: %w", err)
	}
	t, err := s.token(ctx, id)
	return value, t, err
}

const tokenColumns = `id, user_id, name, prefix, scope, expires_at, last_used_at`

func scanToken(row interface{ Scan(...any) error }) (Token, error) {
	var t Token
	var expires, used sql.NullString
	err := row.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scope, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	for _, f := range []struct {
		src sql.NullString
		dst **time.Time
	}{{expires, &t.ExpiresAt}, {used, &t.LastUsedAt}} {
		if f.src.Valid {
			v, err := parseTime(f.src.String)
			if err != nil {
				return t, err
			}
			*f.dst = &v
		}
	}
	return t, nil
}

func (s *Service) token(ctx context.Context, id int64) (Token, error) {
	return scanToken(s.db.Read().QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM api_tokens WHERE id = ?`, id))
}

// ListTokens returns the tokens of userID, or of every user when userID is 0.
func (s *Service) ListTokens(ctx context.Context, userID int64) ([]Token, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+tokenColumns+` FROM api_tokens
		WHERE ? = 0 OR user_id = ? ORDER BY user_id, name`, userID, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: list tokens: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: list tokens: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken deletes a token. ownerID restricts it to that user's tokens; 0 allows any.
func (s *Service) RevokeToken(ctx context.Context, id, ownerID int64) error {
	var res sql.Result
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		res, err = tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND (? = 0 OR user_id = ?)`, id, ownerID, ownerID)
		return err
	})
	if err != nil {
		return fmt.Errorf("auth: revoke token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// lastUsedEvery limits writes: last_used_at moves at most once a minute per token.
const lastUsedEvery = time.Minute

// Token returns the caller of an API token value, or ErrUnauthenticated when it is unknown,
// expired, or its owner is disabled or must still change the default password.
func (s *Service) Token(ctx context.Context, value string) (Principal, error) {
	if !strings.HasPrefix(value, tokenPrefix) {
		return Principal{}, ErrUnauthenticated
	}
	row := s.db.Read().QueryRowContext(ctx, `SELECT `+prefixedTokenColumns+`, `+userColumns("u.")+`
		FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.hash = ?`, hashSecret(value))
	var t Token
	var u User
	var expires, used sql.NullString
	err := row.Scan(append([]any{&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scope, &expires, &used}, userFields(&u)...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("auth: token: %w", err)
	}
	now := s.clock.Now()
	if expires.Valid {
		exp, err := parseTime(expires.String)
		if err != nil {
			return Principal{}, err
		}
		if !now.Before(exp) {
			return Principal{}, ErrUnauthenticated
		}
	}
	if u.Disabled || u.MustChangePassword {
		return Principal{}, ErrUnauthenticated
	}
	stale := !used.Valid
	if used.Valid {
		last, err := parseTime(used.String)
		if err != nil {
			return Principal{}, err
		}
		stale = now.Sub(last) >= lastUsedEvery
	}
	if stale {
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, formatTime(now), t.ID)
			return err
		})
		if err != nil {
			return Principal{}, fmt.Errorf("auth: token: %w", err)
		}
	}
	return Principal{User: u, TokenID: t.ID, TokenName: t.Name, Scope: t.Scope}, nil
}

const prefixedTokenColumns = `t.id, t.user_id, t.name, t.prefix, t.scope, t.expires_at, t.last_used_at`
