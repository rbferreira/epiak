// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import "time"

// The schedule is a series of slots: instants in Epiak's time zone at which a report is due. The
// loop never counts time; it asks which slot is the latest at or before now and whether it has
// been built, so a restart, a clock step or a long outage cannot repeat a report or build a pile
// of them (FR-002).

func at(loc *time.Location, y int, m time.Month, d int, clock string) time.Time {
	h, min, _ := ParseClock(clock)
	return time.Date(y, m, d, h, min, 0, 0, loc)
}

// LatestReport is the latest slot of the report at or before now.
func LatestReport(now time.Time, s ReportSettings, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	n := now.In(loc)
	switch s.Period {
	case Daily:
		for i := 0; i < 3; i++ {
			c := at(loc, n.Year(), n.Month(), n.Day()-i, s.Time)
			if !c.After(now) {
				return c
			}
		}
	case Monthly:
		for i := 0; i < 3; i++ {
			c := at(loc, n.Year(), n.Month()-time.Month(i), s.MonthDay, s.Time)
			if !c.After(now) {
				return c
			}
		}
	default: // weekly
		for i := 0; i < 9; i++ {
			d := n.AddDate(0, 0, -i)
			if int(d.Weekday()) != s.Weekday {
				continue
			}
			c := at(loc, d.Year(), d.Month(), d.Day(), s.Time)
			if !c.After(now) {
				return c
			}
		}
	}
	return now // unreachable for valid settings
}

// PreviousReport is the slot before slot: where the period of the report due at slot begins.
func PreviousReport(slot time.Time, s ReportSettings, loc *time.Location) time.Time {
	return LatestReport(slot.Add(-time.Hour), s, loc)
}

// checkupSchedule is the check-up's: every Monday at the given time.
func checkupSchedule(clock string) ReportSettings {
	return ReportSettings{Period: Weekly, Time: clock, Weekday: int(time.Monday)}
}

// LatestCheckup is the latest Monday slot of the check-up at or before now.
func LatestCheckup(now time.Time, clock string, loc *time.Location) time.Time {
	return LatestReport(now, checkupSchedule(clock), loc)
}
