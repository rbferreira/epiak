// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 080: quiet hours. A channel may be quiet for a daily window, in Epiak's time zone: the
// incident messages below a severity are held while it lasts, and sent in one digest after it.

// Quiet is a channel's quiet hours. A window starts at From on each day of Days (every day when
// empty) and ends at To, the next day when To is not later than From.
type Quiet struct {
	From       string `json:"from" yaml:"from"`
	To         string `json:"to" yaml:"to"`
	Days       []int  `json:"days" yaml:"days,omitempty"` // 0 Sunday to 6: the day the window starts on
	AlwaysFrom string `json:"always_from" yaml:"always_from,omitempty"`
}

// Severities that can be the line. Info is never announced, so a line at medium would hold nothing.
var quietLines = []string{inventory.Critical, inventory.High}

// sevRank orders severities, higher is more serious.
func sevRank(s string) int {
	switch s {
	case inventory.Critical:
		return 3
	case inventory.High:
		return 2
	case inventory.Medium:
		return 1
	}
	return 0
}

// line is the lowest severity that still goes through during the window.
func (q Quiet) line() string {
	if q.AlwaysFrom == "" {
		return inventory.Critical
	}
	return q.AlwaysFrom
}

// Holds says whether a message of this severity is held while the window is active.
func (q Quiet) Holds(severity string) bool { return sevRank(severity) < sevRank(q.line()) }

// normalize fills the defaults and checks q; the error is a field error of "quiet_hours".
func (q *Quiet) normalize() error {
	fh, fm, ok := parseHandover(q.From)
	if !ok {
		return fieldErr("quiet_hours.from", "invalid_quiet_time")
	}
	th, tm, ok := parseHandover(q.To)
	if !ok {
		return fieldErr("quiet_hours.to", "invalid_quiet_time")
	}
	if fh == th && fm == tm {
		return fieldErr("quiet_hours.to", "invalid_quiet_time")
	}
	for _, d := range q.Days {
		if d < 0 || d > 6 {
			return fieldErr("quiet_hours.days", "invalid_quiet_days")
		}
	}
	days := slices.Clone(q.Days)
	slices.Sort(days)
	q.Days = slices.Compact(days)
	if len(q.Days) == 7 {
		q.Days = []int{} // every day, said once
	}
	if q.Days == nil {
		q.Days = []int{}
	}
	if q.AlwaysFrom == "" {
		q.AlwaysFrom = inventory.Critical
	}
	if !slices.Contains(quietLines, q.AlwaysFrom) {
		return fieldErr("quiet_hours.always_from", "invalid_choice", "field", "always_from", "allowed", "critical, high")
	}
	return nil
}

// windowOn is the window that starts on the calendar day of t's date in loc, or false when that
// weekday is not one of Days. Built from calendar dates, so a daylight-saving change moves the
// instants and the window still starts and ends at the wall times.
//
// The policy for the two odd days (spec 080): a window is one stretch of time, from the first moment
// the wall clock reads From to the last moment it reads To. When the clocks go back and an hour is
// repeated, a window that touches the repeated hour is therefore never shorter than the clock says;
// when the clocks go forward and a time falls in the skipped hour, it means the moment the clock
// jumps (a From in the gap starts when the hour is over, a To in the gap ends when it begins).
func (q Quiet) windowOn(y int, m time.Month, d int, loc *time.Location) (start, end time.Time, ok bool) {
	fh, fm, _ := parseHandover(q.From)
	th, tm, _ := parseHandover(q.To)
	start = wallTime(y, m, d, fh, fm, loc, false)
	if len(q.Days) > 0 && !slices.Contains(q.Days, int(time.Date(y, m, d, 12, 0, 0, 0, loc).Weekday())) {
		return time.Time{}, time.Time{}, false
	}
	endDay := d
	if th*60+tm <= fh*60+fm {
		endDay = d + 1
	}
	return start, wallTime(y, m, endDay, th, tm, loc, true), true
}

// wallTime is the instant the wall clock of loc reads h:min on the date. Read twice (the clocks
// went back) it is the first time, or the last when last is set; never read (the clocks went
// forward past it) it is the moment the clock jumped.
func wallTime(y int, m time.Month, d, h, min int, loc *time.Location, last bool) time.Time {
	ry, rm, rd := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Date() // the date, as the calendar writes it
	reads := func(c time.Time) bool {
		c = c.In(loc)
		cy, cm, cd := c.Date()
		return cy == ry && cm == rm && cd == rd && c.Hour() == h && c.Minute() == min
	}
	t := time.Date(y, m, d, h, min, 0, 0, loc)
	if !reads(t) {
		// The clock never read it. Go resolves it to one side of the jump or the other, so the
		// jump is the edge of t's zone that is within a day of t.
		lo, hi := t.ZoneBounds()
		for _, edge := range []time.Time{lo, hi} {
			if !edge.IsZero() && edge.Sub(t).Abs() <= 24*time.Hour {
				return edge
			}
		}
		return t
	}
	best := t
	for _, off := range []time.Duration{-time.Hour, -30 * time.Minute, 30 * time.Minute, time.Hour} {
		if c := t.Add(off); reads(c) && (last && c.After(best) || !last && c.Before(best)) {
			best = c
		}
	}
	return best
}

// Window is the quiet window that contains t, as [start, end), or false when t is not quiet.
func (q Quiet) Window(t time.Time, loc *time.Location) (start, end time.Time, ok bool) {
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	y, m, d := local.Date()
	// The window that started yesterday may still be on; today's may have started.
	for _, back := range []int{1, 0} {
		s, e, has := q.windowOn(y, m, d-back, loc)
		if has && !t.Before(s) && t.Before(e) {
			return s, e, true
		}
	}
	return time.Time{}, time.Time{}, false
}

// Active says whether t is inside a quiet window.
func (q Quiet) Active(t time.Time, loc *time.Location) bool {
	_, _, ok := q.Window(t, loc)
	return ok
}
