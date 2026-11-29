// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"regexp"
	"time"
)

// Spec 060: a weekly rotation. Who is on call is a function of the instant, the schedule's time
// zone, its weekly hand-over and the day the rotation started on; nothing is stored per week.

var (
	handoverPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	datePattern     = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

const dateLayout = "2006-01-02"

// Shift is one stretch of a rotation: the member on call (an index into the members) from Start to
// End, the next hand-over.
type Shift struct {
	Member int       `json:"member"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}

// rotation is the timing of a schedule, apart from who is in it.
type rotation struct {
	Timezone string
	Weekday  int // 0 Sunday to 6
	Handover string
	StartsOn string
	Size     int // how many members
}

func parseHandover(s string) (hh, mm int, ok bool) {
	m := handoverPattern.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	return int(m[1][0]-'0')*10 + int(m[1][1]-'0'), int(m[2][0]-'0')*10 + int(m[2][1]-'0'), true
}

// latestHandover is the last hand-over at or before t, in loc.
func latestHandover(loc *time.Location, weekday, hh, mm int, t time.Time) time.Time {
	local := t.In(loc)
	y, m, d := local.Date()
	back := (int(local.Weekday()) - weekday + 7) % 7
	start := time.Date(y, m, d-back, hh, mm, 0, 0, loc)
	if start.After(t) {
		start = time.Date(y, m, d-back-7, hh, mm, 0, 0, loc)
	}
	return start
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// At returns the shift that covers t. False when the rotation cannot be worked out (no members, a
// zone or time that does not parse): the caller then falls back, never guesses.
func (r rotation) At(t time.Time) (Shift, bool) {
	if r.Size <= 0 {
		return Shift{}, false
	}
	loc, err := time.LoadLocation(r.Timezone)
	hh, mm, ok := parseHandover(r.Handover)
	if err != nil || !ok {
		return Shift{}, false
	}
	on, err := time.Parse(dateLayout, r.StartsOn)
	if err != nil {
		return Shift{}, false
	}
	// The first hand-over on or after the start date; member 0 begins then.
	first := on.AddDate(0, 0, (r.Weekday-int(on.Weekday())+7)%7)
	start := latestHandover(loc, r.Weekday, hh, mm, t)
	sy, sm, sd := start.Date()
	days := int(time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC).Sub(first) / (24 * time.Hour))
	weeks := floorDiv(days, 7)
	member := ((weeks % r.Size) + r.Size) % r.Size
	return Shift{Member: member, Start: start, End: time.Date(sy, sm, sd+7, hh, mm, 0, 0, loc)}, true
}

func (sc Schedule) rotation() rotation {
	return rotation{Timezone: sc.Timezone, Weekday: sc.Weekday, Handover: sc.Handover, StartsOn: sc.StartsOn, Size: len(sc.Members)}
}

// At is the shift of the schedule that covers t.
func (sc Schedule) At(t time.Time) (Shift, bool) { return sc.rotation().At(t) }

// Next is the shift after the one that covers t.
func (sc Schedule) Next(t time.Time) (Shift, bool) {
	cur, ok := sc.At(t)
	if !ok {
		return Shift{}, false
	}
	return sc.At(cur.End)
}
