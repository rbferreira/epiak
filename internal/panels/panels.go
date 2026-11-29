// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package panels holds panel accesses (spec 004, research R11): a named, read-only access for one
// device that shows the overview, such as a TV on a wall. An administrator creates one and gets a
// link with a one-time code; the device that opens it first gets a panel session that does not
// expire until the access is revoked. Codes and tokens are stored only as hashes.
package panels

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// CodeLifetime is how long a panel's link works, once (FR-018).
const CodeLifetime = 10 * time.Minute

// seenEvery is how often a panel's last contact is written: a panel polls and streams all day.
const seenEvery = time.Minute

// Errors.
var (
	ErrNotFound = errors.New("panels: not found")
	ErrRefused  = errors.New("panels: code refused") // unknown, used, expired or revoked: one answer
	ErrNameUsed = errors.New("panels: name taken")
	ErrBadName  = errors.New("panels: bad name")
	ErrContent  = errors.New("panels: bad content")
	ErrFull     = errors.New("panels: board is full")
	ErrOrder    = errors.New("panels: order must name every chart of the board once")
)

// What a panel shows (spec 024): the overview, a board of charts, or the overview's verdict and
// incidents above a board.
const (
	ContentOverview     = "overview"
	ContentCharts       = "charts"
	ContentChartsAlerts = "charts_alerts"
	BoardLimit          = 24 // charts on one panel's board
	defaultContent      = ContentOverview
)

// Contents lists the values a panel's content takes.
var Contents = []string{ContentOverview, ContentCharts, ContentChartsAlerts}

// ShowsOverview reports whether a panel with this content may read the overview.
func ShowsOverview(content string) bool { return content != ContentCharts }

// ShowsCharts reports whether a panel with this content has a board to read.
func ShowsCharts(content string) bool { return content != ContentOverview }

// Panel is a panel access as the API shows it.
type Panel struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Content    string     `json:"content"`
	State      string     `json:"state"` // waiting, expired, claimed, revoked
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ClaimedAt  *time.Time `json:"claimed_at"`
	LastSeenAt *time.Time `json:"last_seen_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	expires    time.Time
}

// Store reads and writes panel accesses.
type Store struct {
	db    *db.DB
	clock clock.Clock

	mu   sync.Mutex
	seen map[int64]time.Time // last contact written, per panel
}

// New returns a Store.
func New(d *db.DB, clk clock.Clock) *Store {
	return &Store{db: d, clock: clk, seen: map[int64]time.Time{}}
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func secret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("panels: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Create makes a panel access named name, showing content ("" is the overview), and returns it
// with its one-time code.
func (s *Store) Create(ctx context.Context, name, by, content string) (Panel, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		return Panel{}, "", ErrBadName
	}
	if content == "" {
		content = defaultContent
	}
	if !slices.Contains(Contents, content) {
		return Panel{}, "", ErrContent
	}
	code, err := secret()
	if err != nil {
		return Panel{}, "", err
	}
	now := s.clock.Now()
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM panels WHERE name = ? AND revoked_at IS NULL`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNameUsed
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO panels (name, content, created_by, created_at, code_hash, code_expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`, name, content, by, db.FormatTime(now), hash(code), db.FormatTime(now.Add(CodeLifetime)))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Panel{}, "", err
	}
	p, err := s.Get(ctx, id)
	return p, code, err
}

const columns = `id, name, content, created_by, created_at, code_expires_at, claimed_at, last_seen_at, revoked_at`

func (s *Store) scan(row interface{ Scan(...any) error }) (Panel, error) {
	var p Panel
	var created, expires string
	var claimed, seen, revoked sql.NullString
	if err := row.Scan(&p.ID, &p.Name, &p.Content, &p.CreatedBy, &created, &expires, &claimed, &seen, &revoked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, ErrNotFound
		}
		return p, err
	}
	p.CreatedAt, _ = db.ParseTime(created)
	p.expires, _ = db.ParseTime(expires)
	opt := func(v sql.NullString) *time.Time {
		if !v.Valid {
			return nil
		}
		t, _ := db.ParseTime(v.String)
		return &t
	}
	p.ClaimedAt, p.LastSeenAt, p.RevokedAt = opt(claimed), opt(seen), opt(revoked)
	switch {
	case p.RevokedAt != nil:
		p.State = "revoked"
	case p.ClaimedAt != nil:
		p.State = "claimed"
	case !s.clock.Now().Before(p.expires):
		p.State = "expired"
	default:
		p.State = "waiting"
	}
	return p, nil
}

// Get returns one panel access.
func (s *Store) Get(ctx context.Context, id int64) (Panel, error) {
	return s.scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM panels WHERE id = ?`, id))
}

// List returns the panel accesses, newest first; revoked ones stay listed until they are pruned.
func (s *Store) List(ctx context.Context) ([]Panel, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM panels ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("panels: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Panel{}
	for rows.Next() {
		p, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Claim exchanges a one-time code for a panel session token. Of two claims of one code, only one
// succeeds: the code is cleared in the same transaction that sets the token.
func (s *Store) Claim(ctx context.Context, code string) (Panel, string, error) {
	token, err := secret()
	if err != nil {
		return Panel{}, "", err
	}
	now := s.clock.Now()
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE panels SET code_hash = NULL, token_hash = ?, claimed_at = ?, last_seen_at = ?
			WHERE code_hash = ? AND claimed_at IS NULL AND revoked_at IS NULL AND code_expires_at > ?`,
			hash(token), db.FormatTime(now), db.FormatTime(now), hash(code), db.FormatTime(now))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrRefused
		}
		return tx.QueryRowContext(ctx, `SELECT id FROM panels WHERE token_hash = ?`, hash(token)).Scan(&id)
	})
	if err != nil {
		return Panel{}, "", err
	}
	p, err := s.Get(ctx, id)
	return p, token, err
}

// Session finds the panel of a session token, refusing a revoked one, and notes the contact.
func (s *Store) Session(ctx context.Context, token string) (Panel, error) {
	p, err := s.scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM panels
		WHERE token_hash = ? AND revoked_at IS NULL`, hash(token)))
	if err != nil {
		return Panel{}, err
	}
	now := s.clock.Now()
	s.mu.Lock()
	due := now.Sub(s.seen[p.ID]) >= seenEvery
	if due {
		s.seen[p.ID] = now
	}
	s.mu.Unlock()
	if due {
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE panels SET last_seen_at = ? WHERE id = ?`, db.FormatTime(now), p.ID)
			return err
		})
		if err != nil {
			return Panel{}, err
		}
		p.LastSeenAt = &now
	}
	return p, nil
}

// Revoke ends a panel access at once: its token stops working.
func (s *Store) Revoke(ctx context.Context, id int64) (Panel, error) {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE panels SET revoked_at = ?, code_hash = NULL, token_hash = NULL
			WHERE id = ? AND revoked_at IS NULL`, db.FormatTime(s.clock.Now()), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Panel{}, err
	}
	return s.Get(ctx, id)
}

// Prune deletes panel accesses revoked more than 90 days ago (data-model.md).
func (s *Store) Prune(ctx context.Context) error {
	cut := db.FormatTime(s.clock.Now().Add(-90 * 24 * time.Hour))
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM panels WHERE revoked_at IS NOT NULL AND revoked_at < ?`, cut)
		return err
	})
}

// SetContent changes what a panel shows; its board is not touched.
func (s *Store) SetContent(ctx context.Context, id int64, content string) (Panel, error) {
	if !slices.Contains(Contents, content) {
		return Panel{}, ErrContent
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE panels SET content = ? WHERE id = ? AND revoked_at IS NULL`, content, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Panel{}, err
	}
	return s.Get(ctx, id)
}

const chartColumns = `id, title, kind, IFNULL(host, ''), IFNULL(chart, ''), IFNULL(expr, ''), IFNULL(unit, ''), period, position, created_at`

// Charts returns a panel's board in order.
func (s *Store) Charts(ctx context.Context, id int64) ([]charts.Chart, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+chartColumns+` FROM panel_charts WHERE panel_id = ? ORDER BY position, id`, id)
	if err != nil {
		return nil, fmt.Errorf("panels: board: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []charts.Chart{}
	for rows.Next() {
		var c charts.Chart
		var created string
		if err := rows.Scan(&c.ID, &c.Title, &c.Kind, &c.Host, &c.ChartID, &c.Expr, &c.Unit, &c.Period, &c.Position, &created); err != nil {
			return nil, err
		}
		c.CreatedAt, _ = db.ParseTime(created)
		out = append(out, c)
	}
	return out, rows.Err()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// AddCharts puts cs, already validated, at the end of a live panel's board, all or none.
func (s *Store) AddCharts(ctx context.Context, id int64, cs []charts.Chart) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		var live int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM panels WHERE id = ? AND revoked_at IS NULL`, id).Scan(&live); err != nil {
			return err
		}
		if live != 1 {
			return ErrNotFound
		}
		var n, last int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), IFNULL(MAX(position), -1) FROM panel_charts WHERE panel_id = ?`, id).Scan(&n, &last); err != nil {
			return err
		}
		if n+len(cs) > BoardLimit {
			return ErrFull
		}
		now := db.FormatTime(s.clock.Now())
		for i, c := range cs {
			_, err := tx.ExecContext(ctx, `INSERT INTO panel_charts (panel_id, title, kind, host, chart, expr, unit, period, position, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, strings.TrimSpace(c.Title), c.Kind, nullable(c.Host), nullable(c.ChartID),
				nullable(c.Expr), nullable(c.Unit), c.Period, last+1+i, now)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveChart takes one chart off a panel's board.
func (s *Store) RemoveChart(ctx context.Context, panel, chart int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM panel_charts WHERE id = ? AND panel_id = ?`, chart, panel)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// ReorderCharts sets the order of a live panel's whole board at once: ids must be exactly its
// charts (spec 028).
func (s *Store) ReorderCharts(ctx context.Context, id int64, ids []int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		var live int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM panels WHERE id = ? AND revoked_at IS NULL`, id).Scan(&live); err != nil {
			return err
		}
		if live != 1 {
			return ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM panel_charts WHERE panel_id = ?`, id)
		if err != nil {
			return err
		}
		var have []int64
		for rows.Next() {
			var c int64
			if err := rows.Scan(&c); err != nil {
				_ = rows.Close()
				return err
			}
			have = append(have, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		want := slices.Clone(ids)
		slices.Sort(want)
		slices.Sort(have)
		if !slices.Equal(want, have) {
			return ErrOrder
		}
		for pos, c := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE panel_charts SET position = ? WHERE id = ? AND panel_id = ?`, pos, c, id); err != nil {
				return err
			}
		}
		return nil
	})
}
