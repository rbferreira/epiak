// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package targets stores the exporters Epiak collects from (data-model.md, targets) and
// validates them. Collection reads them through Enabled; the API edits them.
package targets

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("targets: not found")
	ErrNameTaken       = errors.New("targets: name already in use")
	ErrVersionConflict = errors.New("targets: changed by someone else")
)

// FieldError is a validation failure on one field. Code is a catalog code; Params fill it.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("targets: %s: %s", e.Field, e.Code) }

// Filter keeps or drops series by metric name before they are stored (spec 001, clarification).
type Filter struct {
	Mode     string   `json:"mode"` // none, keep or drop
	Patterns []string `json:"patterns"`
}

// Auth is how Epiak authenticates to the exporter. The secret is write-only.
type Auth struct {
	Kind      string `json:"kind"` // none, basic or bearer
	Username  string `json:"username,omitempty"`
	HasSecret bool   `json:"has_secret"`
}

// TLS adjusts certificate verification for HTTPS exporters.
type TLS struct {
	CAPEM      string `json:"ca_pem,omitempty"`
	SkipVerify bool   `json:"skip_verify"`
}

// Target is a stored target, without its secret.
type Target struct {
	Name        string            `json:"name"`
	URL         string            `json:"url"`
	IntervalS   int64             `json:"interval_s"`
	TimeoutS    int64             `json:"timeout_s"`
	Labels      map[string]string `json:"labels"`
	SeriesLimit *int64            `json:"series_limit"`
	Filter      Filter            `json:"filter"`
	Auth        Auth              `json:"auth"`
	TLS         TLS               `json:"tls"`
	Enabled     bool              `json:"enabled"`
	// Spec 002: the host the target collects from, and how long collection fails before it
	// opens an incident.
	Host     string `json:"host,omitempty"`
	ConfirmS int64  `json:"confirm_s"`
	Version  int64  `json:"version"`
}

// DefaultConfirmS is the default confirmation time of a collection failure (spec 002, R15).
const DefaultConfirmS = 60

// Key is the target's object key for the incident engine.
func (t Target) Key() string { return "target:" + t.Name }

// Resolved is a target ready for collection, with its secret opened.
type Resolved struct {
	Target
	Secret string
}

// Store reads and writes targets.
type Store struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer
}

// New returns a Store.
func New(database *db.DB, clk clock.Clock, sealer *secrets.Sealer) *Store {
	return &Store{db: database, clock: clk, sealer: sealer}
}

var (
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	labelPattern   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	patternPattern = regexp.MustCompile(`^[a-zA-Z_:*][a-zA-Z0-9_:*]*$`)
)

// reservedLabels are set by Epiak itself on collected series; host on those of a host's targets.
var reservedLabels = map[string]bool{"job": true, "instance": true, "host": true}

// Validate checks t and fills defaults (timeout). secret is the new secret, if any; hadSecret
// says whether one is already stored, so an update may keep it.
func Validate(t *Target, secret string, hadSecret bool) error {
	if !namePattern.MatchString(t.Name) {
		return &FieldError{Field: "name", Code: "invalid_target_name"}
	}
	u, err := url.Parse(t.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return &FieldError{Field: "url", Code: "invalid_target_url"}
	}
	if t.IntervalS == 0 {
		t.IntervalS = 60
	}
	if t.IntervalS < 10 || t.IntervalS > 3600 {
		return &FieldError{Field: "interval_s", Code: "out_of_range", Params: map[string]any{"min": 10, "max": 3600}}
	}
	if t.TimeoutS == 0 {
		t.TimeoutS = min(10, t.IntervalS)
	}
	if t.TimeoutS < 1 || t.TimeoutS > t.IntervalS {
		return &FieldError{Field: "timeout_s", Code: "out_of_range", Params: map[string]any{"min": 1, "max": t.IntervalS}}
	}
	for name := range t.Labels {
		if !labelPattern.MatchString(name) || strings.HasPrefix(name, "__") {
			return &FieldError{Field: "labels", Code: "invalid_label_name", Params: map[string]any{"name": name}}
		}
		if reservedLabels[name] {
			return &FieldError{Field: "labels", Code: "reserved_label", Params: map[string]any{"name": name}}
		}
	}
	if l := t.SeriesLimit; l != nil && (*l < 1 || *l > 1_000_000) {
		return &FieldError{Field: "series_limit", Code: "out_of_range", Params: map[string]any{"min": 1, "max": 1_000_000}}
	}
	if t.Filter.Mode == "" {
		t.Filter.Mode = "none"
	}
	switch t.Filter.Mode {
	case "none":
		t.Filter.Patterns = nil
	case "keep", "drop":
		if len(t.Filter.Patterns) == 0 {
			return &FieldError{Field: "filter", Code: "filter_patterns_required"}
		}
		for _, p := range t.Filter.Patterns {
			if !patternPattern.MatchString(p) {
				return &FieldError{Field: "filter", Code: "invalid_filter_pattern", Params: map[string]any{"pattern": p}}
			}
		}
	default:
		return &FieldError{Field: "filter", Code: "invalid_choice", Params: map[string]any{"field": "filter.mode", "allowed": "none, keep, drop"}}
	}
	if t.Auth.Kind == "" {
		t.Auth.Kind = "none"
	}
	switch t.Auth.Kind {
	case "none":
		t.Auth.Username = ""
	case "basic":
		if t.Auth.Username == "" || (secret == "" && !hadSecret) {
			return &FieldError{Field: "auth", Code: "auth_incomplete"}
		}
	case "bearer":
		t.Auth.Username = ""
		if secret == "" && !hadSecret {
			return &FieldError{Field: "auth", Code: "auth_incomplete"}
		}
	default:
		return &FieldError{Field: "auth", Code: "invalid_choice", Params: map[string]any{"field": "auth.kind", "allowed": "none, basic, bearer"}}
	}
	if t.TLS.CAPEM != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(t.TLS.CAPEM)) {
		return &FieldError{Field: "tls", Code: "invalid_ca"}
	}
	if t.ConfirmS == 0 {
		t.ConfirmS = DefaultConfirmS
	}
	if t.ConfirmS < 1 || t.ConfirmS > 3600 {
		return &FieldError{Field: "confirm_s", Code: "out_of_range", Params: map[string]any{"min": 1, "max": 3600}}
	}
	if t.Labels == nil {
		t.Labels = map[string]string{}
	}
	return nil
}

// hostID returns the id of the named host, or nil for "".
func hostID(ctx context.Context, q querier, name string) (any, error) {
	if name == "" {
		return nil, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &FieldError{Field: "host", Code: "unknown_host", Params: map[string]any{"name": name}}
	}
	if err != nil {
		return nil, fmt.Errorf("targets: host %s: %w", name, err)
	}
	return id, nil
}

// ad binds a sealed secret to its target. Names are immutable, so the binding holds.
func ad(name string) []byte { return []byte("targets/" + name) }

// Create stores a new target. secret is the basic password or bearer token, or "".
func (s *Store) Create(ctx context.Context, t Target, secret string) (Target, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.CreateTx(ctx, tx, t, secret) }); err != nil {
		return Target{}, err
	}
	return s.Get(ctx, t.Name)
}

// CreateTx is Create inside the caller's transaction, for imports that apply all or nothing.
func (s *Store) CreateTx(ctx context.Context, tx *sql.Tx, t Target, secret string) error {
	if err := Validate(&t, secret, false); err != nil {
		return err
	}
	sealed, err := s.seal(t, secret)
	if err != nil {
		return err
	}
	host, err := hostID(ctx, tx, t.Host)
	if err != nil {
		return err
	}
	labels, _ := json.Marshal(t.Labels)
	patterns, _ := json.Marshal(nonNil(t.Filter.Patterns))
	now := db.FormatTime(s.clock.Now())
	_, err = tx.ExecContext(ctx, `INSERT INTO targets (name, url, interval_s, timeout_s, labels, series_limit,
		filter_mode, filter_patterns, auth_kind, auth_username, auth_secret, tls_ca_pem, tls_skip_verify, enabled,
		host_id, confirm_s, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?)`,
		t.Name, t.URL, t.IntervalS, t.TimeoutS, string(labels), t.SeriesLimit, t.Filter.Mode, string(patterns),
		t.Auth.Kind, t.Auth.Username, sealed, t.TLS.CAPEM, t.TLS.SkipVerify, t.Enabled, host, t.ConfirmS, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrNameTaken
	}
	if err != nil {
		return fmt.Errorf("targets: create: %w", err)
	}
	return nil
}

func (s *Store) seal(t Target, secret string) ([]byte, error) {
	if t.Auth.Kind == "none" || secret == "" {
		return nil, nil
	}
	return s.sealer.Seal([]byte(secret), ad(t.Name))
}

// Update replaces a target whose version is still t.Version. An empty secret keeps the stored
// one, unless authentication is switched off.
func (s *Store) Update(ctx context.Context, t Target, secret string) (Target, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateTx(ctx, tx, t, secret) }); err != nil {
		return Target{}, err
	}
	return s.Get(ctx, t.Name)
}

// UpdateTx is Update inside the caller's transaction.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, t Target, secret string) error {
	cur, sealed, err := s.get(ctx, tx, t.Name)
	if err != nil {
		return err
	}
	if err := Validate(&t, secret, cur.Auth.HasSecret); err != nil {
		return err
	}
	// The stored secret goes only to the endpoint it was given for (spec 082, E3).
	if t.Auth.Kind != "none" && secret == "" && len(sealed) > 0 && !secrets.SameEndpoint(cur.URL, t.URL) {
		return &FieldError{Field: "auth.secret", Code: "new_address_needs_secret"}
	}
	switch {
	case t.Auth.Kind == "none":
		sealed = nil
	case secret != "":
		if sealed, err = s.seal(t, secret); err != nil {
			return err
		}
	}
	host, err := hostID(ctx, tx, t.Host)
	if err != nil {
		return err
	}
	labels, _ := json.Marshal(t.Labels)
	patterns, _ := json.Marshal(nonNil(t.Filter.Patterns))
	res, err := tx.ExecContext(ctx, `UPDATE targets SET url = ?, interval_s = ?, timeout_s = ?, labels = ?,
		series_limit = ?, filter_mode = ?, filter_patterns = ?, auth_kind = ?, auth_username = NULLIF(?, ''),
		auth_secret = ?, tls_ca_pem = NULLIF(?, ''), tls_skip_verify = ?, enabled = ?, host_id = ?, confirm_s = ?,
		version = version + 1, updated_at = ? WHERE name = ? AND version = ?`,
		t.URL, t.IntervalS, t.TimeoutS, string(labels), t.SeriesLimit, t.Filter.Mode, string(patterns), t.Auth.Kind,
		t.Auth.Username, sealed, t.TLS.CAPEM, t.TLS.SkipVerify, t.Enabled, host, t.ConfirmS, db.FormatTime(s.clock.Now()),
		t.Name, t.Version)
	if err != nil {
		return fmt.Errorf("targets: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

// Delete removes a target whose version is still version. Its stored data ages out normally.
func (s *Store) Delete(ctx context.Context, name string, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.DeleteTx(ctx, tx, name, version) })
}

// DeleteTx is Delete inside the caller's transaction.
func (s *Store) DeleteTx(ctx context.Context, tx *sql.Tx, name string, version int64) error {
	if _, _, err := s.get(ctx, tx, name); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM targets WHERE name = ? AND version = ?`, name, version)
	if err != nil {
		return fmt.Errorf("targets: delete: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

// Get returns one target.
func (s *Store) Get(ctx context.Context, name string) (Target, error) {
	t, _, err := s.get(ctx, s.db.Read(), name)
	return t, err
}

const columns = `name, url, interval_s, timeout_s, labels, series_limit, filter_mode, filter_patterns, auth_kind,
	COALESCE(auth_username, ''), auth_secret, COALESCE(tls_ca_pem, ''), tls_skip_verify, enabled,
	COALESCE((SELECT h.name FROM hosts h WHERE h.id = targets.host_id), ''), confirm_s, version`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) get(ctx context.Context, q querier, name string) (Target, []byte, error) {
	t, sealed, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM targets WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, nil, ErrNotFound
	}
	return t, sealed, err
}

func scan(row interface{ Scan(...any) error }) (Target, []byte, error) {
	var t Target
	var labels, patterns string
	var limit sql.NullInt64
	var sealed []byte
	err := row.Scan(&t.Name, &t.URL, &t.IntervalS, &t.TimeoutS, &labels, &limit, &t.Filter.Mode, &patterns,
		&t.Auth.Kind, &t.Auth.Username, &sealed, &t.TLS.CAPEM, &t.TLS.SkipVerify, &t.Enabled, &t.Host, &t.ConfirmS, &t.Version)
	if err != nil {
		return t, nil, err
	}
	if limit.Valid {
		t.SeriesLimit = &limit.Int64
	}
	if err := json.Unmarshal([]byte(labels), &t.Labels); err != nil {
		return t, nil, fmt.Errorf("targets: %s labels: %w", t.Name, err)
	}
	if err := json.Unmarshal([]byte(patterns), &t.Filter.Patterns); err != nil {
		return t, nil, fmt.Errorf("targets: %s patterns: %w", t.Name, err)
	}
	t.Auth.HasSecret = sealed != nil
	return t, sealed, nil
}

// List returns every target, ordered by name.
func (s *Store) List(ctx context.Context) ([]Target, error) {
	rs, err := s.list(ctx, false)
	out := make([]Target, len(rs))
	for i, r := range rs {
		out[i] = r.Target
	}
	return out, err
}

// Enabled returns the enabled targets with their secrets, for collection.
func (s *Store) Enabled(ctx context.Context) ([]Resolved, error) { return s.list(ctx, true) }

func (s *Store) list(ctx context.Context, enabledOnly bool) ([]Resolved, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM targets WHERE ? = 0 OR enabled = 1 ORDER BY name`, enabledOnly)
	if err != nil {
		return nil, fmt.Errorf("targets: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Resolved
	for rows.Next() {
		t, sealed, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("targets: list: %w", err)
		}
		r := Resolved{Target: t}
		if enabledOnly && sealed != nil {
			plain, err := s.sealer.Open(sealed, ad(t.Name))
			if err != nil {
				return nil, fmt.Errorf("targets: %s secret: %w", t.Name, err)
			}
			r.Secret = string(plain)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Interval and Timeout as durations, for collection.
func (t Target) Interval() time.Duration { return time.Duration(t.IntervalS) * time.Second }

// Timeout is the collection timeout.
func (t Target) Timeout() time.Duration { return time.Duration(t.TimeoutS) * time.Second }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
