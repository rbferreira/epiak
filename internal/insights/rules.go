// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// refireWindow is how soon a new incident on the same object means the fix did not hold.
const refireWindow = 24 * time.Hour

// period is a half-open interval [from, to).
type period struct{ from, to time.Time }

func (p period) has(t time.Time) bool { return !t.Before(p.from) && t.Before(p.to) }

func (p period) hasPtr(t *time.Time) bool { return t != nil && p.has(*t) }

// tally is every figure that is compared with the previous period, counted under the rules of
// research R2 and R3.
type tally struct {
	opened, resolved int
	recover, take    []float64 // seconds
	takeBySev        map[string][]float64
	notifiedBySev    map[string]int
	takenBySev       map[string]int
	taken, notified  int
	between          []float64
	fixFailed        int
	fixResolved      int

	impacts, unstableChanges, unstableIncidents  int
	shortFailures, microIncidents, maintSilenced int
	messages                                     int
}

// recovered says whether an incident resolved in a way that measures a recovery: an object that
// was removed or stopped sending data did not recover (FR-013).
func recovered(r row) bool { return r.resolved != nil && r.resolution == "recovered" }

// refired says whether the object of a recovered incident opened another one within 24 hours; same
// is sorted by opening, so the first one opened after the recovery is the one to look at.
func refired(same []row, r row) bool {
	i := sort.Search(len(same), func(i int) bool { return same[i].opened.After(*r.resolved) })
	return i < len(same) && !same[i].opened.After(r.resolved.Add(refireWindow))
}

// settled says whether the 24 hours after a recovery were over by the end of p or by now, whichever
// comes first: only then is it known whether the fix held. A recovery younger than that is not
// counted either way, so the figure of the last day of a period is not made of recoveries that had
// no time to fail again (#515).
func settled(r row, p period, now time.Time) bool {
	end := p.to
	if !now.IsZero() && now.Before(end) {
		end = now
	}
	return !r.resolved.Add(refireWindow).After(end)
}

// gaps returns the time between consecutive openings of one object inside p; same is sorted by
// opening.
func gaps(same []row, p period) []float64 {
	var out []float64
	var last *time.Time
	for _, r := range same {
		if !p.has(r.opened) {
			continue
		}
		if last != nil {
			out = append(out, r.opened.Sub(*last).Seconds())
		}
		t := r.opened
		last = &t
	}
	return out
}

// blipCount reads the number of short failures from a micro-outage reason, "@blips|N|window".
func blipCount(reason string) int {
	parts := strings.Split(reason, "|")
	if len(parts) < 2 || parts[0] != "@blips" {
		return 0
	}
	n, _ := strconv.Atoi(parts[1])
	return n
}

// count tallies rows and deliveries over p. byRoot holds the same rows per root, by opening.
func count(rows []row, byRoot map[string][]row, dels []delivery, p period, now time.Time) tally {
	t := tally{takeBySev: map[string][]float64{}, notifiedBySev: map[string]int{}, takenBySev: map[string]int{}}
	for _, r := range rows {
		if p.hasPtr(r.resolved) {
			t.resolved++
			if recovered(r) {
				t.recover = append(t.recover, r.resolved.Sub(r.opened).Seconds())
				if settled(r, p, now) {
					t.fixResolved++
					if refired(byRoot[r.root], r) {
						t.fixFailed++
					}
				}
			}
		}
		if !p.has(r.opened) {
			continue
		}
		t.opened++
		t.impacts += r.impacts
		if r.changes > 0 {
			t.unstableIncidents++
			t.unstableChanges += r.changes
		}
		if strings.HasSuffix(r.root, "/blips") {
			t.microIncidents++
			t.shortFailures += blipCount(r.reason)
		}
		if r.notified {
			t.notified++
			t.notifiedBySev[r.severity]++
			if r.acked != nil {
				s := r.acked.Sub(r.opened).Seconds()
				t.taken++
				t.takenBySev[r.severity]++
				t.take = append(t.take, s)
				t.takeBySev[r.severity] = append(t.takeBySev[r.severity], s)
			}
		} else if r.severity != "info" && (!r.open() || !r.maintenance) {
			// Openings are always announced unless in maintenance or Info, and an incident that
			// outlives its maintenance is announced then (research R3): this one was kept quiet.
			t.maintSilenced++
		}
	}
	for _, same := range byRoot {
		t.between = append(t.between, gaps(same, p)...)
	}
	for _, dl := range dels {
		if p.has(dl.sent) {
			t.messages++
		}
	}
	return t
}

// downtime is how long r was failing inside p, an open incident up to now.
func downtime(r row, p period, now time.Time) float64 {
	end := now
	if r.resolved != nil {
		end = *r.resolved
	}
	start := r.opened
	if start.Before(p.from) {
		start = p.from
	}
	if end.After(p.to) {
		end = p.to
	}
	if !end.After(start) {
		return 0
	}
	return end.Sub(start).Seconds()
}
