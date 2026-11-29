// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
)

// AIName is the author of what a model writes on its own (spec 010).
const AIName = "Epiak AI"

// InstallationLanguage is the language Epiak writes stored text in: the first administrator's.
func InstallationLanguage(ctx context.Context, d *db.DB) string {
	var lang sql.NullString
	_ = d.Read().QueryRowContext(ctx, `SELECT language FROM users WHERE role = 'admin' AND disabled = 0
		ORDER BY id LIMIT 1`).Scan(&lang)
	if lang.String == "" {
		return i18n.Default
	}
	return lang.String
}

// ResolvedSince returns incidents resolved after (at, id), in order, for a cursor of its own: the
// AI summary's (spec 010) reads them as the drafter does.
func (s *Store) ResolvedSince(ctx context.Context, at string, id int64, limit int) ([]Incident, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+incidentColumns+` FROM incidents
		WHERE resolved_at IS NOT NULL AND (resolved_at > ? OR (resolved_at = ? AND id > ?))
		ORDER BY resolved_at, id LIMIT ?`, at, at, id, limit)
	if err != nil {
		return nil, fmt.Errorf("knowledge: resolved incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Incident
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// Matters reports whether a resolved incident writes a draft (ADR-0015's filter, as the drafter
// applies it), for the AI summary.
func (s *Store) Matters(ctx context.Context, inc Incident, threshold time.Duration, graph func() []inventory.Node) (bool, error) {
	host := strings.TrimPrefix((&Retriever{Graph: graph}).graph().hostOf(inc.Root), "host:")
	acts, err := s.actions(ctx, s.DB.Read(), host, inc)
	if err != nil {
		return false, err
	}
	return Qualifies(inc, threshold, len(acts) > 0), nil
}

// CreateByAI writes a draft a model wrote on its own: never confirmed, named after the model.
func (s *Store) CreateByAI(ctx context.Context, model string, in Input) (Entry, error) {
	in.Status, in.Model = Draft, model
	if err := in.clean(false); err != nil {
		return Entry{}, err
	}
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.insert(ctx, tx, in, Draft, ByAI, "", AIName)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// AcceptRewrite takes a model's rewrite of a draft that a person accepted: the entry stays a
// draft, keeps its type and subjects, and names the model (spec 010, FR-025).
func (s *Store) AcceptRewrite(ctx context.Context, a Actor, id, version int64, title, body string, fields map[string]string, model string) (Entry, error) {
	// Subjects and incidents are read with the entry; the version check below keeps them current.
	full, err := s.Get(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	err = s.change(ctx, id, version, func(tx *sql.Tx, cur Entry) error {
		if cur.Status != Draft {
			return ErrNotDraft
		}
		in := Input{Type: cur.Type, Title: title, Body: body, Fields: fields, Subjects: full.Subjects, Incidents: full.Incidents}
		if err := in.clean(false); err != nil {
			return err
		}
		if err := s.write(ctx, tx, id, in, a.Name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET origin = ?, model = ? WHERE id = ?`, ByAI, model, id)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.Get(ctx, id)
}

// FieldNames are the fields of an entry type, in order.
func FieldNames(typ string) []string { return fieldsOf[typ] }

// RecentlyResolved returns the last resolved incidents, newest first, for the AI preview.
func (s *Store) RecentlyResolved(ctx context.Context, limit int) ([]Incident, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+incidentColumns+` FROM incidents
		WHERE resolved_at IS NOT NULL ORDER BY resolved_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("knowledge: resolved incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Incident
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}
