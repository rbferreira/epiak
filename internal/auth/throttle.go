// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Throttling (research R10): after freeAttempts attempts that did not succeed, for an account or a
// source address, each further one doubles the wait, up to maxBlock.
const (
	freeAttempts = 5
	maxBlock     = 15 * time.Minute
)

// DeviceLifetime is how long a browser that signed in is known by its device cookie (spec 082).
const DeviceLifetime = 90 * 24 * time.Hour

// throttleKeys are the counters an attempt is counted on. A browser that signed in as this user
// before, shown by its device cookie, has a counter of its own instead of the account's and the
// address's: someone else's failures, on a well-known name or from the same address, cannot lock it
// out, and a stolen device cookie still only gets the usual pace (OWASP's device cookies). device
// is the hash of a valid device cookie, nil otherwise.
func (s *Service) throttleKeys(ctx context.Context, a Attempt) (keys []string, device []byte, err error) {
	if a.Device != "" {
		h := hashSecret(a.Device)
		var name, expires string
		err := s.db.Read().QueryRowContext(ctx, `SELECT u.username, d.expires_at FROM login_devices d JOIN users u ON u.id = d.user_id
			WHERE d.hash = ?`, h).Scan(&name, &expires)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, nil, fmt.Errorf("auth: device: %w", err)
		case name == a.Username:
			if t, err := parseTime(expires); err == nil && s.clock.Now().Before(t) {
				return []string{"device:" + hex.EncodeToString(h)}, h, nil
			}
		}
	}
	return []string{"user:" + a.Username, "addr:" + a.Source}, nil, nil
}

// countAttempt counts one attempt on every key, in one transaction, before anything is verified;
// a key still blocked refuses the attempt without counting it. A success clears the keys.
func (s *Service) countAttempt(ctx context.Context, keys []string) error {
	now := s.clock.Now()
	var wait time.Duration
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		counts := make([]int, len(keys))
		for i, k := range keys {
			var until sql.NullString
			err := tx.QueryRowContext(ctx, `SELECT count, blocked_until FROM login_failures WHERE key = ?`, k).Scan(&counts[i], &until)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if until.Valid {
				t, err := parseTime(until.String)
				if err != nil {
					return err
				}
				if t.Sub(now) > maxBlock { // set before the clock stepped back: no block outlasts the longest (#668)
					t = now.Add(maxBlock)
					if _, err := tx.ExecContext(ctx, `UPDATE login_failures SET blocked_until = ? WHERE key = ?`, formatTime(t), k); err != nil {
						return err
					}
				}
				wait = max(wait, t.Sub(now))
			}
		}
		if wait > 0 {
			return nil
		}
		for i, k := range keys {
			count := counts[i] + 1
			var blocked any
			if count >= freeAttempts {
				blocked = formatTime(now.Add(blockFor(count)))
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO login_failures (key, count, last_at, blocked_until) VALUES (?, ?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET count = excluded.count, last_at = excluded.last_at, blocked_until = excluded.blocked_until`,
				k, count, formatTime(now), blocked); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("auth: count attempt: %w", err)
	}
	if wait > 0 {
		return &ThrottledError{RetryAfter: wait}
	}
	return nil
}

// blockFor is the wait after the count-th consecutive attempt that did not succeed: 1 s at the
// fifth, doubling.
func blockFor(count int) time.Duration {
	shift := count - freeAttempts
	if shift >= 20 { // already far past the cap; avoid overflowing the shift
		return maxBlock
	}
	return min(time.Second<<shift, maxBlock)
}

func (s *Service) clearFailures(ctx context.Context, keys []string) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, k := range keys {
			if _, err := tx.ExecContext(ctx, `DELETE FROM login_failures WHERE key = ?`, k); err != nil {
				return fmt.Errorf("auth: clear failures: %w", err)
			}
		}
		return nil
	})
}

// rememberDevice gives the browser that just signed in a new device cookie value, replacing the one
// it showed (old, a hash, or nil).
func (s *Service) rememberDevice(ctx context.Context, userID int64, old []byte) (string, error) {
	value, err := randomString(32)
	if err != nil {
		return "", err
	}
	now := s.clock.Now()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if old != nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM login_devices WHERE hash = ?`, old); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO login_devices (hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
			hashSecret(value), userID, formatTime(now), formatTime(now.Add(DeviceLifetime)))
		return err
	})
	if err != nil {
		return "", fmt.Errorf("auth: device: %w", err)
	}
	return value, nil
}

// PruneLoginFailures deletes the failure counters whose last attempt is older than the longest
// block, which no longer throttle anyone, the device cookies and pending sign-ins that expired, and
// the sessions past their idle or absolute limit, which Session refuses (#670).
func (s *Service) PruneLoginFailures(ctx context.Context) error {
	now := s.clock.Now()
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_failures WHERE last_at < ?`, formatTime(now.Add(-maxBlock))); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE last_seen_at < ? OR created_at < ?`,
			formatTime(now.Add(-s.sessionIdle)), formatTime(now.Add(-s.sessionAbsolute))); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM login_pending WHERE expires_at < ?`, formatTime(now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM login_devices WHERE expires_at < ?`, formatTime(now))
		return err
	})
}
