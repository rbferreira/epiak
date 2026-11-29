// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package views keeps each user's saved views (spec 047): a name for the search text and label
// that the object list and Insights filter by. A view is a definition, not data, and belongs to
// its user alone, as pinned charts do (spec 004).
package views

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Limit is how many views one user may keep.
const Limit = 20

// Errors.
var (
	ErrNotFound        = errors.New("views: not found")
	ErrTooMany         = errors.New("views: too many views")
	ErrNameTaken       = errors.New("views: name taken")
	ErrVersionConflict = errors.New("views: changed meanwhile")
)

// InvalidError names the field of a refused view.
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "views: invalid " + e.Field }

// View is a saved filter.
type View struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Search    string    `json:"search,omitempty"`
	Label     string    `json:"label,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Version   int64     `json:"version"`
}

// Check refuses a view whose fields do not follow the rules of spec 047 (FR-001). It returns the
// view with its name trimmed.
func Check(v View) (View, error) {
	v.Name = strings.TrimSpace(v.Name)
	v.Search = strings.TrimSpace(v.Search)
	v.Label = strings.TrimSpace(v.Label)
	switch {
	case v.Name == "" || len([]rune(v.Name)) > 60:
		return v, &InvalidError{"name"}
	case len(v.Search) > 200:
		return v, &InvalidError{"search"}
	case len(v.Label) > 200:
		return v, &InvalidError{"label"}
	case v.Label != "" && !validLabel(v.Label):
		return v, &InvalidError{"label"}
	case v.Search == "" && v.Label == "":
		return v, &InvalidError{"search"}
	}
	return v, nil
}

// validLabel reports whether s is key=value with a non-empty key.
func validLabel(s string) bool {
	key, _, ok := strings.Cut(s, "=")
	return ok && key != ""
}

// Store reads and writes saved views.
type Store struct {
	db    *db.DB
	clock clock.Clock
}

// New returns a Store.
func New(d *db.DB, clk clock.Clock) *Store {
	return &Store{db: d, clock: clk}
}

const columns = `id, name, search, label, created_at, version`

func scan(row interface{ Scan(...any) error }) (View, error) {
	var v View
	var created string
	if err := row.Scan(&v.ID, &v.Name, &v.Search, &v.Label, &created, &v.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return v, ErrNotFound
		}
		return v, err
	}
	v.CreatedAt, _ = db.ParseTime(created)
	return v, nil
}

// List returns user's views in creation order.
func (s *Store) List(ctx context.Context, user int64) ([]View, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM saved_views WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		return nil, fmt.Errorf("views: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []View{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// nameUsed reports whether user already has a view called name, other than view except.
func nameUsed(ctx context.Context, tx *sql.Tx, user int64, name string, except int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_views WHERE user_id = ? AND name = ? AND id <> ?`, user, name, except).Scan(&n)
	return n > 0, err
}

// Create saves v for user, last in the list.
func (s *Store) Create(ctx context.Context, user int64, in View) (View, error) {
	v, err := Check(in)
	if err != nil {
		return View{}, err
	}
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM saved_views WHERE user_id = ?`, user).Scan(&n); err != nil {
			return err
		}
		if n >= Limit {
			return ErrTooMany
		}
		taken, err := nameUsed(ctx, tx, user, v.Name, 0)
		if err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO saved_views (user_id, name, search, label, version, created_at)
			VALUES (?, ?, ?, ?, 1, ?)`, user, v.Name, v.Search, v.Label, db.FormatTime(s.clock.Now()))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, user, id)
}

// Get returns one of user's views; another user's view is not found.
func (s *Store) Get(ctx context.Context, user, id int64) (View, error) {
	return scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM saved_views WHERE id = ? AND user_id = ?`, id, user))
}

// Rename changes a view's name, if it is still at version. Its filter does not change.
func (s *Store) Rename(ctx context.Context, user, id, version int64, name string) (View, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		return View{}, &InvalidError{"name"}
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		v, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM saved_views WHERE id = ? AND user_id = ?`, id, user))
		if err != nil {
			return err
		}
		if v.Version != version {
			return ErrVersionConflict
		}
		taken, err := nameUsed(ctx, tx, user, name, id)
		if err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		_, err = tx.ExecContext(ctx, `UPDATE saved_views SET name = ?, version = version + 1 WHERE id = ?`, name, id)
		return err
	})
	if err != nil {
		return View{}, err
	}
	return s.Get(ctx, user, id)
}

// Delete removes a view, if it is still at version. Nothing it matched is touched.
func (s *Store) Delete(ctx context.Context, user, id, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		v, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM saved_views WHERE id = ? AND user_id = ?`, id, user))
		if err != nil {
			return err
		}
		if v.Version != version {
			return ErrVersionConflict
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM saved_views WHERE id = ?`, id)
		return err
	})
}
