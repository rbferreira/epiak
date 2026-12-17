// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"time"

	"github.com/rbferreira/epiak/internal/notebook"
)

// Settings are what the clock needs of the learning mode's settings.
type Settings struct {
	On      bool
	Hour    int          // 0 to 23, in the installation's zone
	Weekday time.Weekday // of the general study
	Since   time.Time    // when the mode was last turned on: no night is owed from before it
}

// Default is 03:00, and the general study on Sunday (ADR-0024).
var Default = Settings{Hour: 3, Weekday: time.Sunday}

// Late is how long after its hour a night still runs, when Epiak was off at the hour.
const Late = 3 * time.Hour

// What the clock decides.
const (
	Wait = "wait" // nothing until Next
	Run  = "run"  // study now: Kind, for Due
	Miss = "miss" // write down that the night of Due did not run, and Why
)

// Kinds of a night.
const (
	KindNight   = "night"
	KindGeneral = "general"
	KindNow     = "now" // a general study a person asked for: it does not move the schedule
)

// lookBack is how many dates before the latest due one a missed night is still written down.
const lookBack = 7

// Decision is what to do now.
type Decision struct {
	Do   string
	Kind string
	Due  time.Time
	Why  string    // a miss: off (Epiak was off through that night) or late (back after Late)
	Next time.Time // a wait: when the next night is due
}

// Decide says, from the settings, the zone, now and the nights recorded (newest first, as
// notebook.Recent gives them), what the schedule asks; called again after each run or miss, until it
// waits. A night is for a date of the zone, due at the hour on that date; a date with a night
// recorded, run or missed, never gets another, whatever the clock, the zone or the hour did since.
// The latest due night runs up to Late after its hour, or is missed, late; the dates between the
// last one recorded and it, within lookBack, are missed, off. Before any night was recorded, nothing
// earlier than the first is written down.
func Decide(s Settings, loc *time.Location, now time.Time, past []notebook.Recorded) Decision {
	now = now.In(loc)
	today := date(now)
	due := at(s.Hour, today, loc)
	if now.Before(due) {
		due = at(s.Hour, today.AddDate(0, 0, -1), loc)
	}
	day := date(due)
	next := Decision{Do: Wait, Next: at(s.Hour, day.AddDate(0, 0, 1), loc)}
	if !s.On || due.Before(s.Since) {
		return next
	}
	if last, ok := lastDate(past, loc); ok {
		if day.Before(last) { // the clock stepped back: what it shows was settled already
			return next
		}
		for c := maxDate(last.AddDate(0, 0, 1), day.AddDate(0, 0, -lookBack)); c.Before(day); c = c.AddDate(0, 0, 1) {
			if !recorded(past, c, loc) && !at(s.Hour, c, loc).Before(s.Since) {
				return Decision{Do: Miss, Kind: kindOf(s, c, past, loc), Due: at(s.Hour, c, loc), Why: "off"}
			}
		}
	}
	switch {
	case recorded(past, day, loc):
		return next
	case now.Sub(due) <= Late:
		return Decision{Do: Run, Kind: kindOf(s, day, past, loc), Due: due}
	case len(past) == 0: // never studied: the first night is the next one
		return next
	}
	return Decision{Do: Miss, Kind: kindOf(s, day, past, loc), Due: due, Why: "late"}
}

// lastDate is the latest date a recorded night was for.
func lastDate(past []notebook.Recorded, loc *time.Location) (time.Time, bool) {
	var last time.Time
	ok := false
	for _, r := range past {
		if d := date(r.DueAt.In(loc)); !r.DueAt.IsZero() && (!ok || d.After(last)) {
			last, ok = d, true
		}
	}
	return last, ok
}

func maxDate(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// date is the date of t in its zone, as midnight UTC: a value that compares and steps by whole days.
func date(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// at is the hour of a date in the zone. An hour that does not exist that date (the jump forward), or
// that happens twice, is one moment within an hour of the jump, the same every time: one night.
func at(hour int, day time.Time, loc *time.Location) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, loc)
}

func recorded(past []notebook.Recorded, day time.Time, loc *time.Location) bool {
	for _, r := range past {
		if !r.DueAt.IsZero() && date(r.DueAt.In(loc)).Equal(day) {
			return true
		}
	}
	return false
}

// kindOf: general on its weekday, and on every later night until a general one ran since that day.
func kindOf(s Settings, day time.Time, past []notebook.Recorded, loc *time.Location) string {
	back := (int(day.Weekday()) - int(s.Weekday) + 7) % 7
	if back == 0 {
		return KindGeneral
	}
	since := day.AddDate(0, 0, -back)
	for _, r := range past {
		if r.Kind == KindGeneral && r.State != notebook.Missed && !r.DueAt.IsZero() && !date(r.DueAt.In(loc)).Before(since) {
			return KindNight
		}
	}
	return KindGeneral
}

// Since is when the last night that ended ended: a night studies what changed after it. Zero when
// none did. One that failed wrote nothing, so what it was given is studied again.
func Since(past []notebook.Recorded) time.Time {
	for _, r := range past {
		if r.State != notebook.Missed && r.State != notebook.Failed && r.State != "running" && !r.EndedAt.IsZero() {
			return r.EndedAt
		}
	}
	return time.Time{}
}
