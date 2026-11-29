// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Maintenance kinds (spec 002, Story 4).
const (
	MaintSwitch  = "switch"  // on until switched off
	MaintOnce    = "once"    // from a start to an end
	MaintWeekly  = "weekly"  // on chosen weekdays, from a local time, for a duration
	MaintMonthly = "monthly" // on a day of the month or the Nth weekday, from a local time
	MaintCron    = "cron"    // at every match of a cron expression: the advanced option
)

// maxRecurring bounds a recurring window's duration.
const maxRecurring = 7 * 24 * time.Hour

// Window is a maintenance window on one object.
type Window struct {
	ID         int64      `json:"id"`
	Object     string     `json:"object"` // host:<name> or check:<id>
	Kind       string     `json:"kind"`
	StartsAt   *time.Time `json:"starts_at"`
	EndsAt     *time.Time `json:"ends_at"`
	Weekdays   []string   `json:"weekdays"`
	MonthDay   int        `json:"month_day,omitempty"`
	MonthWeek  int        `json:"month_week,omitempty"`
	MonthWday  string     `json:"month_weekday,omitempty"`
	Cron       string     `json:"cron,omitempty"`
	LocalStart string     `json:"local_start"`
	DurationS  int64      `json:"duration_s"`
	Note       string     `json:"note"`
	CreatedBy  string     `json:"created_by"`
	Version    int64      `json:"version"`

	spec *cronSpec // Cron, parsed when the windows load
}

var weekdayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

var localTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Active reports whether w covers at; loc is the configured time zone for weekly windows.
func (w Window) Active(at time.Time, loc *time.Location) bool {
	switch w.Kind {
	case MaintSwitch, MaintOnce:
		return w.StartsAt != nil && !at.Before(*w.StartsAt) && (w.EndsAt == nil || at.Before(*w.EndsAt))
	case MaintWeekly, MaintMonthly, MaintCron:
		start := w.lastStart(at, loc)
		return !start.IsZero() && at.Before(start.Add(time.Duration(w.DurationS)*time.Second))
	}
	return false
}

// monthStart is the monthly window's start in the month of day, or zero.
func (w Window) monthStart(day time.Time, loc *time.Location) time.Time {
	y, m := day.Year(), day.Month()
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, loc).Day()
	d := 0
	switch {
	case w.MonthDay > 0:
		d = min(w.MonthDay, last)
	case w.MonthWeek > 0:
		want := slices.Index(weekdayNames, w.MonthWday)
		first := int(time.Date(y, m, 1, 0, 0, 0, 0, loc).Weekday())
		d = 1 + (want-first+7)%7 + 7*(w.MonthWeek-1)
		if w.MonthWeek == 5 || d > last { // "last": step back into the month
			for d > last {
				d -= 7
			}
			for d+7 <= last {
				d += 7
			}
		}
	}
	if d == 0 {
		return time.Time{}
	}
	h, _ := strconv.Atoi(w.LocalStart[:2])
	mm, _ := strconv.Atoi(w.LocalStart[3:])
	return time.Date(y, m, d, h, mm, 0, 0, loc)
}

// lastStart is the most recent start at or before at that can still cover it.
func (w Window) lastStart(at time.Time, loc *time.Location) time.Time {
	local := at.In(loc)
	switch w.Kind {
	case MaintCron:
		spec := w.spec
		if spec == nil {
			parsed, err := parseCron(w.Cron)
			if err != nil {
				return time.Time{}
			}
			spec = parsed
		}
		return spec.last(at, loc, time.Duration(w.DurationS)*time.Second)
	case MaintMonthly:
		for back := 0; back <= 1; back++ {
			if s := w.monthStart(local.AddDate(0, -back, 1-local.Day()), loc); !s.IsZero() && !s.After(at) {
				return s
			}
		}
		return time.Time{}
	}
	for back := 0; back <= 8; back++ {
		day := local.AddDate(0, 0, -back)
		if s := w.startOn(day, loc); !s.IsZero() && !s.After(at) {
			return s
		}
	}
	return time.Time{}
}

// startOn is the window's start on the local day of day, or zero when it does not run that day.
// A start that does not exist that day (a daylight-saving gap) moves forward, as time.Date does.
func (w Window) startOn(day time.Time, loc *time.Location) time.Time {
	if !slices.Contains(w.Weekdays, weekdayNames[day.Weekday()]) {
		return time.Time{}
	}
	h, _ := strconv.Atoi(w.LocalStart[:2])
	m, _ := strconv.Atoi(w.LocalStart[3:])
	return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
}

// runsMost bounds Runs: a window every few minutes over a long range would otherwise be a list
// nobody reads.
const runsMost = 500

// Runs lists the stretches of w that overlap [from, to), oldest first (spec 043: a chart draws
// them). A recurring window is expanded from its current definition, so a window that was edited
// or deleted has no past of its own.
func (w Window) Runs(from, to time.Time, loc *time.Location) []Run {
	switch w.Kind {
	case MaintSwitch, MaintOnce:
		if w.StartsAt == nil || !w.StartsAt.Before(to) || (w.EndsAt != nil && !w.EndsAt.After(from)) {
			return nil
		}
		return []Run{{StartsAt: *w.StartsAt, EndsAt: w.EndsAt}}
	}
	dur := time.Duration(w.DurationS) * time.Second
	var out []Run
	for at := from.Add(-dur - time.Second); len(out) < runsMost; {
		s := w.NextStart(at, loc)
		if s == nil || !s.Before(to) {
			break
		}
		end := s.Add(dur)
		if end.After(from) {
			out = append(out, Run{StartsAt: *s, EndsAt: &end})
		}
		at = *s
	}
	return out
}

// NextStart is when the window next starts after at, or nil when it never will.
func (w Window) NextStart(at time.Time, loc *time.Location) *time.Time {
	switch w.Kind {
	case MaintOnce:
		if w.StartsAt != nil && w.StartsAt.After(at) {
			return w.StartsAt
		}
	case MaintWeekly:
		local := at.In(loc)
		for ahead := 0; ahead <= 8; ahead++ {
			if s := w.startOn(local.AddDate(0, 0, ahead), loc); !s.IsZero() && s.After(at) {
				return &s
			}
		}
	case MaintMonthly:
		local := at.In(loc)
		for ahead := 0; ahead <= 2; ahead++ {
			if s := w.monthStart(local.AddDate(0, ahead, 1-local.Day()), loc); !s.IsZero() && s.After(at) {
				return &s
			}
		}
	case MaintCron:
		if spec, err := parseCron(w.Cron); err == nil {
			if s := spec.next(at, loc); !s.IsZero() {
				return &s
			}
		}
	}
	return nil
}

func validateWindow(w *Window, now time.Time) error {
	if !strings.HasPrefix(w.Object, "host:") && !strings.HasPrefix(w.Object, "check:") {
		return &FieldError{Field: "object", Code: "invalid_object"}
	}
	switch w.Kind {
	case MaintSwitch:
		if w.StartsAt == nil {
			t := now
			w.StartsAt = &t
		}
		w.Weekdays, w.LocalStart, w.DurationS, w.MonthDay, w.MonthWeek, w.MonthWday, w.Cron = nil, "", 0, 0, 0, "", ""
	case MaintOnce:
		if w.StartsAt == nil || w.EndsAt == nil || !w.EndsAt.After(*w.StartsAt) {
			return &FieldError{Field: "ends_at", Code: "window_order"}
		}
		w.Weekdays, w.LocalStart, w.DurationS, w.MonthDay, w.MonthWeek, w.MonthWday, w.Cron = nil, "", 0, 0, 0, "", ""
	case MaintWeekly:
		if len(w.Weekdays) == 0 {
			return &FieldError{Field: "weekdays", Code: "weekdays_required"}
		}
		for _, d := range w.Weekdays {
			if !slices.Contains(weekdayNames, d) {
				return &FieldError{Field: "weekdays", Code: "invalid_choice", Params: map[string]any{"field": "weekdays", "allowed": strings.Join(weekdayNames, ", ")}}
			}
		}
		if !localTime.MatchString(w.LocalStart) {
			return &FieldError{Field: "local_start", Code: "invalid_local_time"}
		}
		if w.DurationS < 60 || w.DurationS > int64(maxRecurring.Seconds()) {
			return outOfRange("duration_s", 60, int64(maxRecurring.Seconds()))
		}
		w.StartsAt, w.EndsAt, w.MonthDay, w.MonthWeek, w.MonthWday, w.Cron = nil, nil, 0, 0, "", ""
	case MaintMonthly:
		switch {
		case w.MonthDay != 0 && w.MonthWeek == 0:
			if w.MonthDay < 1 || w.MonthDay > 31 {
				return outOfRange("month_day", 1, 31)
			}
			w.MonthWday = ""
		case w.MonthDay == 0 && w.MonthWeek != 0:
			if w.MonthWeek < 1 || w.MonthWeek > 5 {
				return outOfRange("month_week", 1, 5)
			}
			if !slices.Contains(weekdayNames, w.MonthWday) {
				return &FieldError{Field: "month_weekday", Code: "invalid_choice", Params: map[string]any{"field": "month_weekday", "allowed": strings.Join(weekdayNames, ", ")}}
			}
		default:
			return &FieldError{Field: "month_day", Code: "monthly_day_or_week"}
		}
		if !localTime.MatchString(w.LocalStart) {
			return &FieldError{Field: "local_start", Code: "invalid_local_time"}
		}
		if w.DurationS < 60 || w.DurationS > int64(maxRecurring.Seconds()) {
			return outOfRange("duration_s", 60, int64(maxRecurring.Seconds()))
		}
		w.StartsAt, w.EndsAt, w.Weekdays, w.Cron = nil, nil, nil, ""
	case MaintCron:
		if _, err := parseCron(w.Cron); err != nil {
			return &FieldError{Field: "cron", Code: "invalid_cron"}
		}
		if w.DurationS < 60 || w.DurationS > int64(maxRecurring.Seconds()) {
			return outOfRange("duration_s", 60, int64(maxRecurring.Seconds()))
		}
		w.StartsAt, w.EndsAt, w.Weekdays, w.LocalStart, w.MonthDay, w.MonthWeek, w.MonthWday = nil, nil, nil, "", 0, 0, ""
	default:
		return &FieldError{Field: "kind", Code: "invalid_choice", Params: map[string]any{"field": "kind", "allowed": "switch, once, weekly, monthly, cron"}}
	}
	if len(w.Note) > 500 {
		return &FieldError{Field: "note", Code: "out_of_range", Params: map[string]any{"min": 0, "max": 500}}
	}
	return nil
}

func mask(days []string) int64 {
	var m int64
	for i, d := range weekdayNames {
		if slices.Contains(days, d) {
			m |= 1 << i
		}
	}
	return m
}

func unmask(m int64) []string {
	var out []string
	for i, d := range weekdayNames {
		if m&(1<<i) != 0 {
			out = append(out, d)
		}
	}
	return out
}

// Windows holds the maintenance windows, cached in memory for the engine, which asks for every
// result whether an object is in maintenance.
type Windows struct {
	db    *db.DB
	store *Store
	loc   func() *time.Location

	mu    sync.RWMutex
	cache map[string][]Window // object → windows
}

// NewWindows returns the maintenance store. loc gives the configured time zone.
func NewWindows(s *Store, loc func() *time.Location) *Windows {
	return &Windows{db: s.db, store: s, loc: loc, cache: map[string][]Window{}}
}

// Active reports whether key has an active window of its own (incident.Maintenance).
func (m *Windows) Active(key string, at time.Time) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ws := m.cache[key]
	if len(ws) == 0 {
		return false
	}
	loc := m.loc()
	for _, w := range ws {
		if w.Active(at, loc) {
			return true
		}
	}
	return false
}

// Load reads every window into the cache; call it at start and after every change.
func (m *Windows) Load(ctx context.Context) error {
	ws, err := m.List(ctx)
	if err != nil {
		return err
	}
	cache := map[string][]Window{}
	for _, w := range ws {
		if w.Kind == MaintCron {
			if spec, err := parseCron(w.Cron); err == nil {
				w.spec = spec
			}
		}
		cache[w.Object] = append(cache[w.Object], w)
	}
	m.mu.Lock()
	m.cache = cache
	m.mu.Unlock()
	return nil
}

// objectExists checks that a maintenance object names an existing host or check.
func (m *Windows) objectExists(ctx context.Context, q querier, object string) error {
	kind, id, _ := strings.Cut(object, ":")
	var n int
	var err error
	switch kind {
	case "host":
		err = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM hosts WHERE name = ?`, id).Scan(&n)
	case "check":
		err = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM checks WHERE id = ?`, id).Scan(&n)
	}
	if err != nil {
		return err
	}
	if n == 0 {
		return &FieldError{Field: "object", Code: "invalid_object"}
	}
	return nil
}

// Run is one stretch of a window; an open-ended switch has no end.
type Run struct {
	StartsAt time.Time  `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
}

// previewDays and previewMost bound a preview: every run in the next month, for the calendar,
// and never more than a daily window's.
const (
	previewDays = 31
	previewMost = 64
)

// Preview checks w as Create would and answers, in the windows' time zone, its next n runs from
// now and every run in the next 31 days, without storing it (spec 006, research R9): the screen
// shows them before saving, and its calendar shows the month.
func (m *Windows) Preview(ctx context.Context, w Window, n int) ([]Run, error) {
	now := m.store.clock.Now()
	if err := validateWindow(&w, now); err != nil {
		return nil, err
	}
	if err := m.objectExists(ctx, m.db.Read(), w.Object); err != nil {
		return nil, err
	}
	out := []Run{}
	switch w.Kind {
	case MaintSwitch, MaintOnce:
		if w.EndsAt == nil || w.EndsAt.After(now) {
			out = append(out, Run{StartsAt: *w.StartsAt, EndsAt: w.EndsAt})
		}
		return out, nil
	}
	loc := m.Location()
	month := now.AddDate(0, 0, previewDays)
	for at := now; len(out) < previewMost; {
		s := w.NextStart(at, loc)
		if s == nil || len(out) >= n && s.After(month) {
			break
		}
		end := s.Add(time.Duration(w.DurationS) * time.Second)
		out = append(out, Run{StartsAt: s.In(loc), EndsAt: &end})
		at = *s
	}
	for i := range out {
		if out[i].EndsAt != nil {
			e := out[i].EndsAt.In(loc)
			out[i].EndsAt = &e
		}
	}
	return out, nil
}

// Create stores a new window.
func (m *Windows) Create(ctx context.Context, w Window) (Window, error) {
	var id int64
	err := m.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = m.CreateTx(ctx, tx, w)
		return err
	})
	if err != nil {
		return Window{}, err
	}
	if err := m.Load(ctx); err != nil {
		return Window{}, err
	}
	return m.Get(ctx, id)
}

// CreateTx is Create inside the caller's transaction; the caller reloads the cache.
func (m *Windows) CreateTx(ctx context.Context, tx *sql.Tx, w Window) (int64, error) {
	now := m.store.clock.Now()
	if err := validateWindow(&w, now); err != nil {
		return 0, err
	}
	if err := m.objectExists(ctx, tx, w.Object); err != nil {
		return 0, err
	}
	ts := db.FormatTime(now)
	res, err := tx.ExecContext(ctx, `INSERT INTO maintenance (object, kind, starts_at, ends_at, weekdays, month_day,
		month_week, month_wday, cron, local_start, duration_s, note, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, 0), ?, ?, ?, ?)`,
		w.Object, w.Kind, optTime(w.StartsAt), optTime(w.EndsAt), mask(w.Weekdays), w.MonthDay, w.MonthWeek, w.MonthWday,
		w.Cron, w.LocalStart, w.DurationS, w.Note, w.CreatedBy, ts, ts)
	if err != nil {
		return 0, fmt.Errorf("inventory: create window: %w", err)
	}
	return res.LastInsertId()
}

// Update replaces a window whose version is still w.Version. Its object cannot change.
func (m *Windows) Update(ctx context.Context, w Window) (Window, error) {
	err := m.db.Write(ctx, func(tx *sql.Tx) error {
		cur, err := m.get(ctx, tx, w.ID)
		if err != nil {
			return err
		}
		w.Object, w.CreatedBy = cur.Object, cur.CreatedBy
		if err := validateWindow(&w, m.store.clock.Now()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE maintenance SET kind = ?, starts_at = ?, ends_at = ?, weekdays = ?,
			month_day = NULLIF(?, 0), month_week = NULLIF(?, 0), month_wday = NULLIF(?, ''), cron = NULLIF(?, ''),
			local_start = NULLIF(?, ''), duration_s = NULLIF(?, 0), note = ?, version = version + 1, updated_at = ?
			WHERE id = ? AND version = ?`, w.Kind, optTime(w.StartsAt), optTime(w.EndsAt), mask(w.Weekdays), w.MonthDay,
			w.MonthWeek, w.MonthWday, w.Cron, w.LocalStart, w.DurationS, w.Note, db.FormatTime(m.store.clock.Now()), w.ID, w.Version)
		if err != nil {
			return fmt.Errorf("inventory: update window: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
	if err != nil {
		return Window{}, err
	}
	if err := m.Load(ctx); err != nil {
		return Window{}, err
	}
	return m.Get(ctx, w.ID)
}

// Delete removes a window whose version is still version; its maintenance ends at once.
func (m *Windows) Delete(ctx context.Context, id, version int64) error {
	err := m.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := m.get(ctx, tx, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE id = ? AND version = ?`, id, version)
		if err != nil {
			return fmt.Errorf("inventory: delete window: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
	if err != nil {
		return err
	}
	return m.Load(ctx)
}

func optTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return db.FormatTime(*t)
}

const windowColumns = `id, object, kind, starts_at, ends_at, weekdays, IFNULL(month_day, 0), IFNULL(month_week, 0),
	IFNULL(month_wday, ''), IFNULL(cron, ''), IFNULL(local_start, ''), IFNULL(duration_s, 0), note, created_by, version`

// Get returns one window.
func (m *Windows) Get(ctx context.Context, id int64) (Window, error) {
	return m.get(ctx, m.db.Read(), id)
}

func (m *Windows) get(ctx context.Context, q querier, id int64) (Window, error) {
	w, err := scanWindow(q.QueryRowContext(ctx, `SELECT `+windowColumns+` FROM maintenance WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Window{}, ErrNotFound
	}
	return w, err
}

func scanWindow(row interface{ Scan(...any) error }) (Window, error) {
	var w Window
	var starts, ends sql.NullString
	var days int64
	if err := row.Scan(&w.ID, &w.Object, &w.Kind, &starts, &ends, &days, &w.MonthDay, &w.MonthWeek, &w.MonthWday,
		&w.Cron, &w.LocalStart, &w.DurationS, &w.Note, &w.CreatedBy, &w.Version); err != nil {
		return w, err
	}
	for _, p := range []struct {
		s   sql.NullString
		dst **time.Time
	}{{starts, &w.StartsAt}, {ends, &w.EndsAt}} {
		if p.s.Valid {
			t, err := db.ParseTime(p.s.String)
			if err != nil {
				return w, err
			}
			*p.dst = &t
		}
	}
	w.Weekdays = unmask(days)
	return w, nil
}

// List returns every window, oldest first.
func (m *Windows) List(ctx context.Context) ([]Window, error) {
	rows, err := m.db.Read().QueryContext(ctx, `SELECT `+windowColumns+` FROM maintenance ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("inventory: list windows: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Window{}
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Location is the time zone weekly windows are expanded in.
func (m *Windows) Location() *time.Location { return m.loc() }
