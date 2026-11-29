// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// cronSpec is a parsed five-field cron expression: minute, hour, day of month, month, weekday.
// It is the advanced way to repeat a maintenance window (clarification of 2026-10-14).
type cronSpec struct {
	minute, hour, dom, month, dow [64]bool
	domAny, dowAny                bool
}

var errCron = errors.New("invalid cron expression")

// parseCron reads "m h dom mon dow" with *, lists, ranges and steps. Weekday 7 is Sunday too.
func parseCron(expr string) (*cronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, errCron
	}
	c := &cronSpec{}
	limits := []struct {
		set      *[64]bool
		lo, hi   int
		anyFlag  *bool
		weekdays bool
	}{
		{&c.minute, 0, 59, nil, false}, {&c.hour, 0, 23, nil, false}, {&c.dom, 1, 31, &c.domAny, false},
		{&c.month, 1, 12, nil, false}, {&c.dow, 0, 7, &c.dowAny, true},
	}
	for i, f := range fields {
		l := limits[i]
		if l.anyFlag != nil {
			*l.anyFlag = f == "*"
		}
		for _, part := range strings.Split(f, ",") {
			rng, stepText, hasStep := strings.Cut(part, "/")
			step := 1
			if hasStep {
				n, err := strconv.Atoi(stepText)
				if err != nil || n < 1 {
					return nil, errCron
				}
				step = n
			}
			lo, hi := l.lo, l.hi
			if rng != "*" {
				a, b, isRange := strings.Cut(rng, "-")
				x, err := strconv.Atoi(a)
				if err != nil {
					return nil, errCron
				}
				lo, hi = x, x
				if isRange {
					if hi, err = strconv.Atoi(b); err != nil {
						return nil, errCron
					}
				} else if hasStep {
					hi = l.hi
				}
			}
			if lo < l.lo || hi > l.hi || lo > hi {
				return nil, errCron
			}
			for v := lo; v <= hi; v += step {
				idx := v
				if l.weekdays && v == 7 {
					idx = 0
				}
				l.set[idx] = true
			}
		}
	}
	return c, nil
}

// dayMatches applies cron's rule: when both day of month and weekday are restricted, either one
// matching is enough.
func (c *cronSpec) dayMatches(t time.Time) bool {
	dom, dow := c.dom[t.Day()], c.dow[int(t.Weekday())]
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dow
	case c.dowAny:
		return dom
	}
	return dom || dow
}

// last returns the latest matching minute at or before at, looking back at most window, or zero.
// It walks days, then hours, then minutes, so it is quick even for a week.
func (c *cronSpec) last(at time.Time, loc *time.Location, window time.Duration) time.Time {
	local := at.In(loc)
	earliest := at.Add(-window)
	for back := 0; back <= int(window/(24*time.Hour))+1; back++ {
		day := local.AddDate(0, 0, -back)
		if !c.month[int(day.Month())] || !c.dayMatches(day) {
			continue
		}
		for h := 23; h >= 0; h-- {
			if !c.hour[h] {
				continue
			}
			for m := 59; m >= 0; m-- {
				if !c.minute[m] {
					continue
				}
				t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc)
				if t.After(at) {
					continue
				}
				if t.Before(earliest) {
					return time.Time{}
				}
				return t
			}
		}
	}
	return time.Time{}
}

// next returns the first matching minute after at, within a year, or zero.
func (c *cronSpec) next(at time.Time, loc *time.Location) time.Time {
	local := at.In(loc)
	for ahead := 0; ahead <= 366; ahead++ {
		day := local.AddDate(0, 0, ahead)
		if !c.month[int(day.Month())] || !c.dayMatches(day) {
			continue
		}
		for h := 0; h < 24; h++ {
			if !c.hour[h] {
				continue
			}
			for m := 0; m < 60; m++ {
				if !c.minute[m] {
					continue
				}
				if t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, loc); t.After(at) {
					return t
				}
			}
		}
	}
	return time.Time{}
}
