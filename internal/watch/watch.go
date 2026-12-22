// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package watch tells whether a fix held (spec 090): a condition on stored data (a threshold's
// series stays on its recovery side for N minutes, a check passes N times in a row) is checked
// every minute, without any model, and the incident's timeline, the conversation, the audit log
// and the knowledge draft say when it held or broke.
//
// A watch records; it never resolves. The incident engine closes incidents by its own rules
// (ADR-0005, spec 014's recover_s), so a watch usually goes on after its incident closed, and its
// outcome is evidence for the knowledge base rather than a second way of closing.
package watch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// Kinds of condition. The kind is text in the table, so a new one (a container that runs N minutes
// without a restart, once the Docker reader exists) needs an evaluator here and nothing else.
const (
	MetricBelow = "metric_below"
	MetricAbove = "metric_above"
	CheckPasses = "check_passes"
)

// States of a watch.
const (
	Proposed = "proposed"
	Watching = "watching"
	Held     = "held"
	Broken   = "broken"
	Expired  = "expired"
	Stopped  = "stopped"
)

// Where a condition came from.
const (
	FromRule   = "rule"
	FromPerson = "person"
	FromModel  = "model"
)

// Bounds (FR-016, FR-018).
const (
	Every          = time.Minute
	StaleAfter     = 5 * time.Minute // data older than this never counts
	MaxLife        = 24 * time.Hour  // a watch that never held ends then
	DefaultMinutes = 15
	MinMinutes     = 5
	MaxMinutes     = 1440
	MinTimes       = 3
	MaxTimes       = 1000
	MaxNote        = 500
	maxWatched     = 200
	metricStep     = 30 * time.Second
)

// Errors for the API.
var (
	ErrNone          = errors.New("watch: nothing is watched")
	ErrNotAllowed    = errors.New("watch: the incident cannot be watched")
	ErrUnknownTarget = errors.New("watch: not in the incident's context")
)

// FieldError is a value refused, with the field and why.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return "watch: " + e.Field + ": " + e.Reason }

// Condition is what is watched.
type Condition struct {
	Kind       string   `json:"kind"`
	Target     string   `json:"target"`
	TargetName string   `json:"target_name" i18n:"translated"`
	Value      *float64 `json:"value"`
	Unit       string   `json:"unit"`
	Minutes    *int     `json:"minutes"`
	Times      *int     `json:"times"`
	IntervalS  *int     `json:"interval_s"`
	// Measure is what it watches, a noun phrase in the reader's language ("a memória livre do host
	// web1"); Clause is its good side ("a memória livre do host web1 ficar acima de 7%"); Event says
	// the target counts events or flags a state, so its value is not quoted (MESSAGES.md).
	Measure string `json:"measure" i18n:"translated"`
	Clause  string `json:"clause" i18n:"translated"`
	Event   bool   `json:"event"`

	name string // the target's coded name ("@linux_memory_available|web1"), worded at read time
}

// Watch is one watch with its progress.
type Watch struct {
	Condition
	ID         int64      `json:"id"`
	IncidentID int64      `json:"incident_id"`
	State      string     `json:"state"`
	Source     string     `json:"source"`
	Model      *string    `json:"model"`
	Note       *string    `json:"note"`
	StartedBy  *string    `json:"started_by"`
	StartedAt  time.Time  `json:"started_at"`
	HeldS      int        `json:"held_s"`
	Passes     int        `json:"passes"`
	NeededS    int        `json:"needed_s"`
	LastDataAt *time.Time `json:"last_data_at"`
	Fresh      bool       `json:"fresh"`
	EndedAt    *time.Time `json:"ended_at"`
	LastValue  *float64   `json:"last_value"`
	Text       string     `json:"text" i18n:"translated"`
}

// View is what the incident page gets (FR-021).
type View struct {
	Current  *Watch      `json:"current"`
	Proposal *Watch      `json:"proposal"`
	Default  *Condition  `json:"default"`
	Targets  []Condition `json:"targets"`
	Allowed  bool        `json:"allowed"`
}

// Input is a condition a person chose (FR-018).
type Input struct {
	Target  string   `json:"target"`
	Value   *float64 `json:"value"`
	Minutes *int     `json:"minutes"`
	Times   *int     `json:"times"`
	Note    string   `json:"note"`
}

// Querier reads stored series: query.Engine.
type Querier interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
	Raw(ctx context.Context, qs string, ts time.Time) ([]query.Series, error)
}

// Service keeps and evaluates watches.
type Service struct {
	DB        *db.DB
	Clock     clock.Clock
	Log       *slog.Logger
	Query     Querier                                                           // nil: nothing progresses
	Threshold func(ctx context.Context, id int64) (thresholds.Threshold, error) // a threshold by id
	Checks    func(ctx context.Context) ([]inventory.Resolved, error)           // the enabled checks
	Graph     func() []inventory.Node                                           // nil: dependencies are not offered
	Catalog   *i18n.Catalog
	Name      func(lang, name string) string // an object's coded name in words; nil: as it is
	Language  func(ctx context.Context) string
	Audit     *audit.Log // nil: not recorded
	// Watched is what a target measures and, for events, the clause of its good side, in lang
	// (notify.Renderer.Watched); nil: the target's name in words.
	Watched func(lang, key, name string, n int) (measure, event string)
	// Notify queues the watch message of an incident, one text per language; nil: none.
	Notify func(ctx context.Context, incident int64, texts map[string]string)
	// HeldFix is told when a watch held, so the incident's knowledge draft says so; nil: nobody.
	HeldFix func(ctx context.Context, incident int64)
	// Changed is told when a watch changed, for live pages; nil: nobody.
	Changed func(incident int64)
	// Canonical is the first name a renamed host had (spec 036), as threshold keys hash it; nil:
	// names as they are.
	Canonical func(host string) string

	once  sync.Once
	queue chan int64
	mu    sync.Mutex
	asked map[int64]bool
	// after is the id of the last watch Step evaluated: the next Step goes on from there, so more
	// than maxWatched watches are all evaluated in turn.
	after int64
}

func (s *Service) init() {
	s.once.Do(func() {
		s.queue = make(chan int64, 256)
		s.asked = map[int64]bool{}
	})
}

// inc is what a watch needs of its incident.
type inc struct {
	id         int64
	root, name string
	state      string
	resolvedAt *time.Time
	merged     bool
	impacted   map[string]string // key → name
}

func (s *Service) incident(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, id int64) (inc, error) {
	var i inc
	var resolved sql.NullString
	var merged sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, root, root_name, state, resolved_at, merged_into FROM incidents WHERE id = ?`, id).
		Scan(&i.id, &i.root, &i.name, &i.state, &resolved, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return inc{}, incident.ErrNotFound
	}
	if err != nil {
		return inc{}, err
	}
	if resolved.Valid {
		t, _ := db.ParseTime(resolved.String)
		i.resolvedAt = &t
	}
	i.merged = merged.Valid
	i.impacted = map[string]string{}
	rows, err := q.QueryContext(ctx, `SELECT object, name FROM incident_impacts WHERE incident_id = ? ORDER BY since, name`, id)
	if err != nil {
		return inc{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k, n string
		if err := rows.Scan(&k, &n); err != nil {
			return inc{}, err
		}
		i.impacted[k] = n
	}
	return i, rows.Err()
}

// allowed says whether an incident can be watched now: not merged, and open or resolved within a
// day.
func (s *Service) allowed(i inc) bool {
	if i.merged {
		return false
	}
	return i.resolvedAt == nil || s.Clock.Now().Sub(*i.resolvedAt) <= MaxLife
}

// phrase words a condition in lang (MESSAGES.md): what its target measures, a noun phrase, and the
// clause of its good side, a count as a whole number. It reads the condition's value, so a watch a
// person changed is said with the person's value.
func (s *Service) phrase(ctx context.Context, lang string, c *Condition) {
	if s.Catalog == nil || c.name == "" {
		return
	}
	msg := func(code string, p map[string]any) string { return s.Catalog.Message(lang, code, p) }
	measure, event := c.name, ""
	switch {
	case s.Watched != nil:
		measure, event = s.Watched(lang, c.Target, c.name, s.most(ctx, *c))
	case s.Name != nil:
		measure = s.Name(lang, c.name)
	}
	c.Measure, c.Event = measure, event != ""
	c.TargetName = upperFirst(measure)
	switch {
	case c.Kind == CheckPasses:
		c.Clause = msg("watch_cond_check", map[string]any{"measure": measure, "times": deref(c.Times)})
	case event != "":
		c.Clause = event
	case c.Kind == MetricAbove:
		c.Clause = msg("watch_cond_above", map[string]any{"measure": measure, "value": FormatIn(lang, c.Value, c.Unit)})
	default:
		c.Clause = msg("watch_cond_below", map[string]any{"measure": measure, "value": FormatIn(lang, c.Value, c.Unit)})
	}
}

// most is the largest whole count a watch below a limit lets through: what "the value stays below
// 1.96" means for a count of restarts (1), or for a state flagged 1 or 0 (0). The good side is the
// one metricPoints checks: below the value, or at it when the value is the rule's own (no margin).
func (s *Service) most(ctx context.Context, c Condition) int {
	if c.Kind != MetricBelow || c.Value == nil || s.Threshold == nil {
		return 0
	}
	t, err := s.Threshold(ctx, ThresholdID(c.Target))
	if err != nil {
		return 0
	}
	v := *c.Value
	n := math.Ceil(v) - 1
	if v == t.Value {
		n = math.Floor(v)
	}
	return int(max(n, 0))
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return strings.ToUpper(string(r)) + s[n:]
}

func (s *Service) lang(ctx context.Context) string {
	if s.Language != nil {
		return s.Language(ctx)
	}
	return i18n.Default
}

// ThresholdID is the id of a threshold series' key ("threshold:12/ab…"); 0 for anything else,
// PromQL rules included (they have no value to watch).
func ThresholdID(key string) int64 {
	rest, ok := strings.CutPrefix(key, "threshold:")
	if !ok {
		return 0
	}
	idText, _, _ := strings.Cut(rest, "/")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// defaultFor is the condition an object's rule gives (FR-015), ok false when it gives none. name is
// the object's coded name; the condition is worded later, in the reader's language (phrase).
func (s *Service) defaultFor(ctx context.Context, key, name string, checks []inventory.Resolved) (Condition, bool) {
	if id := ThresholdID(key); id != 0 && s.Threshold != nil {
		t, err := s.Threshold(ctx, id)
		if err != nil {
			return Condition{}, false
		}
		m := DefaultMinutes
		c := Condition{Target: key, TargetName: name, Unit: t.Unit, Minutes: &m, name: name}
		v := t.Value - t.EffectiveMargin()
		c.Kind = MetricBelow
		if t.Op == "<" {
			v, c.Kind = t.Value+t.EffectiveMargin(), MetricAbove
		}
		c.Value = &v
		return c, true
	}
	for _, r := range checks {
		if r.ReportKey() != key {
			continue
		}
		iv := int(max(r.IntervalS, 1))
		times := max(MinTimes, ceilDiv(DefaultMinutes*60, iv), ceilDiv(int(r.RecoverS), iv))
		times = min(times, MaxTimes)
		return Condition{Kind: CheckPasses, Target: key, TargetName: name, Times: &times, IntervalS: &iv, name: name}, true
	}
	return Condition{}, false
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }

// targets are what may be watched for an incident: its object, what it impacted and what its
// object depends on, each with its rule's condition (FR-018), worded in lang.
func (s *Service) targets(ctx context.Context, i inc, lang string) []Condition {
	var checks []inventory.Resolved
	if s.Checks != nil {
		checks, _ = s.Checks(ctx)
	}
	seen := map[string]bool{}
	var out []Condition
	add := func(key, name string) {
		if seen[key] {
			return
		}
		seen[key] = true
		if c, ok := s.defaultFor(ctx, key, name, checks); ok {
			s.phrase(ctx, lang, &c)
			out = append(out, c)
		}
	}
	add(i.root, i.name)
	for k, n := range i.impacted {
		add(k, n)
	}
	if s.Graph != nil {
		nodes := map[string]inventory.Node{}
		for _, n := range s.Graph() {
			nodes[n.Key] = n
		}
		for _, p := range nodes[i.root].Parents {
			add(p, nodes[p].Name)
		}
	}
	return out
}

// Of is the watch view of an incident for the page and the API.
func (s *Service) Of(ctx context.Context, id int64, lang string) (View, error) {
	i, err := s.incident(ctx, s.DB.Read(), id)
	if err != nil {
		return View{}, err
	}
	v := View{Targets: s.targets(ctx, i, lang), Allowed: s.allowed(i)}
	for _, c := range v.Targets {
		if c.Target == i.root {
			c := c
			v.Default = &c
		}
	}
	if v.Targets == nil {
		v.Targets = []Condition{}
	}
	ws, err := s.list(ctx, `incident_id = ? ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		return View{}, err
	}
	for k := range ws {
		w := ws[k]
		s.completeFrom(ctx, &w, v.Targets, lang)
		w.Text = s.Words(lang, w)
		switch {
		case w.State == Proposed && v.Proposal == nil:
			v.Proposal = &w
		case w.State != Proposed && v.Current == nil:
			v.Current = &w
		}
	}
	return v, nil
}

const columns = `id, incident_id, kind, target, value, minutes, times, source, model, state, note, started_by, started_at,
	held_s, passes, last_data_at, last_value, ended_at`

func (s *Service) list(ctx context.Context, where string, args ...any) ([]Watch, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+columns+` FROM incident_watches WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("watch: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Watch
	for rows.Next() {
		w, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func scan(row interface{ Scan(...any) error }) (Watch, error) {
	var w Watch
	var value, last sql.NullFloat64
	var minutes, times sql.NullInt64
	var model, note, by, lastAt, ended sql.NullString
	var started string
	if err := row.Scan(&w.ID, &w.IncidentID, &w.Kind, &w.Target, &value, &minutes, &times, &w.Source, &model, &w.State, &note, &by,
		&started, &w.HeldS, &w.Passes, &lastAt, &last, &ended); err != nil {
		return Watch{}, err
	}
	w.StartedAt, _ = db.ParseTime(started)
	if value.Valid {
		w.Value = &value.Float64
	}
	if last.Valid {
		w.LastValue = &last.Float64
	}
	if minutes.Valid {
		n := int(minutes.Int64)
		w.Minutes = &n
		w.NeededS = n * 60
	}
	if times.Valid {
		n := int(times.Int64)
		w.Times = &n
	}
	w.Model, w.Note, w.StartedBy = str(model), str(note), str(by)
	if lastAt.Valid {
		t, _ := db.ParseTime(lastAt.String)
		w.LastDataAt = &t
	}
	if ended.Valid {
		t, _ := db.ParseTime(ended.String)
		w.EndedAt = &t
	}
	return w, nil
}

func str(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	return &n.String
}

// complete fills what a stored watch does not keep: its target's name, unit and interval, from
// the incident's context now, and its words in lang.
func (s *Service) complete(ctx context.Context, w *Watch, i inc, lang string) {
	s.completeFrom(ctx, w, s.targets(ctx, i, lang), lang)
}

// completeFrom is complete with the incident's targets already listed: listing them opens every
// check, so a view of many watches lists them once.
func (s *Service) completeFrom(ctx context.Context, w *Watch, targets []Condition, lang string) {
	for _, c := range targets {
		if c.Target != w.Target {
			continue
		}
		w.TargetName, w.Unit, w.IntervalS, w.name = c.TargetName, c.Unit, c.IntervalS, c.name
		if w.Kind == CheckPasses && c.IntervalS != nil && w.Times != nil {
			w.NeededS = *w.Times * *c.IntervalS
		}
		s.phrase(ctx, lang, &w.Condition) // with the watch's own value, minutes or times
	}
	if w.TargetName == "" {
		w.TargetName = w.Target
	}
	w.Fresh = w.LastDataAt != nil && s.Clock.Now().Sub(*w.LastDataAt) <= s.staleFor(*w)
}

func (s *Service) staleFor(w Watch) time.Duration {
	if w.IntervalS != nil {
		return max(StaleAfter, 2*time.Duration(*w.IntervalS)*time.Second)
	}
	return StaleAfter
}

// check validates a condition for an incident against its context (FR-018, FR-019): base is the
// target's rule condition, which fills what in leaves out.
func (s *Service) check(ctx context.Context, i inc, in Input) (Condition, string, error) {
	in.Note = strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(in.Note) > MaxNote {
		return Condition{}, "", &FieldError{Field: "note", Reason: "too_long"}
	}
	var base *Condition
	for _, c := range s.targets(ctx, i, s.lang(ctx)) {
		if c.Target == in.Target {
			c := c
			base = &c
		}
	}
	if base == nil {
		return Condition{}, "", ErrUnknownTarget
	}
	c := *base
	switch c.Kind {
	case MetricBelow, MetricAbove:
		if in.Value != nil {
			v := *in.Value
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return Condition{}, "", &FieldError{Field: "value", Reason: "not_a_number"}
			}
			// The good side of the rule's own value: a condition that holds while the rule fires
			// proves nothing.
			if t, err := s.Threshold(ctx, ThresholdID(c.Target)); err == nil &&
				(c.Kind == MetricBelow && v > t.Value || c.Kind == MetricAbove && v < t.Value) {
				return Condition{}, "", &FieldError{Field: "value", Reason: "past_the_threshold"}
			}
			c.Value = &v
		}
		if in.Minutes != nil {
			if *in.Minutes < MinMinutes || *in.Minutes > MaxMinutes {
				return Condition{}, "", &FieldError{Field: "minutes", Reason: "out_of_range"}
			}
			m := *in.Minutes
			c.Minutes = &m
		}
	case CheckPasses:
		if in.Times != nil {
			n := *in.Times
			if n < MinTimes || n > MaxTimes || c.IntervalS != nil && n**c.IntervalS < MinMinutes*60 {
				return Condition{}, "", &FieldError{Field: "times", Reason: "out_of_range"}
			}
			c.Times = &n
		}
	}
	return c, in.Note, nil
}

// Start watches a condition a person chose, replacing the current watch (FR-018).
func (s *Service) Start(ctx context.Context, id int64, in Input, by string) (Watch, error) {
	return s.start(ctx, id, in, FromPerson, by, "")
}

func (s *Service) start(ctx context.Context, id int64, in Input, source, by, model string) (Watch, error) {
	i, err := s.incident(ctx, s.DB.Read(), id)
	if err != nil {
		return Watch{}, err
	}
	if !s.allowed(i) {
		return Watch{}, ErrNotAllowed
	}
	c, note, err := s.check(ctx, i, in)
	if err != nil {
		return Watch{}, err
	}
	now := s.Clock.Now()
	var wid int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		if source == FromRule {
			// The rule's watch starts only on an incident with no watch yet, decided here, in the
			// write: a person's watch started since Taken looked is never replaced (review of spec
			// 090, finding 5).
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_watches WHERE incident_id = ? AND state != 'proposed'`, id).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return errWatched
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incident_watches SET state = 'stopped', ended_at = ? WHERE incident_id = ? AND state = 'watching'`,
			db.FormatTime(now), id); err != nil {
			return err
		}
		if source == FromModel { // the proposal becomes the watch
			if _, err := tx.ExecContext(ctx, `DELETE FROM incident_watches WHERE incident_id = ? AND state = 'proposed'`, id); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO incident_watches (incident_id, kind, target, value, minutes, times, source, model, state,
			note, started_by, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'watching', ?, ?, ?)`, id, c.Kind, c.Target, c.Value, c.Minutes, c.Times,
			source, nullable(model), nullable(note), nullable(by), db.FormatTime(now))
		if err != nil {
			return err
		}
		wid, _ = res.LastInsertId()
		return event(ctx, tx, id, now, "watch_started", by, map[string]any{"kind": c.Kind, "target": c.Target, "name": c.TargetName,
			"value": c.Value, "unit": c.Unit, "minutes": c.Minutes, "times": c.Times, "source": source, "note": note})
	})
	if err != nil {
		return Watch{}, err
	}
	w, err := s.get(ctx, wid, i)
	if err != nil {
		return Watch{}, err
	}
	s.tell(ctx, w, "started")
	return w, nil
}

// errWatched: the incident got a watch meanwhile; the rule's starts no more.
var errWatched = errors.New("watch: the incident has a watch already")

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func event(ctx context.Context, tx *sql.Tx, id int64, at time.Time, kind, actor string, detail map[string]any) error {
	for k, v := range detail { // a nil pointer or an empty note says nothing
		switch x := v.(type) {
		case *float64:
			if x == nil {
				delete(detail, k)
			}
		case *int:
			if x == nil {
				delete(detail, k)
			}
		case string:
			if x == "" {
				delete(detail, k)
			}
		}
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, ?, ?)`,
		id, db.FormatTime(at), kind, actor, string(b))
	return err
}

func (s *Service) get(ctx context.Context, wid int64, i inc) (Watch, error) {
	ws, err := s.list(ctx, `id = ?`, wid)
	if err != nil {
		return Watch{}, err
	}
	if len(ws) == 0 {
		return Watch{}, ErrNone
	}
	w := ws[0]
	s.complete(ctx, &w, i, s.lang(ctx))
	return w, nil
}

// Stop ends the watch of an incident (FR-018).
func (s *Service) Stop(ctx context.Context, id int64, by string) error {
	now := s.Clock.Now()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE incident_watches SET state = 'stopped', ended_at = ? WHERE incident_id = ? AND state = 'watching'`,
			db.FormatTime(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNone
		}
		return event(ctx, tx, id, now, "watch_stopped", by, map[string]any{})
	})
	if err == nil && s.Changed != nil {
		s.Changed(id)
	}
	return err
}

// Accept watches the model's proposal instead of the current watch (FR-018).
func (s *Service) Accept(ctx context.Context, id int64, note, by string) (Watch, error) {
	ps, err := s.list(ctx, `incident_id = ? AND state = 'proposed'`, id)
	if err != nil {
		return Watch{}, err
	}
	if len(ps) == 0 {
		return Watch{}, ErrNone
	}
	p := ps[0]
	model := ""
	if p.Model != nil {
		model = *p.Model
	}
	if note == "" && p.Note != nil {
		note = *p.Note
	}
	return s.start(ctx, id, Input{Target: p.Target, Value: p.Value, Minutes: p.Minutes, Times: p.Times, Note: note}, FromModel, by, model)
}

// Propose keeps the condition a model proposed, once it is checked against the incident's context
// (FR-019): a fact naming the incident's object, an object it impacted or one it depends on; a
// direction that matches the rule; at least five minutes. It is never watched by itself.
func (s *Service) Propose(ctx context.Context, id int64, condition, fact string, value *float64, minutes, times *int, model string) error {
	i, err := s.incident(ctx, s.DB.Read(), id)
	if err != nil {
		return err
	}
	if !s.allowed(i) {
		return ErrNotAllowed
	}
	target := strings.TrimPrefix(strings.TrimPrefix(fact, "object:"), "impact:")
	if target == fact {
		return ErrUnknownTarget
	}
	in := Input{Target: target, Value: value, Minutes: minutes, Times: times}
	c, _, err := s.check(ctx, i, in)
	if err != nil {
		return err
	}
	want := map[string]string{"below": MetricBelow, "above": MetricAbove, "passes": CheckPasses}[condition]
	if want != c.Kind {
		return &FieldError{Field: "condition", Reason: "does_not_match_the_rule"}
	}
	if c.Kind != CheckPasses && value == nil {
		return &FieldError{Field: "value", Reason: "missing"}
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM incident_watches WHERE incident_id = ? AND state = 'proposed'`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_watches (incident_id, kind, target, value, minutes, times, source, model, state,
			started_at) VALUES (?, ?, ?, ?, ?, ?, 'model', ?, 'proposed', ?)`, id, c.Kind, c.Target, c.Value, c.Minutes, c.Times, model,
			db.FormatTime(s.Clock.Now()))
		return err
	})
}

// Observe takes the engine's events and starts the rule's watch when someone takes an incident
// (FR-015). It never blocks: the engine is locked while it runs.
func (s *Service) Observe(ev events.Event) {
	ch, ok := ev.Data.(incident.IncidentChange)
	if !ok {
		return
	}
	s.init()
	if ch.State == "resolved" { // its watch, if any, is over: nothing to remember of it
		s.mu.Lock()
		delete(s.asked, ch.ID)
		s.mu.Unlock()
		return
	}
	if ch.AcknowledgedBy == nil {
		return
	}
	s.mu.Lock()
	done := s.asked[ch.ID]
	s.mu.Unlock()
	if done {
		return
	}
	// Remembered only once queued: an incident dropped from a full queue is asked again at its next
	// change (review of spec 090, finding 7).
	select {
	case s.queue <- ch.ID:
		s.mu.Lock()
		s.asked[ch.ID] = true
		s.mu.Unlock()
	default:
	}
}

// Taken starts the rule's watch of an incident someone took, unless it had a watch already or its
// rule gives none.
func (s *Service) Taken(ctx context.Context, id int64) error {
	var n int
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_watches WHERE incident_id = ? AND state != 'proposed'`, id).
		Scan(&n); err != nil || n > 0 {
		return err
	}
	i, err := s.incident(ctx, s.DB.Read(), id)
	if err != nil {
		return err
	}
	var by string
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT IFNULL(acknowledged_by, '') FROM incidents WHERE id = ?`, id).Scan(&by)
	for _, c := range s.targets(ctx, i, s.lang(ctx)) {
		if c.Target != i.root {
			continue
		}
		w, err := s.start(ctx, id, Input{Target: c.Target}, FromRule, by, "")
		if errors.Is(err, errWatched) {
			return nil
		}
		if err != nil {
			return err
		}
		if s.Audit != nil {
			_ = s.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "epiak", Action: "incident.watch_start",
				Object: "incident:" + strconv.FormatInt(id, 10), Detail: map[string]any{"kind": w.Kind, "target": w.Target, "source": FromRule, "taken_by": by}})
		}
		return nil
	}
	return nil
}

// Run evaluates the watches every minute and starts the rules' watches of incidents taken, until
// ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.init()
	t := s.Clock.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.queue:
			if err := s.Taken(ctx, id); err != nil && ctx.Err() == nil {
				s.Log.Error("starting the watch of a taken incident failed", "incident", id, "err", err)
			}
		case <-t.C():
			if err := s.Step(ctx); err != nil && ctx.Err() == nil {
				s.Log.Error("watching fixes failed", "err", err)
			}
		}
	}
}

// Reword words the watch events of an incident's timeline in lang, at read time (spec 099): their
// detail keeps the condition as data (kind, target, value, minutes, times), and the name stored
// with it is in the language of the day it was written. An event whose target left the incident's
// context keeps its stored name.
func (s *Service) Reword(ctx context.Context, id int64, lang string, evs []incident.Event) {
	var ts []Condition
	for k := range evs {
		e := &evs[k]
		if e.Kind != "watch_started" && e.Kind != "fix_held" && e.Kind != "watch_broken" || e.Detail == nil {
			continue
		}
		if ts == nil {
			i, err := s.incident(ctx, s.DB.Read(), id)
			if err != nil {
				return
			}
			ts = s.targets(ctx, i, lang)
		}
		d := e.Detail
		target, _ := d["target"].(string)
		for _, t := range ts {
			if t.Target != target {
				continue
			}
			c := t
			if kind, ok := d["kind"].(string); ok {
				c.Kind = kind
			}
			c.Value, c.Minutes, c.Times = number(d["value"]), whole(d["minutes"]), whole(d["times"])
			s.phrase(ctx, lang, &c)
			d["measure"], d["clause"], d["event"] = c.Measure, c.Clause, c.Event
		}
	}
}

func number(v any) *float64 {
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	return &f
}

func whole(v any) *int {
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	n := int(f)
	return &n
}
