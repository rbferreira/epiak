// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package healthreport builds the health report of a period and the weekly check-up (spec 044),
// on a schedule the administrator chooses, keeps them as pages and hands the message to the
// notification service. Off by default; every figure comes from what Epiak already stores.
package healthreport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Periods of the report.
const (
	Daily   = "daily"
	Weekly  = "weekly"
	Monthly = "monthly"
)

// Kinds of a kept page.
const (
	KindReport  = "report"
	KindCheckup = "checkup"
)

// Errors for the API layer.
var ErrVersionConflict = errors.New("healthreport: changed by someone else")

// FieldError is a value refused, with the field and a catalog code (locales/).
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("healthreport: %s: %s", e.Field, e.Code) }

func fieldErr(field, code string, params map[string]any) error {
	return &FieldError{Field: field, Code: code, Params: params}
}

// ReportSettings are the settings of the health report.
type ReportSettings struct {
	Enabled        bool     `json:"enabled"`
	Period         string   `json:"period"`
	Time           string   `json:"time"`      // HH:MM in Epiak's time zone
	Weekday        int      `json:"weekday"`   // weekly: Sunday is 0
	MonthDay       int      `json:"month_day"` // monthly: 1 to 28
	Channel        string   `json:"channel"`   // a channel's name; empty keeps the report as a page only
	ExcludeHosts   []string `json:"exclude_hosts"`
	ExcludeLabels  []string `json:"exclude_labels"` // key=value
	IncludeCheckup bool     `json:"include_checkup"`
}

// CheckupSettings are the settings of the weekly check-up, which is sent on Mondays.
type CheckupSettings struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
	Channel string `json:"channel"`
}

// Settings are both, as the API shows them.
type Settings struct {
	Report  ReportSettings  `json:"report"`
	Checkup CheckupSettings `json:"checkup"`
	Version int64           `json:"version"`
}

// Default is what a new installation has: both off.
func Default() Settings {
	return Settings{
		Report:  ReportSettings{Period: Weekly, Time: "08:00", Weekday: 1, MonthDay: 1, ExcludeHosts: []string{}, ExcludeLabels: []string{}, IncludeCheckup: true},
		Checkup: CheckupSettings{Time: "08:00"},
		Version: 1,
	}
}

const (
	maxExclusions = 200
	maxExclLen    = 200
)

// ParseClock reads HH:MM.
func ParseClock(s string) (h, m int, ok bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// Validate cleans and checks the settings (channels are checked by the store, which can look them
// up). Exclusions are trimmed, and duplicates and empty entries dropped.
func (s *Settings) Validate() error {
	r := &s.Report
	switch r.Period {
	case Daily, Weekly, Monthly:
	default:
		return fieldErr("report.period", "invalid_choice", map[string]any{"allowed": "daily, weekly, monthly"})
	}
	if _, _, ok := ParseClock(r.Time); !ok {
		return fieldErr("report.time", "hr_invalid_time", nil)
	}
	if _, _, ok := ParseClock(s.Checkup.Time); !ok {
		return fieldErr("checkup.time", "hr_invalid_time", nil)
	}
	if r.Weekday < 0 || r.Weekday > 6 {
		return fieldErr("report.weekday", "out_of_range", map[string]any{"min": 0, "max": 6})
	}
	if r.MonthDay < 1 || r.MonthDay > 28 {
		return fieldErr("report.month_day", "out_of_range", map[string]any{"min": 1, "max": 28})
	}
	var err error
	if r.ExcludeHosts, err = cleanList("report.exclude_hosts", r.ExcludeHosts, false); err != nil {
		return err
	}
	if r.ExcludeLabels, err = cleanList("report.exclude_labels", r.ExcludeLabels, true); err != nil {
		return err
	}
	r.Channel = strings.TrimSpace(r.Channel)
	s.Checkup.Channel = strings.TrimSpace(s.Checkup.Channel)
	return nil
}

func cleanList(field string, in []string, labels bool) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		if utf8.RuneCountInString(v) > maxExclLen {
			return nil, fieldErr(field, "hr_too_long", map[string]any{"max": maxExclLen})
		}
		if labels {
			if k, _, ok := strings.Cut(v, "="); !ok || strings.TrimSpace(k) == "" {
				return nil, fieldErr(field, "hr_invalid_label", map[string]any{"value": v})
			}
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) > maxExclusions {
		return nil, fieldErr(field, "hr_too_many", map[string]any{"max": maxExclusions})
	}
	return out, nil
}

// Store keeps the settings and the pages.
type Store struct {
	DB    *db.DB
	Clock clock.Clock
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// row is the stored settings with what the loop remembers.
type row struct {
	Settings
	reportChannel, checkupChannel int64
	reportSlot, checkupSlot       time.Time
}

func (s *Store) read(ctx context.Context, q querier) (row, error) {
	var r row
	var hosts, labels string
	var rc, cc sql.NullInt64
	var rs, cs sql.NullString
	err := q.QueryRowContext(ctx, `SELECT report_enabled, report_period, report_time, report_weekday, report_month_day, report_channel_id,
		exclude_hosts, exclude_labels, include_checkup, checkup_enabled, checkup_time, checkup_channel_id,
		report_last_slot, checkup_last_slot, version FROM health_report_settings WHERE id = 1`).Scan(
		&r.Report.Enabled, &r.Report.Period, &r.Report.Time, &r.Report.Weekday, &r.Report.MonthDay, &rc,
		&hosts, &labels, &r.Report.IncludeCheckup, &r.Checkup.Enabled, &r.Checkup.Time, &cc, &rs, &cs, &r.Version)
	if err != nil {
		return r, fmt.Errorf("healthreport: read settings: %w", err)
	}
	r.Report.ExcludeHosts, r.Report.ExcludeLabels = []string{}, []string{}
	_ = json.Unmarshal([]byte(hosts), &r.Report.ExcludeHosts)
	_ = json.Unmarshal([]byte(labels), &r.Report.ExcludeLabels)
	r.reportChannel, r.checkupChannel = rc.Int64, cc.Int64
	if rs.Valid {
		r.reportSlot, _ = db.ParseTime(rs.String)
	}
	if cs.Valid {
		r.checkupSlot, _ = db.ParseTime(cs.String)
	}
	return r, nil
}

func channelName(ctx context.Context, q querier, id int64) string {
	if id == 0 {
		return ""
	}
	var name string
	if q.QueryRowContext(ctx, `SELECT name FROM channels WHERE id = ?`, id).Scan(&name) != nil {
		return "" // the channel is gone: read as none
	}
	return name
}

func channelID(ctx context.Context, q querier, field, name string) (any, error) {
	if name == "" {
		return nil, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM channels WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fieldErr(field, "hr_unknown_channel", map[string]any{"name": name})
	}
	if err != nil {
		return nil, err
	}
	return id, nil
}

// Get returns the settings with the channels' names.
func (s *Store) Get(ctx context.Context) (Settings, error) {
	r, err := s.read(ctx, s.DB.Read())
	if err != nil {
		return Settings{}, err
	}
	out := r.Settings
	out.Report.Channel = channelName(ctx, s.DB.Read(), r.reportChannel)
	out.Checkup.Channel = channelName(ctx, s.DB.Read(), r.checkupChannel)
	return out, nil
}

// Put saves the settings (their current version). Switching a schedule on starts it from now: the
// slots before this moment are marked handled, so nothing is built for the past (FR-002).
func (s *Store) Put(ctx context.Context, in Settings, version int64) (Settings, error) {
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.PutTx(ctx, tx, in, version, "") }); err != nil {
		return Settings{}, err
	}
	return s.Get(ctx)
}

// PutTx is Put inside the caller's transaction, for the configuration import. by names who changed it.
func (s *Store) PutTx(ctx context.Context, tx *sql.Tx, in Settings, version int64, by string) error {
	if err := in.Validate(); err != nil {
		return err
	}
	cur, err := s.read(ctx, tx)
	if err != nil {
		return err
	}
	if cur.Version != version {
		return ErrVersionConflict
	}
	rc, err := channelID(ctx, tx, "report.channel", in.Report.Channel)
	if err != nil {
		return err
	}
	cc, err := channelID(ctx, tx, "checkup.channel", in.Checkup.Channel)
	if err != nil {
		return err
	}
	hosts, _ := json.Marshal(in.Report.ExcludeHosts)
	labels, _ := json.Marshal(in.Report.ExcludeLabels)
	now := s.Clock.Now()
	// A schedule that is switched on, or moved, starts now: the slots up to now are handled.
	reportSlot, checkupSlot := nullTime(cur.reportSlot), nullTime(cur.checkupSlot)
	loc := s.location(ctx, tx)
	if in.Report.Enabled && (!cur.Report.Enabled || scheduleChanged(cur.Report, in.Report)) {
		reportSlot = nullTime(LatestReport(now, in.Report, loc))
	}
	if in.Checkup.Enabled && (!cur.Checkup.Enabled || cur.Checkup.Time != in.Checkup.Time) {
		checkupSlot = nullTime(LatestCheckup(now, in.Checkup.Time, loc))
	}
	_, err = tx.ExecContext(ctx, `UPDATE health_report_settings SET report_enabled = ?, report_period = ?, report_time = ?,
		report_weekday = ?, report_month_day = ?, report_channel_id = ?, exclude_hosts = ?, exclude_labels = ?,
		include_checkup = ?, checkup_enabled = ?, checkup_time = ?, checkup_channel_id = ?, report_last_slot = ?,
		checkup_last_slot = ?, version = version + 1, updated_at = ?, updated_by = ? WHERE id = 1`,
		in.Report.Enabled, in.Report.Period, in.Report.Time, in.Report.Weekday, in.Report.MonthDay, rc, string(hosts), string(labels),
		in.Report.IncludeCheckup, in.Checkup.Enabled, in.Checkup.Time, cc, reportSlot, checkupSlot, db.FormatTime(now), by)
	return err
}

// RebaseTx moves the last slot handled by each schedule that is on to the latest one now, in the
// zone the settings hold. A slot is an instant, and the same clock time in another zone is another
// instant: left alone, a change of zone would shift or double one report (#506). The caller saves
// the zone first, in the same transaction.
func (s *Store) RebaseTx(ctx context.Context, tx *sql.Tx) error {
	cur, err := s.read(ctx, tx)
	if err != nil {
		return err
	}
	now, loc := s.Clock.Now(), s.location(ctx, tx)
	reportSlot, checkupSlot := nullTime(cur.reportSlot), nullTime(cur.checkupSlot)
	if cur.Report.Enabled {
		reportSlot = nullTime(LatestReport(now, cur.Report, loc))
	}
	if cur.Checkup.Enabled {
		checkupSlot = nullTime(LatestCheckup(now, cur.Checkup.Time, loc))
	}
	_, err = tx.ExecContext(ctx, `UPDATE health_report_settings SET report_last_slot = ?, checkup_last_slot = ? WHERE id = 1`, reportSlot, checkupSlot)
	return err
}

func scheduleChanged(a, b ReportSettings) bool {
	return a.Period != b.Period || a.Time != b.Time || a.Weekday != b.Weekday || a.MonthDay != b.MonthDay
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return db.FormatTime(t)
}

// location is Epiak's configured time zone, read from the settings row (the local zone when none).
func (s *Store) location(ctx context.Context, q querier) *time.Location {
	var name string
	_ = q.QueryRowContext(ctx, `SELECT timezone FROM settings WHERE id = 1`).Scan(&name)
	if name == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.Local
	}
	return loc
}

// markSlot stores the slot a loop has handled.
func (s *Store) markSlot(ctx context.Context, kind string, slot time.Time) error {
	col := "report_last_slot"
	if kind == KindCheckup {
		col = "checkup_last_slot"
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE health_report_settings SET `+col+` = ? WHERE id = 1`, db.FormatTime(slot))
		return err
	})
}
