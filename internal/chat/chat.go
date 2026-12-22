// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package chat keeps the conversations with an agent plugin (spec 109, FR-002): one conversation
// per question and its entries in order, owned by the person who opened it. Nobody reads another
// person's conversation, an administrator included, and a conversation goes 30 days after its
// last entry. The loop that runs a step is elsewhere; this package only keeps what it is given.
package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Limits of the store (spec 109, FR-002). They are variables so a test can reach them without
// writing thousands of rows.
var (
	maxPerUser = 200       // conversations one person keeps; List returns them all
	maxEntries = 2000      // entries in one conversation
	listLimit  = 200       // conversations one List returns
	maxBody    = 256 << 10 // bytes of one entry's JSON
)

// titleLen is how many characters of the first question become the title.
const titleLen = 120

// Roles lists the values an entry's role takes.
var Roles = []string{"person", "agent", "tool", "command", "proposal", "note"}

// Errors.
var (
	ErrNotFound = errors.New("chat: not found") // absent or another person's: one answer
	ErrBadRole  = errors.New("chat: bad role")
	ErrTooLarge = errors.New("chat: entry too large")
	ErrFull     = errors.New("chat: conversation is full")
	ErrBusy     = errors.New("chat: already working")
	ErrPlanRuns = errors.New("chat: a plan of this conversation is running")
	ErrTooMany  = errors.New("chat: too many conversations")
)

// Subject is what a conversation was opened about; either part may be absent.
type Subject struct {
	Incident int64  `json:"incident"`
	Host     string `json:"host"`
}

// Conversation is one conversation as the API shows it, without its entries.
type Conversation struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Subject      Subject    `json:"subject"`
	Agent        string     `json:"agent"`
	State        string     `json:"state"` // idle, working
	WorkingSince *time.Time `json:"working_since"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Entry is one step of a conversation, its body the JSON object as it was written.
type Entry struct {
	ID        int64           `json:"id"`
	Seq       int             `json:"seq"`
	At        time.Time       `json:"at"`
	Role      string          `json:"role"`
	Body      json.RawMessage `json:"body"`
	TokensIn  int             `json:"tokens_in"`
	TokensOut int             `json:"tokens_out"`
}

// Store reads and writes conversations.
type Store struct {
	db    *db.DB
	clock clock.Clock
}

// New returns a Store.
func New(d *db.DB, clk clock.Clock) *Store { return &Store{db: d, clock: clk} }

// cutTitle keeps the first titleLen characters of the question, on a rune boundary so a question
// in any language keeps whole characters.
func cutTitle(s string) string {
	rs := []rune(s)
	return string(rs[:min(len(rs), titleLen)])
}

// nullable stores an absent incident as NULL.
func nullable(incident int64) any {
	if incident == 0 {
		return nil
	}
	return incident
}

// Create opens a conversation for userID about subject, titled by its first question and naming
// the agent that began it.
func (s *Store) Create(ctx context.Context, userID int64, title string, subject Subject, agent string) (Conversation, error) {
	title = cutTitle(strings.TrimSpace(title))
	now := db.FormatTime(s.clock.Now())
	var id int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE user_id = ?`, userID).Scan(&n); err != nil {
			return err
		}
		if n >= maxPerUser {
			return ErrTooMany
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO conversations (user_id, title, subject_incident, subject_host, agent, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, userID, title, nullable(subject.Incident), strings.TrimSpace(subject.Host), agent, now, now)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Conversation{}, err
	}
	c, _, err := s.Get(ctx, userID, id)
	return c, err
}

const columns = `id, title, subject_incident, subject_host, agent, state, working_since, created_at, updated_at`

func scan(row interface{ Scan(...any) error }) (Conversation, error) {
	var c Conversation
	var incident sql.NullInt64
	var since sql.NullString
	var created, updated string
	if err := row.Scan(&c.ID, &c.Title, &incident, &c.Subject.Host, &c.Agent, &c.State, &since, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	c.Subject.Incident = incident.Int64
	c.CreatedAt, _ = db.ParseTime(created)
	c.UpdatedAt, _ = db.ParseTime(updated)
	if since.Valid {
		t, _ := db.ParseTime(since.String)
		c.WorkingSince = &t
	}
	return c, nil
}

// List returns userID's conversations, the one with the newest entry first, at most listLimit and
// without entries.
func (s *Store) List(ctx context.Context, userID int64) ([]Conversation, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM conversations WHERE user_id = ?
		ORDER BY updated_at DESC, id DESC LIMIT ?`, userID, listLimit)
	if err != nil {
		return nil, fmt.Errorf("chat: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Conversation{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get returns one of userID's conversations with its entries in order. Another person's
// conversation is not found, the same answer as one that does not exist: nobody learns that it
// is there.
func (s *Store) Get(ctx context.Context, userID, id int64) (Conversation, []Entry, error) {
	c, err := scan(s.db.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM conversations WHERE id = ? AND user_id = ?`, id, userID))
	if err != nil {
		return Conversation{}, nil, err
	}
	es, err := s.entries(ctx, id)
	return c, es, err
}

func (s *Store) entries(ctx context.Context, id int64) ([]Entry, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT id, seq, at, role, body, tokens_in, tokens_out
		FROM conversation_entries WHERE conversation_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, fmt.Errorf("chat: entries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at, body string
		if err := rows.Scan(&e.ID, &e.Seq, &at, &e.Role, &body, &e.TokensIn, &e.TokensOut); err != nil {
			return nil, err
		}
		e.At, _ = db.ParseTime(at)
		e.Body = json.RawMessage(body)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Append adds one entry at the end of userID's conversation, taking its seq in the same
// transaction that moves updated_at: the conversation is kept for another retention window from
// this entry.
func (s *Store) Append(ctx context.Context, userID, id int64, role string, body any, tokensIn, tokensOut int) (Entry, error) {
	if !slices.Contains(Roles, role) {
		return Entry{}, ErrBadRole
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Entry{}, fmt.Errorf("chat: body: %w", err)
	}
	if len(raw) > maxBody {
		return Entry{}, ErrTooLarge
	}
	now := s.clock.Now()
	var e Entry
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE id = ? AND user_id = ?`, id, userID).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		var last int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), IFNULL(MAX(seq), 0) FROM conversation_entries WHERE conversation_id = ?`, id).Scan(&n, &last); err != nil {
			return err
		}
		if n >= maxEntries {
			return ErrFull
		}
		e = Entry{Seq: last + 1, At: now, Role: role, Body: raw, TokensIn: tokensIn, TokensOut: tokensOut}
		res, err := tx.ExecContext(ctx, `INSERT INTO conversation_entries (conversation_id, seq, at, role, body, tokens_in, tokens_out)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, e.Seq, db.FormatTime(now), role, string(raw), tokensIn, tokensOut)
		if err != nil {
			return err
		}
		e.ID, err = res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE conversations SET updated_at = ? WHERE id = ?`, db.FormatTime(now), id)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return e, nil
}

// SetWorking says whether a step is running. Starting one on a conversation already working is
// refused: a conversation runs one step at a time.
func (s *Store) SetWorking(ctx context.Context, userID, id int64, working bool) error {
	now := db.FormatTime(s.clock.Now())
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRowContext(ctx, `SELECT state FROM conversations WHERE id = ? AND user_id = ?`, id, userID).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if working {
			if state == "working" {
				return ErrBusy
			}
			_, err = tx.ExecContext(ctx, `UPDATE conversations SET state = 'working', working_since = ? WHERE id = ?`, now, id)
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE conversations SET state = 'idle', working_since = NULL WHERE id = ?`, id)
		return err
	})
}

// ClearStale puts back to idle every conversation working for longer than olderThan, and says how
// many: a server that restarted in the middle of a step left it working for ever.
func (s *Store) ClearStale(ctx context.Context, olderThan time.Duration) (int, error) {
	cut := db.FormatTime(s.clock.Now().Add(-olderThan))
	var n int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE conversations SET state = 'idle', working_since = NULL
			WHERE state = 'working' AND working_since < ?`, cut)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("chat: clear stale: %w", err)
	}
	return int(n), nil
}

// Replace writes body over the entry seq of userID's conversation, when that entry has role: how
// a change the agent asked for was decided is written on the entry that shows it (spec 113). It
// does not move updated_at: nothing new was said.
func (s *Store) Replace(ctx context.Context, userID, id int64, seq int, role string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("chat: body: %w", err)
	}
	if len(raw) > maxBody {
		return ErrTooLarge
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE conversation_entries SET body = ?
			WHERE conversation_id = ? AND seq = ? AND role = ?
			AND conversation_id IN (SELECT id FROM conversations WHERE id = ? AND user_id = ?)`,
			string(raw), id, seq, role, id, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// Delete removes one of userID's conversations and its entries. Another person's is not found; one
// whose plan is running is kept, as the plan goes with it and its run could not be stopped.
func (s *Store) Delete(ctx context.Context, userID, id int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		var running bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM plans p JOIN conversations c ON c.id = p.conversation_id
			WHERE c.id = ? AND c.user_id = ? AND p.state = 'running')`, id, userID).Scan(&running); err != nil {
			return err
		}
		if running {
			return ErrPlanRuns
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE id = ? AND user_id = ?`, id, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrNotFound
		}
		return nil
	})
}

// Prune deletes the conversations whose last entry is older than keep, entries included, and says
// how many went. The caller passes the retention (30 days).
func (s *Store) Prune(ctx context.Context, keep time.Duration) (int, error) {
	cut := db.FormatTime(s.clock.Now().Add(-keep))
	var n int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM conversations WHERE updated_at < ?`, cut)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("chat: prune: %w", err)
	}
	return int(n), nil
}

// Count is how many conversations userID keeps.
func (s *Store) Count(ctx context.Context, userID int64) (int, error) {
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("chat: count: %w", err)
	}
	return n, nil
}
