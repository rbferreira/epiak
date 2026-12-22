// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package forecast

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)

// series builds the samples of a window of Window ending at end, one per Step, from f(hours since
// the window's start).
func series(end time.Time, f func(h float64) float64) []Point {
	start := end.Add(-Window)
	var out []Point
	for at := start; !at.After(end); at = at.Add(Step) {
		out = append(out, Point{T: at, V: f(at.Sub(start).Hours())})
	}
	return out
}

func TestFitLine(t *testing.T) {
	pts := series(t0, func(h float64) float64 { return 80 + h/12 }) // 2 points a day
	l, ok := Fit(pts)
	if !ok {
		t.Fatal("no fit")
	}
	if math.Abs(l.Slope-1.0/12) > 1e-9 || math.Abs(l.R2-1) > 1e-9 {
		t.Fatalf("slope %v R2 %v, want 1/12 and 1", l.Slope, l.R2)
	}
}

func TestFitNeedsTwoPointsAndSpan(t *testing.T) {
	if _, ok := Fit([]Point{{T: t0, V: 1}}); ok {
		t.Error("one point fitted")
	}
	same := []Point{{T: t0, V: 1}, {T: t0, V: 2}}
	if _, ok := Fit(same); ok {
		t.Error("points at one instant fitted")
	}
}

func TestPredict(t *testing.T) {
	rising := func(h float64) float64 { return 80 + h/12 } // 2 points a day, 82 now
	cases := []struct {
		name  string
		pts   []Point
		limit float64
		now   time.Time
		want  bool
		// when the crossing should be, relative to now, if want
		in time.Duration
	}{
		{name: "steady rise crosses in four days", pts: series(t0, rising), limit: 90, now: t0, want: true, in: 96 * time.Hour},
		{name: "sawtooth is noise", limit: 90, now: t0, pts: series(t0, func(h float64) float64 {
			if int(h*4)%2 == 0 {
				return 60
			}
			return 80
		})},
		{name: "flat", pts: series(t0, func(float64) float64 { return 80 }), limit: 90, now: t0},
		{name: "falling", pts: series(t0, func(h float64) float64 { return 90 - h/12 }), limit: 95, now: t0},
		{name: "already over the limit", pts: series(t0, func(h float64) float64 { return 88 + h/12 }), limit: 90, now: t0},
		{name: "stale last sample", pts: series(t0, rising), limit: 90, now: t0.Add(2 * time.Hour)},
		{name: "too few samples", pts: series(t0, rising)[:10], limit: 90, now: t0},
		{name: "crossing beyond the horizon", pts: series(t0, func(h float64) float64 { return 80 + h/240 }), limit: 90, now: t0},
		{name: "rising too slowly", pts: series(t0, func(h float64) float64 { return 80 + h/480 }), limit: 90, now: t0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, ok := Predict(c.pts, c.limit, c.now)
			if ok != c.want {
				t.Fatalf("ok = %v, want %v (%+v)", ok, c.want, v)
			}
			if !c.want {
				return
			}
			got := v.Crosses.Sub(c.now)
			if d := got - c.in; d < -time.Minute || d > time.Minute {
				t.Errorf("crosses in %v, want %v", got, c.in)
			}
			if math.Abs(v.SlopePerDay-2) > 1e-6 {
				t.Errorf("slope per day %v, want 2", v.SlopePerDay)
			}
		})
	}
}

// A NaN sample inside the window gives no line: nothing is predicted from it.
func TestPredictRejectsANaNSample(t *testing.T) {
	pts := series(t0, func(h float64) float64 { return 80 + h/12 })
	pts[len(pts)/2].V = math.NaN()
	if v, ok := Predict(pts, 90, t0); ok {
		t.Errorf("predicted from a NaN sample: %+v", v)
	}
}
