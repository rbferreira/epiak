// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package ai is the one AI provider of ADR-0016 (spec 010): its settings with the key sealed, a
// small OpenAI-compatible client, the queue every call goes through with the record of each call,
// and the features that call a model (the probable cause, the incident summary, rewriting drafts).
package ai

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Provider kinds (ADR-0016).
const (
	Ollama = "ollama"
	OpenAI = "openai"
)

// OllamaDefault is the address of a local Ollama.
const OllamaDefault = "http://localhost:11434/v1"

// Features that call a model.
const (
	ProbableCause   = "probable_cause"
	IncidentSummary = "incident_summary"
	DraftRewrite    = "draft_rewrite"
	HealthSummary   = "health_summary" // spec 044: the summary on top of the health report
	PromQLAssist    = "promql_assist"  // spec 072: a PromQL query written from a question
	Agent           = "agent"          // spec 109: what an agent plugin asks of the model, in conversations
	Test            = "test"           // the Test button; not a feature, but recorded like one
)

// Features lists the features in screen order.
var Features = []string{ProbableCause, IncidentSummary, DraftRewrite, HealthSummary, PromQLAssist, Agent}

// Limits of data-model.md.
const (
	maxURL   = 500
	maxModel = 200
	maxKey   = 1000
)

// Errors.
var (
	ErrNoProvider      = errors.New("ai: no provider")
	ErrFeatureOff      = errors.New("ai: feature off")
	ErrVersionConflict = errors.New("ai: version conflict")
	ErrUnknownFeature  = errors.New("ai: unknown feature")
)

// FieldError is a value refused, with the field and a catalog code.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("ai: %s: %s", e.Field, e.Code) }

func fieldErr(field, code string, params map[string]any) error {
	return &FieldError{Field: field, Code: code, Params: params}
}

// Provider is the provider as the API shows it: the key only as set or not.
type Provider struct {
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	KeySet  bool   `json:"key_set"`
	Version int64  `json:"version"`
}

// ProviderInput is a provider to save. A nil Key keeps the sealed one; an empty Key removes it.
type ProviderInput struct {
	Kind    string  `json:"kind"`
	BaseURL string  `json:"base_url"`
	Model   string  `json:"model"`
	Key     *string `json:"key,omitempty"`
}

// Feature is one feature's settings.
type Feature struct {
	Feature    string `json:"feature"`
	Enabled    bool   `json:"enabled"`
	Model      string `json:"model"`
	RawMetrics bool   `json:"raw_metrics"`
	Version    int64  `json:"version"`
}

// FeaturePatch changes the fields that are set.
type FeaturePatch struct {
	Enabled    *bool   `json:"enabled"`
	Model      *string `json:"model"`
	RawMetrics *bool   `json:"raw_metrics"`
}

// Store keeps the provider and the features.
type Store struct {
	DB     *db.DB
	Clock  clock.Clock
	Sealer *secrets.Sealer
	// Changed is told after the provider or a feature changes, so the runner drops what no longer
	// applies; nil: nobody.
	Changed func()
	// Location is the installation's time zone, which decides the month of the cap; nil: UTC.
	Location func() *time.Location
}

var keyAD = []byte("ai/provider")

// Clean validates in and fills Ollama's default address.
func (in *ProviderInput) Clean() error {
	in.Kind, in.BaseURL, in.Model = strings.TrimSpace(in.Kind), strings.TrimSpace(in.BaseURL), strings.TrimSpace(in.Model)
	if in.Kind != Ollama && in.Kind != OpenAI {
		return fieldErr("kind", "invalid_choice", map[string]any{"allowed": "ollama, openai"})
	}
	if in.BaseURL == "" && in.Kind == Ollama {
		in.BaseURL = OllamaDefault
	}
	in.BaseURL = strings.TrimSuffix(in.BaseURL, "/")
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fieldErr("base_url", "invalid_url", nil)
	}
	if utf8.RuneCountInString(in.BaseURL) > maxURL {
		return fieldErr("base_url", "ai_too_long", map[string]any{"max": maxURL})
	}
	if utf8.RuneCountInString(in.Model) > maxModel {
		return fieldErr("model", "ai_too_long", map[string]any{"max": maxModel})
	}
	if in.Model == "" {
		return fieldErr("model", "ai_model_required", nil)
	}
	if in.Key != nil {
		k := strings.TrimSpace(*in.Key)
		if utf8.RuneCountInString(k) > maxKey {
			return fieldErr("key", "ai_too_long", map[string]any{"max": maxKey})
		}
		in.Key = &k
	}
	return nil
}

// Get returns the provider, or ErrNoProvider.
func (s *Store) Get(ctx context.Context) (Provider, error) {
	var p Provider
	var key []byte
	err := s.DB.Read().QueryRowContext(ctx, `SELECT kind, base_url, model, key_sealed, version FROM ai_provider WHERE id = 1`).
		Scan(&p.Kind, &p.BaseURL, &p.Model, &key, &p.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, ErrNoProvider
	}
	p.KeySet = len(key) > 0
	return p, err
}

// Key returns the provider's key in the clear, "" when none: only the client calls it.
func (s *Store) Key(ctx context.Context) (string, error) {
	var key []byte
	err := s.DB.Read().QueryRowContext(ctx, `SELECT key_sealed FROM ai_provider WHERE id = 1`).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoProvider
	}
	if err != nil || len(key) == 0 {
		return "", err
	}
	plain, err := s.Sealer.Open(key, keyAD)
	if err != nil {
		return "", fmt.Errorf("ai: open key: %w", err)
	}
	return string(plain), nil
}

// Put creates the provider (version 0, none existing) or replaces it (its current version).
func (s *Store) Put(ctx context.Context, in ProviderInput, version int64, by string) (Provider, error) {
	if err := in.Clean(); err != nil {
		return Provider{}, err
	}
	var sealed []byte
	if in.Key != nil && *in.Key != "" {
		var err error
		if sealed, err = s.Sealer.Seal([]byte(*in.Key), keyAD); err != nil {
			return Provider{}, err
		}
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.putTx(ctx, tx, in, sealed, version, by) }); err != nil {
		return Provider{}, err
	}
	s.changed()
	return s.Get(ctx)
}

// PutTx is Put inside the caller's transaction, for the configuration import.
func (s *Store) PutTx(ctx context.Context, tx *sql.Tx, in ProviderInput, version int64, by string) error {
	if err := in.Clean(); err != nil {
		return err
	}
	var sealed []byte
	if in.Key != nil && *in.Key != "" {
		var err error
		if sealed, err = s.Sealer.Seal([]byte(*in.Key), keyAD); err != nil {
			return err
		}
	}
	return s.putTx(ctx, tx, in, sealed, version, by)
}

func (s *Store) putTx(ctx context.Context, tx *sql.Tx, in ProviderInput, sealed []byte, version int64, by string) error {
	now := db.FormatTime(s.Clock.Now())
	var cur int64
	var old []byte
	var oldURL string
	err := tx.QueryRowContext(ctx, `SELECT version, base_url, key_sealed FROM ai_provider WHERE id = 1`).Scan(&cur, &oldURL, &old)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if exists && cur != version || !exists && version != 0 {
		return ErrVersionConflict
	}
	if in.Key == nil {
		if exists && len(old) > 0 && !SameEndpoint(oldURL, in.BaseURL) {
			return fieldErr("key", "new_address_needs_key", nil)
		}
		sealed = old
	}
	if in.Kind == OpenAI && len(sealed) == 0 {
		return fieldErr("key", "ai_key_required", nil)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_provider (id, kind, base_url, model, key_sealed, version, updated_at, updated_by)
		VALUES (1, ?, ?, ?, ?, 1, ?, ?) ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, base_url = excluded.base_url,
		model = excluded.model, key_sealed = excluded.key_sealed, version = ai_provider.version + 1,
		updated_at = excluded.updated_at, updated_by = excluded.updated_by`, in.Kind, in.BaseURL, in.Model, sealed, now, by)
	return err
}

// SameEndpoint reports whether two base URLs have the same scheme and host (port included). A
// stored key is sent only to the endpoint it was given for, so a change of host needs a new key.
func SameEndpoint(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

// Delete removes the provider and switches every feature off.
func (s *Store) Delete(ctx context.Context, version int64, by string) error {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.DeleteTx(ctx, tx, version, by) })
	if err == nil {
		s.changed()
	}
	return err
}

// DeleteTx is Delete inside the caller's transaction.
func (s *Store) DeleteTx(ctx context.Context, tx *sql.Tx, version int64, by string) error {
	now := db.FormatTime(s.Clock.Now())
	res, err := tx.ExecContext(ctx, `DELETE FROM ai_provider WHERE id = 1 AND version = ?`, version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if tx.QueryRowContext(ctx, `SELECT 1 FROM ai_provider WHERE id = 1`).Scan(&one) == nil {
			return ErrVersionConflict
		}
		return ErrNoProvider
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_features SET enabled = 0, version = version + 1, updated_at = ?, updated_by = ?
		WHERE enabled = 1`, now, by)
	return err
}

func (s *Store) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}

// Features returns the features in screen order.
func (s *Store) Features(ctx context.Context) ([]Feature, error) {
	out := make([]Feature, 0, len(Features))
	for _, name := range Features {
		f, err := s.Feature(ctx, name)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// Feature returns one feature's settings.
func (s *Store) Feature(ctx context.Context, name string) (Feature, error) {
	f := Feature{Feature: name}
	err := s.DB.Read().QueryRowContext(ctx, `SELECT enabled, model, raw_metrics, version FROM ai_features WHERE feature = ?`, name).
		Scan(&f.Enabled, &f.Model, &f.RawMetrics, &f.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return Feature{}, ErrUnknownFeature
	}
	return f, err
}

// SetFeature changes a feature (its current version). Switching it on needs a provider.
func (s *Store) SetFeature(ctx context.Context, name string, p FeaturePatch, version int64, by string) (Feature, error) {
	if p.Model != nil {
		m := strings.TrimSpace(*p.Model)
		if utf8.RuneCountInString(m) > maxModel {
			return Feature{}, fieldErr("model", "ai_too_long", map[string]any{"max": maxModel})
		}
		p.Model = &m
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.SetFeatureTx(ctx, tx, name, p, version, by) }); err != nil {
		return Feature{}, err
	}
	s.changed()
	return s.Feature(ctx, name)
}

// SetFeatureTx is SetFeature inside the caller's transaction.
func (s *Store) SetFeatureTx(ctx context.Context, tx *sql.Tx, name string, p FeaturePatch, version int64, by string) error {
	f := Feature{Feature: name}
	err := tx.QueryRowContext(ctx, `SELECT enabled, model, raw_metrics, version FROM ai_features WHERE feature = ?`, name).
		Scan(&f.Enabled, &f.Model, &f.RawMetrics, &f.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnknownFeature
	}
	if err != nil {
		return err
	}
	if f.Version != version {
		return ErrVersionConflict
	}
	wasOn := f.Enabled
	if p.Enabled != nil {
		f.Enabled = *p.Enabled
	}
	if p.Model != nil {
		f.Model = *p.Model
	}
	if p.RawMetrics != nil {
		f.RawMetrics = *p.RawMetrics
	}
	if f.Enabled {
		var one int
		if tx.QueryRowContext(ctx, `SELECT 1 FROM ai_provider WHERE id = 1`).Scan(&one) != nil {
			return ErrNoProvider
		}
	}
	now := db.FormatTime(s.Clock.Now())
	if name == IncidentSummary && f.Enabled && !wasOn {
		// The summary starts from now: switching it on never summarizes the past (data-model.md).
		if _, err := tx.ExecContext(ctx, `UPDATE ai_summary_cursor SET resolved_at = ?,
			incident_id = (SELECT IFNULL(MAX(id), 0) FROM incidents) WHERE id = 1`, now); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE ai_features SET enabled = ?, model = ?, raw_metrics = ?, version = version + 1,
		updated_at = ?, updated_by = ? WHERE feature = ?`, f.Enabled, f.Model, f.RawMetrics, now, by, name)
	return err
}

// ModelFor is the model a feature uses: its own, or the provider's default.
func ModelFor(p Provider, f Feature) string {
	if f.Model != "" {
		return f.Model
	}
	return p.Model
}
