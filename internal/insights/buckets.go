// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import "time"

// hourlyMax is the longest period bucketed by hour; longer ones are bucketed by day (FR-003).
const hourlyMax = 48 * time.Hour

// buckets turns instants into bucket keys in one time zone (research R8).
type buckets struct {
	loc    *time.Location
	hourly bool
	keys   []string // every bucket of the period, in order
}

func newBuckets(from, to time.Time, loc *time.Location) buckets {
	b := buckets{loc: loc, hourly: to.Sub(from) <= hourlyMax}
	seen := map[string]bool{}
	for t := b.start(from); t.Before(to); t = b.next(t) {
		if k := b.key(t); !seen[k] { // a repeated hour when clocks go back is one bucket
			seen[k] = true
			b.keys = append(b.keys, k)
		}
	}
	return b
}

func (b buckets) granularity() string {
	if b.hourly {
		return "hour"
	}
	return "day"
}

// start is the beginning of the bucket holding t.
func (b buckets) start(t time.Time) time.Time {
	l := t.In(b.loc)
	if b.hourly {
		return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), 0, 0, 0, b.loc)
	}
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, b.loc)
}

// next is the start of the bucket after the one starting at t: calendar days, so a day of 23 or
// 25 hours is still one bucket.
func (b buckets) next(t time.Time) time.Time {
	if b.hourly {
		return t.Add(time.Hour)
	}
	l := t.In(b.loc)
	return time.Date(l.Year(), l.Month(), l.Day()+1, 0, 0, 0, 0, b.loc)
}

func (b buckets) key(t time.Time) string {
	if b.hourly {
		return t.In(b.loc).Format("2006-01-02T15:00")
	}
	return t.In(b.loc).Format("2006-01-02")
}

// hourOf and weekdayOf place an instant in the zone's hour of day and week, Monday first.
func (b buckets) hourOf(t time.Time) int    { return t.In(b.loc).Hour() }
func (b buckets) weekdayOf(t time.Time) int { return (int(t.In(b.loc).Weekday()) + 6) % 7 }
