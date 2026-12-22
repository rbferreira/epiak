// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package audit records who did what, when and from where (FR-009), and deletes entries older
// than the history retention (ADR-0007).
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// ActorKind says what performed an action.
type ActorKind string

// Actor kinds.
const (
	ActorUser   ActorKind = "user"
	ActorToken  ActorKind = "token"
	ActorSystem ActorKind = "system"
)

// Entry is one audit record. Detail must never hold secret values: record the names of changed
// fields, not their contents.
type Entry struct {
	ID        int64          `json:"id"`
	At        time.Time      `json:"at"`
	ActorKind ActorKind      `json:"actor_kind"`
	ActorID   int64          `json:"actor_id,omitempty"`
	ActorName string         `json:"actor_name"`
	Action    string         `json:"action"`
	Object    string         `json:"object,omitempty"`
	Detail    map[string]any `json:"detail,omitempty" i18n:"data"`
	Source    string         `json:"source,omitempty"`
}

// Log writes and reads the audit log.
type Log struct {
	db    *db.DB
	clock clock.Clock
}

// New returns a Log.
func New(database *db.DB, clk clock.Clock) *Log { return &Log{db: database, clock: clk} }

// Record appends an entry, stamping it with the current time.
func (l *Log) Record(ctx context.Context, e Entry) error {
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if e.Detail == nil {
		detail = []byte("{}")
	}
	var actorID any
	if e.ActorID != 0 {
		actorID = e.ActorID
	}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_log (at, actor_kind, actor_id, actor_name, action, object, detail, source)
			VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?)`,
			db.FormatTime(l.clock.Now()), e.ActorKind, actorID, e.ActorName, e.Action, e.Object, string(detail), e.Source)
		return err
	})
	if err != nil {
		return fmt.Errorf("audit: record %s: %w", e.Action, err)
	}
	return nil
}

// Filter selects entries; zero fields do not filter.
type Filter struct {
	Since  time.Time
	Actor  string
	Action string
	// View is one of the screen's views (spec 079): "people", "epiak" or "sign_ins"; empty is all.
	View string
	// Search matches the actor, the action, the object or the detail, ignoring case; an entry whose
	// action is in SearchActions (the actions whose words, in the reader's language, match) matches too.
	Search        string
	SearchActions []string
	Limit         int // default 100, at most 1000
}

// Views of the log (spec 079). A sign-in is its own view; a person is a user, a token, or someone
// who acted from a chat (an acknowledgement from Telegram is recorded by Epiak in their name).
const (
	signInSQL = `action IN ('login', 'login.failed', 'logout')`
	personSQL = `(actor_kind <> 'system' OR actor_name LIKE '% (Telegram)')`
)

// ErrView is returned for a view that does not exist.
var ErrView = errors.New("audit: unknown view")

// viewSQL is the condition of a view; an unknown view is an error, not everything.
func viewSQL(view string) (string, error) {
	switch view {
	case "":
		return "1", nil
	case "people":
		return "NOT " + signInSQL + " AND " + personSQL, nil
	case "epiak":
		return "NOT " + signInSQL + " AND NOT " + personSQL, nil
	case "sign_ins":
		return signInSQL, nil
	}
	return "", ErrView
}

// where is the condition and arguments shared by List and Count: the period and the search.
func (f Filter) where() (string, []any) {
	since := ""
	if !f.Since.IsZero() {
		since = db.FormatTime(f.Since)
	}
	cond := `(? = '' OR at >= ?) AND (? = '' OR actor_name = ?) AND (? = '' OR action = ?)`
	args := []any{since, since, f.Actor, f.Actor, f.Action, f.Action}
	if q := strings.TrimSpace(f.Search); q != "" {
		// "!" escapes the LIKE wildcards, so a typed % or _ is that character.
		like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(q)) + "%"
		or := `lower(actor_name) LIKE ? ESCAPE '!' OR lower(action) LIKE ? ESCAPE '!' OR lower(COALESCE(object, '')) LIKE ? ESCAPE '!' OR lower(detail) LIKE ? ESCAPE '!'`
		args = append(args, like, like, like, like)
		if len(f.SearchActions) > 0 {
			or += ` OR action IN (` + strings.TrimSuffix(strings.Repeat("?, ", len(f.SearchActions)), ", ") + `)`
			for _, a := range f.SearchActions {
				args = append(args, a)
			}
		}
		cond += " AND (" + or + ")"
	}
	return cond, args
}

// List returns entries matching f, newest first.
func (l *Log) List(ctx context.Context, f Filter) ([]Entry, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 1000)
	view, err := viewSQL(f.View)
	if err != nil {
		return nil, err
	}
	cond, args := f.where()
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id, at, actor_kind, COALESCE(actor_id, 0), actor_name, action,
		COALESCE(object, ''), detail, source FROM audit_log
		WHERE `+cond+` AND `+view+`
		ORDER BY at DESC, id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("audit: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Entry
	for rows.Next() {
		var e Entry
		var at, detail string
		if err := rows.Scan(&e.ID, &at, &e.ActorKind, &e.ActorID, &e.ActorName, &e.Action, &e.Object, &detail, &e.Source); err != nil {
			return nil, fmt.Errorf("audit: list: %w", err)
		}
		if e.At, err = db.ParseTime(at); err != nil {
			return nil, fmt.Errorf("audit: list: %w", err)
		}
		if err := json.Unmarshal([]byte(detail), &e.Detail); err != nil {
			return nil, fmt.Errorf("audit: list: %w", err)
		}
		if len(e.Detail) == 0 {
			e.Detail = nil
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Counts is how many entries each view holds (spec 079); Failed is the failed sign-ins.
type Counts struct {
	People  int `json:"people"`
	Epiak   int `json:"epiak"`
	SignIns int `json:"sign_ins"`
	Failed  int `json:"failed_sign_ins"`
	All     int `json:"all"`
}

// Count counts the entries matching f in every view; f.View and f.Limit are ignored.
func (l *Log) Count(ctx context.Context, f Filter) (Counts, error) {
	f.View = ""
	cond, args := f.where()
	people, _ := viewSQL("people")
	epiak, _ := viewSQL("epiak")
	var c Counts
	err := l.db.Read().QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN `+people+` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN `+epiak+` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN `+signInSQL+` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN action = 'login.failed' THEN 1 ELSE 0 END), 0),
		COUNT(*)
		FROM audit_log WHERE `+cond, args...).Scan(&c.People, &c.Epiak, &c.SignIns, &c.Failed, &c.All)
	if err != nil {
		return Counts{}, fmt.Errorf("audit: count: %w", err)
	}
	return c, nil
}

// Prune deletes entries recorded before the retention window, and reports how many it deleted.
func (l *Log) Prune(ctx context.Context, retention time.Duration) (int64, error) {
	cutoff := db.FormatTime(l.clock.Now().Add(-retention))
	var n int64
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, cutoff)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("audit: prune: %w", err)
	}
	return n, nil
}

// RunPruner prunes at once, then once a day until ctx ends: a server restarted more often than
// daily prunes too (#666). retention is read at each run, so a changed setting applies from the
// next run.
func (l *Log) RunPruner(ctx context.Context, retention func(context.Context) (time.Duration, error), onErr func(error)) {
	t := l.clock.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		r, err := retention(ctx)
		if err == nil {
			_, err = l.Prune(ctx, r)
		}
		if err != nil && ctx.Err() == nil {
			onErr(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}
