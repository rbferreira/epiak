// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"testing"
	"time"
	_ "time/tzdata" // the zone test must not depend on the machine's database
)

func resolvedAt(opened, resolved time.Time) row {
	return row{root: "host:a", opened: opened, resolved: &resolved, resolution: "recovered", state: "resolved"}
}

func TestRefiredWindowEdges(t *testing.T) {
	t0 := at("10-01 00:00")
	r := resolvedAt(t0, t0.Add(time.Hour))
	for _, c := range []struct {
		next time.Duration // after the resolution
		want bool
	}{{0, false}, {time.Second, true}, {refireWindow, true}, {refireWindow + time.Second, false}} {
		next := row{root: "host:a", opened: r.resolved.Add(c.next), state: "open"}
		if got := refired([]row{r, next}, r); got != c.want {
			t.Errorf("re-opened %v after the resolution: refired = %v, want %v", c.next, got, c.want)
		}
	}
}

func TestRecoveredOnlyCountsRecoveries(t *testing.T) {
	t0 := at("10-01 00:00")
	for res, want := range map[string]bool{"recovered": true, "removed": false, "no_data": false} {
		r := resolvedAt(t0, t0.Add(time.Hour))
		r.resolution = res
		if recovered(r) != want {
			t.Errorf("recovered(%s) = %v", res, !want)
		}
	}
	if recovered(row{opened: t0, resolution: "recovered"}) {
		t.Error("an open incident counted as recovered")
	}
}

func TestDowntimeClipsToThePeriod(t *testing.T) {
	p := period{at("10-01 00:00"), at("10-02 00:00")}
	now := at("10-05 00:00")
	before := resolvedAt(at("09-30 23:00"), at("10-01 01:00"))
	if got := downtime(before, p, now); got != 3600 {
		t.Errorf("across the start = %v", got)
	}
	open := row{opened: at("10-01 23:00"), state: "open"}
	if got := downtime(open, p, now); got != 3600 {
		t.Errorf("open across the end = %v", got)
	}
	outside := resolvedAt(at("09-01 00:00"), at("09-01 01:00"))
	if got := downtime(outside, p, now); got != 0 {
		t.Errorf("outside = %v", got)
	}
}

func TestBlipCount(t *testing.T) {
	for reason, want := range map[string]int{"@blips|15|1800": 15, "@blips|x|1": 0, "timeout": 0, "": 0} {
		if got := blipCount(reason); got != want {
			t.Errorf("blipCount(%q) = %d, want %d", reason, got, want)
		}
	}
}

func TestPercentileNearestRank(t *testing.T) {
	s := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if percentile(s, 0.5) != 5 || percentile(s, 0.9) != 9 || percentile([]float64{7}, 0.9) != 7 {
		t.Error("nearest rank")
	}
	if d := duration(nil); d.MeanS != nil || d.Count != 0 {
		t.Errorf("empty duration = %+v", d)
	}
}

func TestBucketsGranularity(t *testing.T) {
	from := at("10-01 00:00")
	if b := newBuckets(from, from.Add(48*time.Hour), time.UTC); !b.hourly || len(b.keys) != 48 || b.keys[0] != "2026-10-01T00:00" {
		t.Errorf("48 h: hourly %v, %d keys, first %q", b.hourly, len(b.keys), b.keys[0])
	}
	if b := newBuckets(from, from.Add(49*time.Hour), time.UTC); b.hourly || len(b.keys) != 3 {
		t.Errorf("49 h: hourly %v, %d keys", b.hourly, len(b.keys))
	}
}

func TestBucketsAcrossDaylightSaving(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York") // clocks go back on 2026-11-01
	if err != nil {
		t.Fatal(err)
	}
	b := newBuckets(time.Date(2026, 10, 30, 0, 0, 0, 0, ny), time.Date(2026, 11, 3, 0, 0, 0, 0, ny), ny)
	want := []string{"2026-10-30", "2026-10-31", "2026-11-01", "2026-11-02"}
	if len(b.keys) != len(want) {
		t.Fatalf("keys = %v", b.keys)
	}
	for i := range want {
		if b.keys[i] != want[i] {
			t.Errorf("keys = %v", b.keys)
		}
	}
	// The repeated hour is one bucket.
	h := newBuckets(time.Date(2026, 11, 1, 0, 0, 0, 0, ny), time.Date(2026, 11, 1, 4, 0, 0, 0, ny), ny)
	if len(h.keys) != 4 {
		t.Errorf("hourly keys across the change = %v", h.keys)
	}
}

func TestZoneShiftsHours(t *testing.T) {
	saoPaulo := time.FixedZone("BRT", -3*3600)
	b := newBuckets(at("10-01 00:00"), at("10-02 00:00"), saoPaulo)
	if got := b.hourOf(at("10-01 02:00")); got != 23 {
		t.Errorf("02:00 UTC in -03:00 = %d", got)
	}
	if got := b.weekdayOf(at("10-01 02:00")); got != 2 { // still Wednesday, Sep 30
		t.Errorf("weekday = %d", got)
	}
}
