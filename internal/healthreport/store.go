// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// ErrNotFound means there is no such page.
var ErrNotFound = errors.New("healthreport: no such report")

// Page is one kept report or check-up.
type Page struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	From         time.Time `json:"from"`
	To           time.Time `json:"to"`
	CreatedAt    time.Time `json:"created_at"`
	Manual       bool      `json:"manual"`
	SentTo       string    `json:"sent_to"`                 // the channel it was queued to; "" for a page only
	Summary      string    `json:"summary" i18n:"external"` // the model's text, "" when there is none
	SummaryModel string    `json:"summary_model,omitempty"`
	Content      Content   `json:"content"`
}

// Item is a page in the list: enough to choose one.
type Item struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	CreatedAt  time.Time `json:"created_at"`
	Manual     bool      `json:"manual"`
	SentTo     string    `json:"sent_to"`
	HasSummary bool      `json:"has_summary"`
	Opened     int       `json:"opened"`           // a report: incidents opened in the period
	Attention  int       `json:"attention"`        // the check-up's items, in a report or on its own
	Failed     bool      `json:"failed,omitempty"` // the page only says it could not be made
}

// Save keeps a page and returns its number.
func (s *Store) Save(ctx context.Context, c Content, manual bool) (int64, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO health_reports (kind, period_from, period_to, created_at, manual, content)
			VALUES (?, ?, ?, ?, ?, ?)`, c.Kind, db.FormatTime(c.From), db.FormatTime(c.To), db.FormatTime(s.Clock.Now()), manual, string(raw))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("healthreport: save: %w", err)
	}
	return id, nil
}

// SetSummary adds the model's text to a page.
func (s *Store) SetSummary(ctx context.Context, id int64, text, model string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE health_reports SET summary = ?, summary_model = ? WHERE id = ?`, text, model, id)
		return err
	})
}

// SetSentTo notes which channel the message was queued to.
func (s *Store) SetSentTo(ctx context.Context, id int64, channel string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE health_reports SET sent_to = ? WHERE id = ?`, channel, id)
		return err
	})
}

const pageColumns = `id, kind, period_from, period_to, created_at, manual, content, summary, summary_model, sent_to`

func scanPage(row interface{ Scan(...any) error }) (Page, error) {
	var p Page
	var from, to, created, content string
	if err := row.Scan(&p.ID, &p.Kind, &from, &to, &created, &p.Manual, &content, &p.Summary, &p.SummaryModel, &p.SentTo); err != nil {
		return p, err
	}
	var err error
	if p.From, err = db.ParseTime(from); err != nil {
		return p, err
	}
	if p.To, err = db.ParseTime(to); err != nil {
		return p, err
	}
	if p.CreatedAt, err = db.ParseTime(created); err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(content), &p.Content); err != nil {
		return p, fmt.Errorf("healthreport: page %d: %w", p.ID, err)
	}
	return p, nil
}

// Page returns one page.
func (s *Store) Page(ctx context.Context, id int64) (Page, error) {
	p, err := scanPage(s.DB.Read().QueryRowContext(ctx, `SELECT `+pageColumns+` FROM health_reports WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, ErrNotFound
	}
	return p, err
}

// unsent is the scheduled page of kind built for slot whose message was never queued, false when
// there is none (#387).
func (s *Store) unsent(ctx context.Context, kind string, slot time.Time) (Page, bool, error) {
	p, err := scanPage(s.DB.Read().QueryRowContext(ctx, `SELECT `+pageColumns+` FROM health_reports
		WHERE kind = ? AND period_to = ? AND manual = 0 AND sent_to = '' ORDER BY id DESC LIMIT 1`, kind, db.FormatTime(slot)))
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, false, nil
	}
	return p, err == nil, err
}

// Latest is the most recent report (of the kind, or of any when kind is ""), false when there is none.
func (s *Store) Latest(ctx context.Context, kind string) (Page, bool, error) {
	q := `SELECT ` + pageColumns + ` FROM health_reports`
	var args []any
	if kind != "" {
		q += ` WHERE kind = ?`
		args = append(args, kind)
	}
	p, err := scanPage(s.DB.Read().QueryRowContext(ctx, q+` ORDER BY id DESC LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, false, nil
	}
	return p, err == nil, err
}

// List returns the pages, newest first, of a kind or of both.
func (s *Store) List(ctx context.Context, kind string, limit int) ([]Item, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT ` + pageColumns + ` FROM health_reports`
	var args []any
	if kind != "" {
		q += ` WHERE kind = ?`
		args = append(args, kind)
	}
	rows, err := s.DB.Read().QueryContext(ctx, q+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("healthreport: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Item{}
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		it := Item{ID: p.ID, Kind: p.Kind, From: p.From, To: p.To, CreatedAt: p.CreatedAt, Manual: p.Manual, SentTo: p.SentTo, HasSummary: p.Summary != "", Failed: p.Content.Failed}
		if p.Content.Report != nil {
			it.Opened = p.Content.Report.Opened
		}
		if k := p.Content.Checkup; k != nil {
			it.Attention = len(k.Certificates) + len(k.Disks) + len(k.Backups) + len(k.Disabled) + len(k.Maintenance) + len(k.Agents)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Prune removes the pages created before t and returns how many.
func (s *Store) Prune(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM health_reports WHERE created_at < ?`, db.FormatTime(before))
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return n, err
}
