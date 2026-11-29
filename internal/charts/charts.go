// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package charts keeps each user's pinned charts, the "My charts" page of ADR-0009 (spec 004,
// research R9). A pinned chart is a definition, not data: a host chart by its id, or a PromQL
// expression, with a period and a position.
package charts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Limit is how many charts one user may pin.
const Limit = 50

// Errors.
var (
	ErrNotFound        = errors.New("charts: not found")
	ErrTooMany         = errors.New("charts: too many charts")
	ErrVersionConflict = errors.New("charts: changed meanwhile")
)

// InvalidError names the field of a refused chart.
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "charts: invalid " + e.Field }

// Values the fields accept (data-model.md).
var (
	Kinds   = []string{"host", "query"}
	Units   = []string{"none", "ratio", "percent", "bytes", "bytes_per_second", "seconds"}
	Periods = []string{"1h", "6h", "24h", "7d", "30d", "1y", "5y"}
)

// chartID is the form of a package chart's id (internal/packages).
var chartID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// Chart is a pinned chart.
type Chart struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	Host      string    `json:"host,omitempty"`
	ChartID   string    `json:"chart,omitempty"`
	Expr      string    `json:"expr,omitempty"`
	Unit      string    `json:"unit,omitempty"`
	Period    string    `json:"period"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	Version   int64     `json:"version"`
}

// Store reads and writes pinned charts.
type Store struct {
	db       *db.DB
	clock    clock.Clock
	validate func(expr string) error // PromQL syntax; the query engine's
}

// New returns a Store; validate checks a PromQL expression's syntax.
func New(d *db.DB, clk clock.Clock, validate func(string) error) *Store {
	return &Store{db: d, clock: clk, validate: validate}
}

func (s *Store) check(c Chart) error { return Check(c, s.validate) }

// Check refuses a chart this store would refuse, for a panel's board (spec 024).
func (s *Store) Check(c Chart) error { return s.check(c) }

// Check refuses a chart whose fields do not agree with its kind; validate checks a PromQL
// expression's syntax. Panel boards (spec 024) use it too.
func Check(c Chart, validate func(string) error) error {
	c.Title = strings.TrimSpace(c.Title)
	switch {
	case c.Title == "" || len([]rune(c.Title)) > 100:
		return &InvalidError{"title"}
	case !slices.Contains(Periods, c.Period):
		return &InvalidError{"period"}
	case !slices.Contains(Kinds, c.Kind):
		return &InvalidError{"kind"}
	}
	if c.Kind == "host" {
		if c.Host == "" {
			return &InvalidError{"host"}
		}
		if !chartID.MatchString(c.ChartID) { // a chart of a monitoring package (spec 005)
			return &InvalidError{"chart"}
		}
		if c.Expr != "" || c.Unit != "" {
			return &InvalidError{"expr"}
		}
		return nil
	}
	if c.Host != "" || c.ChartID != "" {
		return &InvalidError{"host"}
	}
	if !slices.Contains(Units, c.Unit) {
		return &InvalidError{"unit"}
	}
	if c.Expr == "" || len(c.Expr) > 4000 || validate(c.Expr) != nil {
		return &InvalidError{"expr"}
	}
	return nil
}

const columns = `id, title, kind, IFNULL(host, ''), IFNULL(chart, ''), IFNULL(expr, ''), IFNULL(unit, ''), period, position, created_at, version`

func scan(row interface{ Scan(...any) error }) (Chart, error) {
	var c Chart
	var created string
	if err := row.Scan(&c.ID, &c.Title, &c.Kind, &c.Host, &c.ChartID, &c.Expr, &c.Unit, &c.Period, &c.Position, &created, &c.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	c.CreatedAt, _ = db.ParseTime(created)
	return c, nil
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// List returns user's charts in their order.
func (s *Store) List(ctx context.Context, user int64) ([]Chart, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM pinned_charts WHERE user_id = ? ORDER BY position, id`, user)
	if err != nil {
		return nil, fmt.Errorf("charts: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Chart{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one of user's charts; another user's chart is not found.
func (s *Store) Get(ctx context.Context, user, id int64) (Chart, error) {
	return scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM pinned_charts WHERE id = ? AND user_id = ?`, id, user))
}

// Create pins c for user, last on the page.
func (s *Store) Create(ctx context.Context, user int64, c Chart) (Chart, error) {
	c.Title = strings.TrimSpace(c.Title)
	if err := s.check(c); err != nil {
		return Chart{}, err
	}
	var id int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var n, last int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), IFNULL(MAX(position), -1) FROM pinned_charts WHERE user_id = ?`, user).Scan(&n, &last); err != nil {
			return err
		}
		if n >= Limit {
			return ErrTooMany
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO pinned_charts (user_id, title, kind, host, chart, expr, unit, period, position, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, user, c.Title, c.Kind, null(c.Host), null(c.ChartID), null(c.Expr), null(c.Unit),
			c.Period, last+1, db.FormatTime(s.clock.Now()))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Chart{}, err
	}
	return s.Get(ctx, user, id)
}

// Update changes a chart's title or period, if it is still at version.
func (s *Store) Update(ctx context.Context, user, id, version int64, title, period *string) (Chart, error) {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		c, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM pinned_charts WHERE id = ? AND user_id = ?`, id, user))
		if err != nil {
			return err
		}
		if c.Version != version {
			return ErrVersionConflict
		}
		if title != nil {
			c.Title = strings.TrimSpace(*title)
		}
		if period != nil {
			c.Period = *period
		}
		if err := s.check(c); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE pinned_charts SET title = ?, period = ?, version = version + 1 WHERE id = ?`, c.Title, c.Period, id)
		return err
	})
	if err != nil {
		return Chart{}, err
	}
	return s.Get(ctx, user, id)
}

// Delete unpins a chart, if it is still at version.
func (s *Store) Delete(ctx context.Context, user, id, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		c, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM pinned_charts WHERE id = ? AND user_id = ?`, id, user))
		if err != nil {
			return err
		}
		if c.Version != version {
			return ErrVersionConflict
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM pinned_charts WHERE id = ?`, id)
		return err
	})
}

// Reorder sets the order of all of user's charts at once: ids must be exactly their charts.
func (s *Store) Reorder(ctx context.Context, user int64, ids []int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM pinned_charts WHERE user_id = ?`, user)
		if err != nil {
			return err
		}
		var have []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			have = append(have, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		want := slices.Clone(ids)
		slices.Sort(want)
		slices.Sort(have)
		if !slices.Equal(want, have) {
			return &InvalidError{"ids"}
		}
		for pos, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE pinned_charts SET position = ? WHERE id = ?`, pos, id); err != nil {
				return err
			}
		}
		return nil
	})
}
