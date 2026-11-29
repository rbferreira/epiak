// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package coolify

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("coolify: not found")
	ErrNameTaken       = errors.New("coolify: name already in use")
	ErrVersionConflict = errors.New("coolify: changed by someone else")
)

// FieldError is a validation failure on one field. Code is a catalog code; Params fill it.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("coolify: %s: %s", e.Field, e.Code) }

// InstanceConfig is an instance as stored, never with its token.
type InstanceConfig struct {
	Name           string `json:"name"`
	URL            string `json:"url"`
	HasSecret      bool   `json:"has_secret"`
	TLSFingerprint string `json:"tls_fingerprint"`
	TLSCAPEM       string `json:"tls_ca_pem"`
	IntervalS      int64  `json:"interval_s"`
	Enabled        bool   `json:"enabled"`
	Version        int64  `json:"version"`
}

// Resolved is an instance with its token, for the reader.
type Resolved struct {
	InstanceConfig
	Secret string `json:"-"`
}

// Conn is what the client needs to reach the instance.
func (r Resolved) Conn() Conn {
	return Conn{URL: r.URL, Token: r.Secret, Fingerprint: r.TLSFingerprint, CAPEM: r.TLSCAPEM}
}

// Store reads and writes instances.
type Store struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer
}

// NewStore returns a Store.
func NewStore(database *db.DB, clk clock.Clock, sealer *secrets.Sealer) *Store {
	return &Store{db: database, clock: clk, sealer: sealer}
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Validate checks c and fills defaults. secret is the new token, or "" to keep the stored one
// (hadSecret).
func Validate(c *InstanceConfig, secret string, hadSecret bool) error {
	if !namePattern.MatchString(c.Name) {
		return &FieldError{Field: "name", Code: "invalid_name"}
	}
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	if u, err := url.Parse(c.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return &FieldError{Field: "url", Code: "invalid_coolify_url"}
	}
	if secret == "" && !hadSecret {
		return &FieldError{Field: "secret", Code: "secret_required"}
	}
	if secret != "" && (len(secret) > 512 || strings.IndexFunc(secret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0) {
		return &FieldError{Field: "secret", Code: "invalid_coolify_token"}
	}
	if c.TLSFingerprint != "" {
		fp := NormalizeFingerprint(c.TLSFingerprint)
		if fp == "" {
			return &FieldError{Field: "tls_fingerprint", Code: "invalid_fingerprint"}
		}
		c.TLSFingerprint = fp
	}
	if c.TLSCAPEM != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(c.TLSCAPEM)) {
		return &FieldError{Field: "tls_ca_pem", Code: "invalid_ca"}
	}
	if c.IntervalS == 0 {
		c.IntervalS = 60
	}
	if c.IntervalS < 30 || c.IntervalS > 600 {
		return &FieldError{Field: "interval_s", Code: "out_of_range", Params: map[string]any{"min": 30, "max": 600}}
	}
	return nil
}

// SameEndpoint reports whether two instance URLs name the same host and port. The stored token is
// sent only there, so a new host needs a new token.
func SameEndpoint(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && strings.EqualFold(ua.Host, ub.Host)
}

// ad binds a sealed token to its instance. Names are immutable, so the binding holds.
func ad(name string) []byte { return []byte("coolify_instances/" + name) }

// CreateTx stores a new instance inside the caller's transaction, for imports that apply all or
// nothing.
func (s *Store) CreateTx(ctx context.Context, tx *sql.Tx, c InstanceConfig, secret string) error {
	if err := Validate(&c, secret, false); err != nil {
		return err
	}
	sealed, err := s.sealer.Seal([]byte(secret), ad(c.Name))
	if err != nil {
		return err
	}
	now := db.FormatTime(s.clock.Now())
	_, err = tx.ExecContext(ctx, `INSERT INTO coolify_instances (name, url, secret, tls_fingerprint,
		tls_ca_pem, interval_s, enabled, created_at, updated_at) VALUES (?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?, ?, ?)`,
		c.Name, c.URL, sealed, c.TLSFingerprint, c.TLSCAPEM, c.IntervalS, c.Enabled, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrNameTaken
	}
	if err != nil {
		return fmt.Errorf("coolify: create: %w", err)
	}
	return nil
}

// Create stores a new instance.
func (s *Store) Create(ctx context.Context, c InstanceConfig, secret string) (InstanceConfig, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.CreateTx(ctx, tx, c, secret) }); err != nil {
		return InstanceConfig{}, err
	}
	return s.Get(ctx, c.Name)
}

// Update replaces an instance whose version is still c.Version; an empty secret keeps the stored one.
func (s *Store) Update(ctx context.Context, c InstanceConfig, secret string) (InstanceConfig, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateTx(ctx, tx, c, secret) }); err != nil {
		return InstanceConfig{}, err
	}
	return s.Get(ctx, c.Name)
}

// UpdateTx is Update inside the caller's transaction.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, c InstanceConfig, secret string) error {
	old, sealed, err := s.get(ctx, tx, c.Name)
	if err != nil {
		return err
	}
	if err := Validate(&c, secret, true); err != nil {
		return err
	}
	if secret == "" && !SameEndpoint(old.URL, c.URL) {
		return &FieldError{Field: "secret", Code: "new_address_needs_key"}
	}
	if secret != "" {
		if sealed, err = s.sealer.Seal([]byte(secret), ad(c.Name)); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE coolify_instances SET url = ?, secret = ?,
		tls_fingerprint = NULLIF(?, ''), tls_ca_pem = NULLIF(?, ''), interval_s = ?, enabled = ?,
		version = version + 1, updated_at = ? WHERE name = ? AND version = ?`,
		c.URL, sealed, c.TLSFingerprint, c.TLSCAPEM, c.IntervalS, c.Enabled,
		db.FormatTime(s.clock.Now()), c.Name, c.Version)
	if err != nil {
		return fmt.Errorf("coolify: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

// Delete removes an instance whose version is still version.
func (s *Store) Delete(ctx context.Context, name string, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.DeleteTx(ctx, tx, name, version) })
}

// DeleteTx removes an instance whose version is still version, inside the caller's transaction.
// Its hosts lose the link through the foreign key; removing the ones it created is the caller's.
func (s *Store) DeleteTx(ctx context.Context, tx *sql.Tx, name string, version int64) error {
	if _, _, err := s.get(ctx, tx, name); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM coolify_instances WHERE name = ? AND version = ?`, name, version)
	if err != nil {
		return fmt.Errorf("coolify: delete: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

const columns = `name, url, secret, COALESCE(tls_fingerprint, ''), COALESCE(tls_ca_pem, ''), interval_s, enabled, version`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Get returns one instance.
func (s *Store) Get(ctx context.Context, name string) (InstanceConfig, error) {
	c, _, err := s.get(ctx, s.db.Read(), name)
	return c, err
}

func (s *Store) get(ctx context.Context, q querier, name string) (InstanceConfig, []byte, error) {
	c, sealed, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM coolify_instances WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil, ErrNotFound
	}
	return c, sealed, err
}

func scan(row interface{ Scan(...any) error }) (InstanceConfig, []byte, error) {
	var c InstanceConfig
	var sealed []byte
	err := row.Scan(&c.Name, &c.URL, &sealed, &c.TLSFingerprint, &c.TLSCAPEM, &c.IntervalS, &c.Enabled, &c.Version)
	c.HasSecret = len(sealed) > 0
	return c, sealed, err
}

// Resolve returns an instance with its token, for a test read.
func (s *Store) Resolve(ctx context.Context, name string) (Resolved, error) {
	c, sealed, err := s.get(ctx, s.db.Read(), name)
	if err != nil {
		return Resolved{}, err
	}
	plain, err := s.sealer.Open(sealed, ad(name))
	if err != nil {
		return Resolved{}, fmt.Errorf("coolify: %s token: %w", name, err)
	}
	return Resolved{InstanceConfig: c, Secret: string(plain)}, nil
}

// List returns every instance, ordered by name.
func (s *Store) List(ctx context.Context) ([]InstanceConfig, error) {
	rs, err := s.list(ctx, false)
	out := make([]InstanceConfig, len(rs))
	for i, r := range rs {
		out[i] = r.InstanceConfig
	}
	return out, err
}

// Enabled returns the enabled instances with their tokens, for the readers.
func (s *Store) Enabled(ctx context.Context) ([]Resolved, error) { return s.list(ctx, true) }

func (s *Store) list(ctx context.Context, enabledOnly bool) ([]Resolved, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM coolify_instances WHERE ? = 0 OR enabled = 1 ORDER BY name`, enabledOnly)
	if err != nil {
		return nil, fmt.Errorf("coolify: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Resolved
	for rows.Next() {
		c, sealed, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("coolify: list: %w", err)
		}
		r := Resolved{InstanceConfig: c}
		if enabledOnly {
			plain, err := s.sealer.Open(sealed, ad(c.Name))
			if err != nil {
				return nil, fmt.Errorf("coolify: %s token: %w", c.Name, err)
			}
			r.Secret = string(plain)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
