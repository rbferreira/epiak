// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package statuspages holds the public status pages (spec 055): an administrator publishes a page
// of chosen objects, each under a display name, and shares its secret link. The link's secret is
// stored only as a hash; revoking or rotating it ends the old link on the next request. The package
// builds the page's public answer too, and limits who may ask for it.
package statuspages

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Limits (spec 055, FR-003).
const (
	MaxPages   = 20
	MaxEntries = 30
	maxName    = 100
	maxDisplay = 60
)

// Entry kinds.
const (
	KindHost  = "host"
	KindCheck = "check"
	KindLabel = "label"
)

// Errors.
var (
	ErrNotFound = errors.New("statuspages: not found")
	ErrNameUsed = errors.New("statuspages: name taken")
	ErrBadName  = errors.New("statuspages: bad name")
	ErrOpenUsed = errors.New("statuspages: another page is open")
	ErrFull     = errors.New("statuspages: too many pages")
)

// EntryError names the entry (by position) and what is wrong with it.
type EntryError struct {
	Index int
	Field string
}

func (e *EntryError) Error() string {
	return fmt.Sprintf("statuspages: entry %d: %s", e.Index, e.Field)
}

// Entry is one row of a page: what it shows and under what name.
type Entry struct {
	Kind        string `json:"kind"`
	Ref         string `json:"ref"`
	DisplayName string `json:"display_name"`
}

// Page is a status page as the API shows it to administrators. The secret is not part of it.
type Page struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Open      bool       `json:"open"`
	Linked    bool       `json:"linked"` // a link works: false when revoked, or imported and not linked yet
	Entries   []Entry    `json:"entries"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	RevokedAt *time.Time `json:"revoked_at"`
}

// Input is what an administrator sets on a page.
type Input struct {
	Name    string
	Open    bool
	Entries []Entry
}

// Store reads and writes status pages.
type Store struct {
	db    *db.DB
	clock clock.Clock
}

// New returns a Store.
func New(d *db.DB, clk clock.Clock) *Store { return &Store{db: d, clock: clk} }

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("statuspages: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Clean trims and checks an input; a page needs a name and 1 to MaxEntries entries, each with a
// kind, a reference and a display name.
func Clean(in Input) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > maxName {
		return in, ErrBadName
	}
	if len(in.Entries) == 0 || len(in.Entries) > MaxEntries {
		return in, &EntryError{Index: -1, Field: "entries"}
	}
	out := make([]Entry, len(in.Entries))
	for i, e := range in.Entries {
		e.Ref, e.DisplayName = strings.TrimSpace(e.Ref), strings.TrimSpace(e.DisplayName)
		switch e.Kind {
		case KindHost:
		case KindCheck:
			if id, err := strconv.ParseInt(e.Ref, 10, 64); err != nil || id <= 0 {
				return in, &EntryError{Index: i, Field: "ref"}
			}
		case KindLabel:
			if k, v, ok := strings.Cut(e.Ref, "="); !ok || k == "" || v == "" {
				return in, &EntryError{Index: i, Field: "ref"}
			}
		default:
			return in, &EntryError{Index: i, Field: "kind"}
		}
		if e.Ref == "" {
			return in, &EntryError{Index: i, Field: "ref"}
		}
		if e.DisplayName == "" || len([]rune(e.DisplayName)) > maxDisplay {
			return in, &EntryError{Index: i, Field: "display_name"}
		}
		out[i] = e
	}
	in.Entries = out
	return in, nil
}

func (s *Store) checkRules(ctx context.Context, tx *sql.Tx, in Input, except int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_pages WHERE name = ? AND revoked_at IS NULL AND id != ?`, in.Name, except).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrNameUsed
	}
	if in.Open {
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_pages WHERE open = 1 AND revoked_at IS NULL AND id != ?`, except).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrOpenUsed
		}
	}
	return nil
}

func putEntries(ctx context.Context, tx *sql.Tx, id int64, es []Entry) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM status_page_entries WHERE page_id = ?`, id); err != nil {
		return err
	}
	for i, e := range es {
		if _, err := tx.ExecContext(ctx, `INSERT INTO status_page_entries (page_id, kind, ref, display_name, position) VALUES (?, ?, ?, ?, ?)`,
			id, e.Kind, e.Ref, e.DisplayName, i); err != nil {
			return err
		}
	}
	return nil
}

// Create publishes a page and returns it with its link's secret, shown once. With link false the
// page is made without a link (a configuration import): the administrator issues one with Rotate.
func (s *Store) Create(ctx context.Context, in Input, by string, link bool) (Page, string, error) {
	var id int64
	var secret string
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, secret, err = s.CreateTx(ctx, tx, in, by, link)
		return err
	})
	if err != nil {
		return Page{}, "", err
	}
	p, err := s.Get(ctx, id)
	return p, secret, err
}

// CreateTx is Create inside a transaction, answering the new page's id and the secret.
func (s *Store) CreateTx(ctx context.Context, tx *sql.Tx, in Input, by string, link bool) (int64, string, error) {
	in, err := Clean(in)
	if err != nil {
		return 0, "", err
	}
	var secret string
	var slug any
	if link {
		if secret, err = newSecret(); err != nil {
			return 0, "", err
		}
		slug = hash(secret)
	}
	now := db.FormatTime(s.clock.Now())
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM status_pages WHERE revoked_at IS NULL`).Scan(&n); err != nil {
		return 0, "", err
	}
	if n >= MaxPages {
		return 0, "", ErrFull
	}
	if err := s.checkRules(ctx, tx, in, 0); err != nil {
		return 0, "", err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO status_pages (name, slug_hash, open, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		in.Name, slug, in.Open, by, now, now)
	if err != nil {
		return 0, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	return id, secret, putEntries(ctx, tx, id, in.Entries)
}

// Update changes a live page's name, open switch and entries; its link is not touched.
func (s *Store) Update(ctx context.Context, id int64, in Input) (Page, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateTx(ctx, tx, id, in) }); err != nil {
		return Page{}, err
	}
	return s.Get(ctx, id)
}

// UpdateTx is Update inside a transaction.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, id int64, in Input) error {
	in, err := Clean(in)
	if err != nil {
		return err
	}
	// An open page leaves its place before another takes it, in one transaction.
	if err := s.checkRules(ctx, tx, in, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE status_pages SET name = ?, open = ?, updated_at = ? WHERE id = ? AND revoked_at IS NULL`,
		in.Name, in.Open, db.FormatTime(s.clock.Now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return putEntries(ctx, tx, id, in.Entries)
}

// Rotate gives a live page a new link and returns its secret, shown once; the old link stops
// working in the same transaction.
func (s *Store) Rotate(ctx context.Context, id int64) (Page, string, error) {
	secret, err := newSecret()
	if err != nil {
		return Page{}, "", err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE status_pages SET slug_hash = ?, updated_at = ? WHERE id = ? AND revoked_at IS NULL`,
			hash(secret), db.FormatTime(s.clock.Now()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Page{}, "", err
	}
	p, err := s.Get(ctx, id)
	return p, secret, err
}

// Revoke ends a page at once: its link and its open switch stop working.
func (s *Store) Revoke(ctx context.Context, id int64) (Page, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.RevokeTx(ctx, tx, id) }); err != nil {
		return Page{}, err
	}
	return s.Get(ctx, id)
}

// RevokeTx is Revoke inside a transaction.
func (s *Store) RevokeTx(ctx context.Context, tx *sql.Tx, id int64) error {
	now := db.FormatTime(s.clock.Now())
	res, err := tx.ExecContext(ctx, `UPDATE status_pages SET revoked_at = ?, updated_at = ?, slug_hash = NULL, open = 0 WHERE id = ? AND revoked_at IS NULL`, now, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// Prune deletes pages revoked more than 90 days ago.
func (s *Store) Prune(ctx context.Context) error {
	cut := db.FormatTime(s.clock.Now().Add(-90 * 24 * time.Hour))
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM status_pages WHERE revoked_at IS NOT NULL AND revoked_at < ?`, cut)
		return err
	})
}

const columns = `id, name, slug_hash IS NOT NULL, open, created_by, created_at, updated_at, revoked_at`

func scan(row interface{ Scan(...any) error }) (Page, error) {
	var p Page
	var created, updated string
	var revoked sql.NullString
	if err := row.Scan(&p.ID, &p.Name, &p.Linked, &p.Open, &p.CreatedBy, &created, &updated, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	p.CreatedAt, _ = db.ParseTime(created)
	p.UpdatedAt, _ = db.ParseTime(updated)
	if revoked.Valid {
		t, _ := db.ParseTime(revoked.String)
		p.RevokedAt = &t
	}
	p.Entries = []Entry{}
	return p, nil
}

func (s *Store) entries(ctx context.Context, p *Page) error {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT kind, ref, display_name FROM status_page_entries WHERE page_id = ? ORDER BY position, id`, p.ID)
	if err != nil {
		return fmt.Errorf("statuspages: entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.Kind, &e.Ref, &e.DisplayName); err != nil {
			return err
		}
		p.Entries = append(p.Entries, e)
	}
	return rows.Err()
}

// Get returns one page.
func (s *Store) Get(ctx context.Context, id int64) (Page, error) {
	p, err := scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM status_pages WHERE id = ?`, id))
	if err != nil {
		return p, err
	}
	return p, s.entries(ctx, &p)
}

// List returns every page, newest first.
func (s *Store) List(ctx context.Context) ([]Page, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM status_pages ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("statuspages: list: %w", err)
	}
	out := []Page{}
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for i := range out {
		if err := s.entries(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// BySecret finds the live page a link's secret belongs to: an unknown, malformed or revoked
// secret is one answer, ErrNotFound.
func (s *Store) BySecret(ctx context.Context, secret string) (Page, error) {
	if secret == "" || len(secret) > 128 {
		return Page{}, ErrNotFound
	}
	return s.one(ctx, `slug_hash = ? AND revoked_at IS NULL`, hash(secret))
}

// Open finds the page served without a secret, when an administrator chose one.
func (s *Store) Open(ctx context.Context) (Page, error) {
	return s.one(ctx, `open = 1 AND revoked_at IS NULL`)
}

func (s *Store) one(ctx context.Context, where string, args ...any) (Page, error) {
	p, err := scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM status_pages WHERE `+where, args...))
	if err != nil {
		return p, err
	}
	return p, s.entries(ctx, &p)
}
