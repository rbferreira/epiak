// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNone            = errors.New("offsite: no off-site target")
	ErrVersionConflict = errors.New("offsite: changed by someone else")
)

// secretAD binds the sealed secret to its column.
var secretAD = []byte("backup_offsite/secret")

// Status is the outcome of the latest copy: shown on the Backups screen and watched by Epiak's
// own monitoring.
type Status struct {
	At        time.Time `json:"at"`
	OK        bool      `json:"ok"`
	File      string    `json:"file,omitempty"`
	SizeBytes int64     `json:"size_bytes"`
	Error     string    `json:"error,omitempty" i18n:"external"`
}

// View is the target as the API shows it: the secret only as set.
type View struct {
	Kind      string  `json:"kind"`
	S3        *S3     `json:"s3,omitempty"`
	SFTP      *SFTP   `json:"sftp,omitempty"`
	SecretSet bool    `json:"secret_set"`
	Last      *Status `json:"last,omitempty"`
	Version   int64   `json:"version"`
}

// Store keeps the one off-site target.
type Store struct {
	DB     *db.DB
	Clock  clock.Clock
	Sealer *secrets.Sealer
}

type row struct {
	cfg     Config
	sealed  []byte
	version int64
	last    *Status
}

func (s *Store) read(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (row, bool, error) {
	var r row
	var cfg string
	var lastAt, lastErr, lastFile sql.NullString
	var lastOK, lastBytes sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT config, secret_sealed, version, last_at, last_ok, last_error, last_file, last_bytes
		FROM backup_offsite WHERE id = 1`).Scan(&cfg, &r.sealed, &r.version, &lastAt, &lastOK, &lastErr, &lastFile, &lastBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("offsite: read: %w", err)
	}
	if err := json.Unmarshal([]byte(cfg), &r.cfg); err != nil {
		return r, false, fmt.Errorf("offsite: read: %w", err)
	}
	if lastAt.Valid {
		at, err := db.ParseTime(lastAt.String)
		if err != nil {
			return r, false, err
		}
		r.last = &Status{At: at, OK: lastOK.Int64 == 1, File: lastFile.String, SizeBytes: lastBytes.Int64, Error: lastErr.String}
	}
	return r, true, nil
}

// Get returns the target; with none, a view of kind "none".
func (s *Store) Get(ctx context.Context) (View, error) {
	r, ok, err := s.read(ctx, s.DB.Read())
	if err != nil || !ok {
		return View{Kind: KindNone}, err
	}
	return View{Kind: r.cfg.Kind, S3: r.cfg.S3, SFTP: r.cfg.SFTP, SecretSet: len(r.sealed) > 0, Last: r.last, Version: r.version}, nil
}

// LastStatus is the outcome of the latest copy, nil when there was none since the target was set.
func (s *Store) LastStatus(ctx context.Context) (*Status, error) {
	v, err := s.Get(ctx)
	return v.Last, err
}

// Put sets the target (version 0 when none exists, else its current version). The kind "none"
// removes it.
func (s *Store) Put(ctx context.Context, in Input, version int64, by string) (View, error) {
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.PutTx(ctx, tx, in, version, by) }); err != nil {
		return View{}, err
	}
	return s.Get(ctx)
}

// PutTx is Put inside the caller's transaction, for the configuration import.
func (s *Store) PutTx(ctx context.Context, tx *sql.Tx, in Input, version int64, by string) error {
	cfg, err := in.Config()
	if err != nil {
		return err
	}
	cur, exists, err := s.read(ctx, tx)
	if err != nil {
		return err
	}
	if exists && cur.version != version || !exists && version != 0 {
		return ErrVersionConflict
	}
	if cfg.Kind == KindNone {
		_, err := tx.ExecContext(ctx, `DELETE FROM backup_offsite WHERE id = 1`)
		return err
	}
	var sealed []byte
	switch {
	case in.Secret != nil:
		sec, err := cleanSecret(cfg, *in.Secret)
		if err != nil {
			return err
		}
		if sealed, err = s.Sealer.Seal([]byte(sec), secretAD); err != nil {
			return err
		}
	case exists && len(cur.sealed) > 0 && SameDestination(cur.cfg, cfg):
		sealed = cur.sealed
	case exists && len(cur.sealed) > 0:
		return fieldErr("secret", "offsite_new_address_needs_secret", nil)
	default:
		return fieldErr("secret", "offsite_required", nil)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	// A new setting starts with a clean status: what failed before was another setting's failure.
	_, err = tx.ExecContext(ctx, `INSERT INTO backup_offsite (id, kind, config, secret_sealed, version, updated_at, updated_by)
		VALUES (1, ?, ?, ?, 1, ?, ?) ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, config = excluded.config,
		secret_sealed = excluded.secret_sealed, version = backup_offsite.version + 1, updated_at = excluded.updated_at,
		updated_by = excluded.updated_by, last_at = NULL, last_ok = NULL, last_error = NULL, last_file = NULL,
		last_bytes = NULL`, cfg.Kind, string(raw), sealed, db.FormatTime(s.Clock.Now()), by)
	return err
}

// Record stores the outcome of a copy. Without a target it does nothing.
func (s *Store) Record(ctx context.Context, st Status) error {
	ok := 0
	if st.OK {
		ok = 1
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE backup_offsite SET last_at = ?, last_ok = ?, last_error = NULLIF(?, ''),
			last_file = NULLIF(?, ''), last_bytes = ? WHERE id = 1`, db.FormatTime(st.At), ok, st.Error, st.File, st.SizeBytes)
		return err
	})
}

// secret returns the secret in the clear: only the connection to the target calls it.
func (s *Store) secret(r row) (string, error) {
	plain, err := s.Sealer.Open(r.sealed, secretAD)
	if err != nil {
		return "", fmt.Errorf("offsite: open secret: %w", err)
	}
	return string(plain), nil
}

// Open connects to the saved target, or returns ErrNone.
func (s *Store) Open(ctx context.Context) (Target, error) {
	r, ok, err := s.read(ctx, s.DB.Read())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNone
	}
	sec, err := s.secret(r)
	if err != nil {
		return nil, err
	}
	return s.connect(ctx, r.cfg, sec)
}

func (s *Store) connect(ctx context.Context, cfg Config, secret string) (Target, error) {
	switch cfg.Kind {
	case KindS3:
		return newS3(*cfg.S3, secret, s.Clock.Now), nil
	case KindSFTP:
		return openSFTP(ctx, *cfg.SFTP, secret)
	}
	return nil, ErrNone
}

// TestResult is what the Test button learns.
type TestResult struct {
	// OK: a small file was written and removed. False with HostKey set: the server was reached and
	// its host key is here to be confirmed and saved; nothing was sent to it.
	OK          bool   `json:"ok"`
	HostKey     string `json:"host_key,omitempty"`
	HostKeyType string `json:"host_key_type,omitempty"`
}

// Test tries a target as typed (the saved secret is used when the form leaves it empty and the
// destination is the saved one). An SFTP target with no fingerprint yet only reads the server's
// host key; nothing is signed in or sent until it is saved with that fingerprint.
func (s *Store) Test(ctx context.Context, in Input) (TestResult, error) {
	if in.Kind == KindSFTP && in.SFTP != nil && in.SFTP.HostKeyFingerprint == "" {
		check := *in.SFTP
		check.HostKeyFingerprint = "SHA256:placeholder-until-the-key-is-read"
		cs, err := cleanSFTP(check)
		if err != nil {
			return TestResult{}, err
		}
		fp, typ, err := FetchHostKey(ctx, cs.Host, cs.Port)
		if err != nil {
			return TestResult{}, err
		}
		return TestResult{HostKey: fp, HostKeyType: typ}, nil
	}
	cfg, err := in.Config()
	if err != nil {
		return TestResult{}, err
	}
	if cfg.Kind == KindNone {
		return TestResult{}, fieldErr("kind", "invalid_choice", map[string]any{"allowed": "s3, sftp"})
	}
	var secret string
	if in.Secret != nil {
		if secret, err = cleanSecret(cfg, *in.Secret); err != nil {
			return TestResult{}, err
		}
	} else {
		r, ok, err := s.read(ctx, s.DB.Read())
		if err != nil {
			return TestResult{}, err
		}
		if !ok || len(r.sealed) == 0 || !SameDestination(r.cfg, cfg) {
			return TestResult{}, fieldErr("secret", "offsite_required", nil)
		}
		if secret, err = s.secret(r); err != nil {
			return TestResult{}, err
		}
	}
	t, err := s.connect(ctx, cfg, secret)
	if err != nil {
		return TestResult{}, err
	}
	defer func() { _ = t.Close() }()
	if err := roundTrip(ctx, t, s.Clock.Now()); err != nil {
		return TestResult{}, err
	}
	return TestResult{OK: true}, nil
}

// roundTrip writes a small file and removes it, which proves the account can do what a copy and
// its retention need.
func roundTrip(ctx context.Context, t Target, now time.Time) error {
	name := fmt.Sprintf("epiak-test-%d.txt", now.Unix())
	body := []byte("Epiak off-site test. This file is removed at once.\n")
	if err := t.Put(ctx, name, bytes.NewReader(body), int64(len(body))); err != nil {
		return err
	}
	return t.Delete(ctx, name)
}
