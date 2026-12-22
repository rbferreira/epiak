// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package plans keeps what an agent asked Epiak to do until a person decides it, and runs it
// (spec 114, ADR-0023). A plan is one kind of action and the list of objects it acts on, resolved
// and checked when it is made and never longer afterwards. It is decided once, wherever first;
// approved, its items run one after another through the API's own routes, as the person who
// approved, whose account and role are read again before each item.
package plans

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// MaxItems is the most objects one plan acts on (FR-003).
const MaxItems = 500

// How long a plan waits for a decision (FR-004): an hour in a conversation, a week when the
// learning mode made it and nobody is there to answer.
const (
	ConversationLife = time.Hour
	LearningLife     = 7 * 24 * time.Hour
	// RewriteLife is how long the card of rewritten drafts waits: as long as the rewrites do (the
	// assistant keeps a proposal for a day). Decided later, it would confirm the card's text with
	// the model's name gone (#695).
	RewriteLife = 24 * time.Hour
)

// Where a plan is decided (FR-006).
const (
	Interface = "interface"
	Telegram  = "telegram"
)

// States of a plan.
const (
	Waiting     = "waiting"
	Running     = "running"
	Done        = "done"
	Stopped     = "stopped"
	Interrupted = "interrupted"
	Declined    = "declined"
	Expired     = "expired"
)

// States of an item, beside Waiting, Running and Done.
const (
	Failed  = "failed"
	Skipped = "skipped" // it changed since it was shown, or is gone
	Left    = "left"    // unticked, not choosable, or after Stop
	Unknown = "unknown" // a restart caught it running
)

// Errors.
var (
	ErrNotFound      = errors.New("plans: not found") // absent or another person's: one answer
	ErrDecided       = errors.New("plans: decided already")
	ErrExpired       = errors.New("plans: expired")
	ErrInterfaceOnly = errors.New("plans: decided in the interface only")
	ErrNeedsApproval = errors.New("plans: needs a person's approval")
	ErrNotRunning    = errors.New("plans: not running")
	ErrSecretMissing = errors.New("plans: a secret field has no value")
	ErrBadDecision   = errors.New("plans: the decision names what the plan does not have")
	ErrForbidden     = errors.New("plans: the person's role does not allow it")
)

// Refusal is a plan Epiak will not make, with the sentence for the agent: in English, and saying
// what would be right.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return "plans: " + r.Reason }

func refuse(format string, a ...any) error { return &Refusal{Reason: fmt.Sprintf(format, a...)} }

// Person is who asks, approves and runs: as they are in the database.
type Person struct {
	ID       int64
	Name     string
	Role     string
	Language string
}

// Caller calls one route as a person: the API's handler in process, with a principal that is a
// person's and not a token's, so that what only people may do is done (ADR-0015).
type Caller interface {
	Call(ctx context.Context, p Person, agent, method, path string, query url.Values, body any, version string) (status int, answer []byte, err error)
	// Allows says whether a role may call a route: the API's own rule, asked before a plan is made
	// and before each item runs.
	Allows(role, method, path string) bool
	// Reauth says whether a route asks the session to re-authenticate (ADR-0020).
	Reauth(method, path string) bool
}

// Events tells the rest of Epiak how a run goes.
type Events interface {
	Item(planID int64, it Item) // an item began or ended: the live stream's "plan"
	Done(pl Plan)               // the run ended: the conversation's next step, or the Telegram message's edit
}

// Ask is what an agent hands Epiak: one kind of action, and its objects.
type Ask struct {
	Action  string           // "PATCH /checks/{id}", or a pair: "accept_rewrites"
	Args    map[string]any   // path, query and body arguments together, by name
	Items   []map[string]any // the same for several objects, each over Args
	ForEach *Each            // or the objects of a reading
	Note    string
	Agent   string // the agent's name, for the audit log
}

// Each is a reading whose objects a plan acts on. As maps an argument of the action to a field of
// each object.
type Each struct {
	Action string
	Args   map[string]any
	As     map[string]string
}

// Decision is a person's answer to a plan. Secrets are never kept: they live in memory until the
// run ends.
type Decision struct {
	Approve bool
	Left    []int // the items unticked
	Secrets map[string]string
}

// Detail is why an item or a plan ended as it did: a code the interface words, and its values.
type Detail struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// Change is one field an item changes.
type Change struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// Item is one object of a plan.
type Item struct {
	N       int            `json:"n"`
	Name    string         `json:"name"` // the object as the person knows it
	Args    map[string]any `json:"args"` // exactly what runs
	Version string         `json:"version,omitempty"`
	Changes []Change       `json:"changes"`
	Chosen  bool           `json:"chosen"`
	State   string         `json:"state"`
	Detail  *Detail        `json:"detail,omitempty" i18n:"code"`
	At      *time.Time     `json:"at,omitempty"`
	// Made is what an action that makes a secret answered (a token): given once, to the person who
	// approved, within MadeLife; never kept, never told to the agent (ADR-0023).
	Made json.RawMessage `json:"made,omitempty"`

	answer json.RawMessage // a reading's answer, for the pair that follows it
}

// Secret is a field only the person fills, on the card. Needed: approving without it is refused;
// otherwise, left empty, it is not sent.
type Secret struct {
	Field  string `json:"field"`
	Needed bool   `json:"needed"`
}

// Plan is one card.
type Plan struct {
	ID             int64        `json:"id"`
	ConversationID int64        `json:"conversation_id,omitempty"`
	Agent          string       `json:"agent"`
	Action         string       `json:"action"`
	Says           string       `json:"says,omitempty" i18n:"translated"` // the action in the reader's words, for a screen
	Risk           actions.Risk `json:"risk"`
	Note           string       `json:"note"`
	Secrets        []Secret     `json:"secrets"` // the fields the person types on approval
	State          string       `json:"state"`
	Detail         *Detail      `json:"detail,omitempty" i18n:"code"`
	CreatedAt      time.Time    `json:"created_at"`
	ExpiresAt      time.Time    `json:"expires_at"`
	DecidedAt      *time.Time   `json:"decided_at,omitempty"`
	DecidedBy      string       `json:"decided_by,omitempty"`
	DecidedIn      string       `json:"decided_in,omitempty"`
	Items          []Item       `json:"items"`
	Undo           bool         `json:"undo,omitempty"` // it can be put back now, for a screen

	userID int64 // 0: the learning mode's
}

// UserID is whose the plan is: 0 for the learning mode's.
func (pl Plan) UserID() int64 { return pl.userID }

// MadeLife is how long what an action made that holds a secret waits for its one reading.
const MadeLife = 10 * time.Minute

// made is what the items of one plan made: for the person who ran them, until its one reading.
type made struct {
	person int64
	at     time.Time
	items  map[int]json.RawMessage
}

// Service keeps and runs plans.
type Service struct {
	db     *db.DB
	clock  clock.Clock
	caller Caller
	events Events

	mu    sync.Mutex
	stops map[int64]*atomic.Pointer[string] // running plans: who asked them to stop
	made  map[int64]*made                   // by plan, in memory only
	wg    sync.WaitGroup
}

// New returns a Service. events may be nil.
func New(d *db.DB, clk clock.Clock, c Caller, events Events) *Service {
	return &Service{db: d, clock: clk, caller: c, events: events, stops: map[int64]*atomic.Pointer[string]{}, made: map[int64]*made{}}
}

// keepMade holds what an item made for the person who ran it.
func (s *Service) keepMade(planID, person int64, n int, answer []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.made[planID]
	if m == nil {
		m = &made{person: person, items: map[int]json.RawMessage{}}
		s.made[planID] = m
	}
	m.at = s.clock.Now()
	m.items[n] = json.RawMessage(answer)
}

// Made gives, once, what the items of a plan made, to the person who ran them, while it is fresh;
// nothing to anyone else. What is past MadeLife is forgotten here.
func (s *Service) Made(p Person, planID int64) map[int]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetMade()
	m := s.made[planID]
	if m == nil || m.person != p.ID {
		return nil
	}
	delete(s.made, planID)
	return m.items
}

// forgetMade drops what is past MadeLife, with mu held: a secret nobody came for does not stay.
func (s *Service) forgetMade() {
	now := s.clock.Now()
	for id, m := range s.made {
		if now.Sub(m.at) >= MadeLife {
			delete(s.made, id)
		}
	}
}

// Calls are the routes an action calls: itself, or the calls of a pair.
func Calls(action string) []string {
	if pr, ok := pairs[action]; ok {
		return slices.Clone(pr.calls)
	}
	return []string{action}
}

// mayDecideLearning: the learning mode's plans are any operator's to decide.
func mayDecideLearning(p Person) bool { return p.Role == "operator" || p.Role == "admin" }

// Get returns a plan with its items, if it is p's: another person's is not found, the same answer
// as one that does not exist. A waiting plan past its time reads as expired.
func (s *Service) Get(ctx context.Context, p Person, id int64) (Plan, error) {
	pl, err := s.read(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if pl.userID != p.ID && (pl.userID != 0 || !mayDecideLearning(p)) {
		return Plan{}, ErrNotFound
	}
	return pl, nil
}

const planColumns = `id, user_id, conversation_id, agent, action, risk, note, secrets, state, detail,
	created_at, expires_at, decided_at, decided_by, decided_in`

// read is a plan in two queries, whoever it belongs to.
func (s *Service) read(ctx context.Context, id int64) (Plan, error) {
	var pl Plan
	var user, conv sql.NullInt64
	var secrets, created, expires string
	var detail, decidedAt, decidedBy, decidedIn sql.NullString
	err := s.db.Read().QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id = ?`, id).Scan(&pl.ID, &user, &conv,
		&pl.Agent, &pl.Action, &pl.Risk, &pl.Note, &secrets, &pl.State, &detail, &created, &expires, &decidedAt, &decidedBy, &decidedIn)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, fmt.Errorf("plans: read: %w", err)
	}
	pl.userID, pl.ConversationID = user.Int64, conv.Int64
	pl.DecidedBy, pl.DecidedIn = decidedBy.String, decidedIn.String
	pl.CreatedAt, _ = db.ParseTime(created)
	pl.ExpiresAt, _ = db.ParseTime(expires)
	pl.DecidedAt = optionalTime(decidedAt)
	if err := unmarshal(secrets, &pl.Secrets); err != nil {
		return Plan{}, err
	}
	if pl.Detail, err = optionalDetail(detail); err != nil {
		return Plan{}, err
	}
	if pl.State == Waiting && !s.clock.Now().Before(pl.ExpiresAt) {
		pl.State = Expired
	}
	pl.Items, err = s.items(ctx, id)
	return pl, err
}

func (s *Service) items(ctx context.Context, id int64) ([]Item, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT n, name, args, version, changes, chosen, state, detail, answer, at
		FROM plan_items WHERE plan_id = ? ORDER BY n`, id)
	if err != nil {
		return nil, fmt.Errorf("plans: items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Item{}
	for rows.Next() {
		var it Item
		var args, changes string
		var detail, answer, at sql.NullString
		if err := rows.Scan(&it.N, &it.Name, &args, &it.Version, &changes, &it.Chosen, &it.State, &detail, &answer, &at); err != nil {
			return nil, fmt.Errorf("plans: items: %w", err)
		}
		if err := unmarshal(args, &it.Args); err != nil {
			return nil, err
		}
		if err := unmarshal(changes, &it.Changes); err != nil {
			return nil, err
		}
		if it.Detail, err = optionalDetail(detail); err != nil {
			return nil, err
		}
		if answer.Valid {
			it.answer = json.RawMessage(answer.String)
		}
		it.At = optionalTime(at)
		out = append(out, it)
	}
	return out, rows.Err()
}

func unmarshal(raw string, v any) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("plans: stored value: %w", err)
	}
	return nil
}

func optionalTime(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t, err := db.ParseTime(v.String)
	if err != nil {
		return nil
	}
	return &t
}

func optionalDetail(v sql.NullString) (*Detail, error) {
	if !v.Valid {
		return nil, nil
	}
	var d Detail
	return &d, unmarshal(v.String, &d)
}

// stored is a value as a column keeps it: NULL for nothing.
func stored(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if d, ok := v.(*Detail); ok && d == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("plans: %w", err)
	}
	return string(raw), nil
}

// Recover is called once at start: a plan a restart caught running is interrupted, its running
// item is unknown and the ones that waited are left. Nothing runs by itself: the person asks
// again (FR-005).
func (s *Service) Recover(ctx context.Context) error {
	now := db.FormatTime(s.clock.Now())
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`UPDATE plan_items SET state = 'unknown', at = ? WHERE state = 'running' AND plan_id IN (SELECT id FROM plans WHERE state = 'running')`,
			`UPDATE plan_items SET state = 'left', chosen = 0, at = ? WHERE state = 'waiting' AND plan_id IN (SELECT id FROM plans WHERE state = 'running')`,
		} {
			if _, err := tx.ExecContext(ctx, q, now); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE plans SET state = 'interrupted', detail = '{"code":"restarted"}' WHERE state = 'running'`)
		return err
	})
	if err != nil {
		return fmt.Errorf("plans: recover: %w", err)
	}
	return nil
}

// ExpireDue writes down as expired every plan that waited past its time, and returns them: the
// conversations they belong to are told (FR-004).
func (s *Service) ExpireDue(ctx context.Context) ([]Plan, error) {
	s.mu.Lock()
	s.forgetMade()
	s.mu.Unlock()
	now := db.FormatTime(s.clock.Now())
	var ids []int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM plans WHERE state = 'waiting' AND expires_at <= ?`, now)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE plans SET state = 'expired' WHERE id = ? AND state = 'waiting'`, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE plan_items SET state = 'left', chosen = 0, at = ? WHERE plan_id = ? AND state = 'waiting'`, now, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("plans: expire: %w", err)
	}
	out := make([]Plan, 0, len(ids))
	for _, id := range ids {
		if pl, err := s.read(ctx, id); err == nil {
			out = append(out, pl)
		}
	}
	return out, nil
}

// Prune deletes the plans decided (or expired) longer than keep ago, items included, and says how
// many went. The caller passes the retention (30 days).
func (s *Service) Prune(ctx context.Context, keep time.Duration) (int, error) {
	cut := db.FormatTime(s.clock.Now().Add(-keep))
	var n int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM plans WHERE state <> 'running' AND IFNULL(decided_at, expires_at) < ?`, cut)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("plans: prune: %w", err)
	}
	return int(n), nil
}
