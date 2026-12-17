// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"math/rand/v2"
	"testing"
	"time"
	_ "time/tzdata" // the zones of the tests, whatever the machine has

	"github.com/rbferreira/epiak/internal/notebook"
)

func zone(t testing.TB, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func ran(kind string, due time.Time) notebook.Recorded {
	return notebook.Recorded{Kind: kind, State: "done", DueAt: due, EndedAt: due.Add(time.Minute)}
}

func missed(kind string, due time.Time) notebook.Recorded {
	return notebook.Recorded{Kind: kind, State: notebook.Missed, DueAt: due}
}

func TestDecide(t *testing.T) {
	brt, ny, lis, tokyo := zone(t, "America/Sao_Paulo"), zone(t, "America/New_York"), zone(t, "Europe/Lisbon"), zone(t, "Asia/Tokyo")
	in := func(loc *time.Location, m time.Month, d, h, min int) time.Time {
		return time.Date(2026, m, d, h, min, 0, 0, loc)
	}
	wed := func(h, min int) time.Time { return in(brt, 12, 16, h, min) } // 16 December 2026 is a Wednesday
	tue3, wed3, thu3 := wed(3, 0).AddDate(0, 0, -1), wed(3, 0), wed(3, 0).AddDate(0, 0, 1)
	sun3, sat3 := in(brt, 12, 13, 3, 0), in(brt, 12, 12, 3, 0)
	on := func(hour int) Settings { return Settings{On: true, Hour: hour, Weekday: time.Sunday} }
	week := []notebook.Recorded{ran(KindNight, tue3), ran(KindGeneral, sun3)} // the general one of this week ran
	// The jump forward and back of 2026: New York 8 March and 1 November, Lisbon 29 March and 25 October.
	nyGap, nyTwice := in(ny, 3, 8, 2, 0), in(ny, 11, 1, 1, 0)
	lisGap, lisTwice := in(lis, 3, 29, 1, 0), in(lis, 10, 25, 1, 0)
	cases := []struct {
		name string
		s    Settings
		loc  *time.Location
		now  time.Time
		past []notebook.Recorded
		want Decision
	}{
		{"before the hour", on(3), brt, wed(2, 0), []notebook.Recorded{ran(KindNight, tue3)}, Decision{Do: Wait, Next: wed3}},
		{"at the hour", on(3), brt, wed(3, 0), week, Decision{Do: Run, Kind: KindNight, Due: wed3}},
		{"2 h 59 min late", on(3), brt, wed(5, 59), week, Decision{Do: Run, Kind: KindNight, Due: wed3}},
		{"3 h late", on(3), brt, wed(6, 0), week, Decision{Do: Run, Kind: KindNight, Due: wed3}},
		{"3 h 01 min late", on(3), brt, wed(6, 1), week, Decision{Do: Miss, Kind: KindNight, Due: wed3, Why: "late"}},
		{"Wednesday after a night alone: the general one is owed", on(3), brt, wed(3, 0), []notebook.Recorded{ran(KindNight, tue3)},
			Decision{Do: Run, Kind: KindGeneral, Due: wed3}},
		{"ran already", on(3), brt, wed(4, 0), []notebook.Recorded{ran(KindNight, wed3)}, Decision{Do: Wait, Next: thu3}},
		{"missed already", on(3), brt, wed(7, 0), []notebook.Recorded{missed(KindNight, wed3)}, Decision{Do: Wait, Next: thu3}},
		{"the mode off", Settings{Hour: 3}, brt, wed(3, 0), []notebook.Recorded{ran(KindNight, tue3)}, Decision{Do: Wait, Next: thu3}},
		{"never studied, in time: a general one", on(3), brt, wed(4, 0), nil, Decision{Do: Run, Kind: KindGeneral, Due: wed3}},
		{"never studied, late: the next night", on(3), brt, wed(7, 0), nil, Decision{Do: Wait, Next: thu3}},
		{"turned on after the hour: the next night", Settings{On: true, Hour: 3, Since: wed(4, 0)}, brt, wed(4, 1), nil, Decision{Do: Wait, Next: thu3}},
		{"turned on again after weeks off: nothing was missed", Settings{On: true, Hour: 3, Since: wed(2, 0)}, brt, wed(3, 0),
			[]notebook.Recorded{ran(KindGeneral, sun3.AddDate(0, 0, -14))}, Decision{Do: Run, Kind: KindGeneral, Due: wed3}},
		{"Sunday", on(3), brt, sun3, []notebook.Recorded{ran(KindNight, sat3)}, Decision{Do: Run, Kind: KindGeneral, Due: sun3}},
		{"Monday after Sunday missed", on(3), brt, sun3.AddDate(0, 0, 1), []notebook.Recorded{missed(KindGeneral, sun3), ran(KindNight, sat3)},
			Decision{Do: Run, Kind: KindGeneral, Due: sun3.AddDate(0, 0, 1)}},
		{"Monday after Sunday ran", on(3), brt, sun3.AddDate(0, 0, 1), []notebook.Recorded{ran(KindGeneral, sun3)},
			Decision{Do: Run, Kind: KindNight, Due: sun3.AddDate(0, 0, 1)}},
		{"Tuesday after Sunday and Monday missed", on(3), brt, tue3, []notebook.Recorded{missed(KindGeneral, tue3.AddDate(0, 0, -1)), missed(KindGeneral, sun3)},
			Decision{Do: Run, Kind: KindGeneral, Due: tue3}},
		{"a general one that failed ran", on(3), brt, sun3.AddDate(0, 0, 1), []notebook.Recorded{{Kind: KindGeneral, State: "failed", DueAt: sun3}},
			Decision{Do: Run, Kind: KindNight, Due: sun3.AddDate(0, 0, 1)}},
		{"off through Tuesday", on(3), brt, wed(2, 0).AddDate(0, 0, 1), []notebook.Recorded{ran(KindGeneral, sun3.AddDate(0, 0, 1))},
			Decision{Do: Miss, Kind: KindNight, Due: tue3, Why: "off"}},
		{"then Wednesday, back late", on(3), brt, wed(2, 0).AddDate(0, 0, 1), []notebook.Recorded{missed(KindNight, tue3), ran(KindGeneral, sun3.AddDate(0, 0, 1))},
			Decision{Do: Miss, Kind: KindNight, Due: wed3, Why: "late"}},
		{"then the next night", on(3), brt, wed(2, 0).AddDate(0, 0, 1), []notebook.Recorded{missed(KindNight, wed3), missed(KindNight, tue3)},
			Decision{Do: Wait, Next: thu3}},
		{"a fortnight off: a week back is written down", on(3), brt, wed(5, 0), []notebook.Recorded{ran(KindNight, wed3.AddDate(0, 0, -15))},
			Decision{Do: Miss, Kind: KindGeneral, Due: wed3.AddDate(0, 0, -7), Why: "off"}},
		{"hour 23, back at 01:59", on(23), brt, wed(1, 59).AddDate(0, 0, 1), []notebook.Recorded{ran(KindGeneral, wed(23, 0).AddDate(0, 0, -1))},
			Decision{Do: Run, Kind: KindNight, Due: wed(23, 0)}},
		{"hour 23, back at 02:01", on(23), brt, wed(2, 1).AddDate(0, 0, 1), []notebook.Recorded{ran(KindGeneral, wed(23, 0).AddDate(0, 0, -1))},
			Decision{Do: Miss, Kind: KindNight, Due: wed(23, 0), Why: "late"}},
		{"hour 0", on(0), brt, wed(0, 0), []notebook.Recorded{ran(KindGeneral, wed(0, 0).AddDate(0, 0, -1))}, Decision{Do: Run, Kind: KindNight, Due: wed(0, 0)}},
		{"the clock stepped back", on(3), brt, wed(2, 30), []notebook.Recorded{ran(KindNight, wed3)}, Decision{Do: Wait, Next: wed3}},
		{"the hour moved later, after the night", on(10), brt, wed(11, 0), []notebook.Recorded{ran(KindNight, wed3)}, Decision{Do: Wait, Next: wed(10, 0).AddDate(0, 0, 1)}},
		{"the hour moved earlier, before it", on(1), brt, wed(2, 0), week, Decision{Do: Run, Kind: KindNight, Due: wed(1, 0)}},
		{"the zone moved, the date is the same", on(3), lis, in(lis, 12, 16, 9, 0), []notebook.Recorded{ran(KindNight, wed3)},
			Decision{Do: Wait, Next: in(lis, 12, 17, 3, 0)}},
		{"the zone moved east: its own next date", on(3), tokyo, in(tokyo, 12, 17, 3, 30), []notebook.Recorded{ran(KindGeneral, wed3)},
			Decision{Do: Run, Kind: KindNight, Due: in(tokyo, 12, 17, 3, 0)}},
		{"New York, the hour that does not exist", on(2), ny, in(ny, 3, 8, 3, 30), []notebook.Recorded{ran(KindNight, in(ny, 3, 7, 2, 0))},
			Decision{Do: Run, Kind: KindGeneral, Due: nyGap}},
		{"New York, three real hours across the jump", on(1), ny, in(ny, 3, 8, 5, 0), []notebook.Recorded{ran(KindNight, in(ny, 3, 7, 1, 0))},
			Decision{Do: Run, Kind: KindGeneral, Due: in(ny, 3, 8, 1, 0)}},
		{"New York, one minute more", on(1), ny, in(ny, 3, 8, 5, 1), []notebook.Recorded{ran(KindNight, in(ny, 3, 7, 1, 0))},
			Decision{Do: Miss, Kind: KindGeneral, Due: in(ny, 3, 8, 1, 0), Why: "late"}},
		{"New York, the hour that happens twice, first", on(1), ny, nyTwice.Add(30 * time.Minute), []notebook.Recorded{ran(KindNight, in(ny, 10, 31, 1, 0))},
			Decision{Do: Run, Kind: KindGeneral, Due: nyTwice}},
		{"New York, the hour that happens twice, again", on(1), ny, nyTwice.Add(90 * time.Minute), []notebook.Recorded{ran(KindGeneral, nyTwice)},
			Decision{Do: Wait, Next: in(ny, 11, 2, 1, 0)}},
		{"Lisbon, the hour that does not exist", on(1), lis, in(lis, 3, 29, 2, 30), []notebook.Recorded{ran(KindNight, in(lis, 3, 28, 1, 0))},
			Decision{Do: Run, Kind: KindGeneral, Due: lisGap}},
		{"Lisbon, the hour that happens twice, first", on(1), lis, lisTwice.Add(30 * time.Minute), []notebook.Recorded{ran(KindNight, in(lis, 10, 24, 1, 0))},
			Decision{Do: Run, Kind: KindGeneral, Due: lisTwice}},
		{"Lisbon, the hour that happens twice, again", on(1), lis, lisTwice.Add(90 * time.Minute), []notebook.Recorded{ran(KindGeneral, lisTwice)},
			Decision{Do: Wait, Next: in(lis, 10, 26, 1, 0)}},
	}
	for _, c := range cases {
		got := Decide(c.s, c.loc, c.now, c.past)
		if got.Do != c.want.Do || got.Kind != c.want.Kind || got.Why != c.want.Why || !got.Due.Equal(c.want.Due) || !got.Next.Equal(c.want.Next) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// The jumps: 07:00 UTC in New York, 01:00 UTC in Lisbon.
	for gap, jump := range map[time.Time]time.Time{nyGap: time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC), lisGap: time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)} {
		if d := gap.Sub(jump).Abs(); d > time.Hour {
			t.Errorf("an hour that does not exist, %s, is %s from the jump", gap, d)
		}
	}
}

// Restarts every ten minutes from 02:50 to 06:10, from each first moment back: one night at most,
// run up to 06:00 and missed after.
func TestRestarts(t *testing.T) {
	brt := zone(t, "America/Sao_Paulo")
	start, end := time.Date(2026, 12, 16, 2, 50, 0, 0, brt), time.Date(2026, 12, 16, 6, 10, 0, 0, brt)
	for back := start; !back.After(end); back = back.Add(10 * time.Minute) {
		past := []notebook.Recorded{ran(KindNight, time.Date(2026, 12, 15, 3, 0, 0, 0, brt))}
		var acts []Decision
		for now := back; !now.After(end); now = now.Add(10 * time.Minute) {
			if d := Decide(Settings{On: true, Hour: 3}, brt, now, past); d.Do != Wait {
				acts = append(acts, d)
				past = append([]notebook.Recorded{{Kind: d.Kind, State: map[string]string{Run: "done", Miss: notebook.Missed}[d.Do], DueAt: d.Due}}, past...)
			}
		}
		want := Run
		if back.Hour() >= 6 && back.Minute() > 0 {
			want = Miss
		}
		if len(acts) != 1 || acts[0].Do != want {
			t.Errorf("back at %s: %+v, want one %s", back.Format("15:04"), acts, want)
		}
	}
}

// A year of random restarts, outages, clock steps back and changes of the hour: never two nights for
// one date, never one run over three hours late.
func TestClockYear(t *testing.T) {
	ny := zone(t, "America/New_York")
	rng := rand.New(rand.NewPCG(2026, 24))
	s := Settings{On: true, Hour: 3, Weekday: time.Sunday}
	var past []notebook.Recorded
	dates := map[time.Time]int{}
	runs := 0
	for now, end := time.Date(2026, 1, 1, 0, 0, 0, 0, ny), time.Date(2027, 1, 1, 0, 0, 0, 0, ny); now.Before(end); {
		for {
			recent := past[:min(len(past), 40)]
			d := Decide(s, ny, now, recent)
			if d.Do == Wait {
				break
			}
			if d.Do == Run {
				runs++
				if late := now.Sub(d.Due); late < 0 || late > Late {
					t.Fatalf("%s: ran %s late for %s", now, late, d.Due)
				}
			}
			day := date(d.Due.In(ny))
			if dates[day]++; dates[day] > 1 {
				t.Fatalf("%s: a second night for %s", now, day.Format(time.DateOnly))
			}
			state := map[string]string{Run: "done", Miss: notebook.Missed}[d.Do]
			past = append([]notebook.Recorded{{Kind: d.Kind, State: state, DueAt: d.Due, EndedAt: now}}, past...)
		}
		switch rng.IntN(400) {
		case 0: // an outage
			now = now.Add(time.Duration(rng.IntN(48*60)) * time.Minute)
		case 1: // the clock steps back
			now = now.Add(-time.Duration(rng.IntN(120)) * time.Minute)
		case 2:
			s.Hour = rng.IntN(24)
		default:
			now = now.Add(time.Duration(1+rng.IntN(30)) * time.Minute)
		}
	}
	if runs < 250 {
		t.Errorf("%d nights ran in the year", runs)
	}
}
