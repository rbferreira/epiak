// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package forecast predicts when a filesystem reaches its threshold (spec 056, ADR-0005). A
// prediction is shown in the panel only: this package never opens, changes or notifies an incident.
package forecast

import (
	"math"
	"time"
)

// The rules of spec 056. They are constants, not settings, in v1.
const (
	Window     = 24 * time.Hour   // history the fit looks at
	Step       = 15 * time.Minute // sampling step of the range query
	MinSamples = 24               // at least this many samples in the window
	MinSpan    = 18 * time.Hour   // and they span at least this much of it
	MaxAge     = 30 * time.Minute // the newest sample is at most this old
	MinSlope   = 0.1              // percentage points per day
	MinR2      = 0.8
	Horizon    = 7 * 24 * time.Hour // only crossings this close are shown
)

// Point is one sample: a time and a value (a used percentage).
type Point struct {
	T time.Time
	V float64
}

// Line is a least-squares line over hours since the first point.
type Line struct {
	origin    time.Time
	Intercept float64 // value at origin
	Slope     float64 // value per hour
	R2        float64
}

// Fit computes the least-squares line of points. It returns false when there are fewer than two
// points or the times do not differ.
func Fit(points []Point) (Line, bool) {
	n := float64(len(points))
	if len(points) < 2 {
		return Line{}, false
	}
	origin := points[0].T
	var sx, sy, sxx, sxy, syy float64
	for _, p := range points {
		x := p.T.Sub(origin).Hours()
		sx += x
		sy += p.V
		sxx += x * x
		sxy += x * p.V
		syy += p.V * p.V
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return Line{}, false
	}
	slope := (n*sxy - sx*sy) / den
	intercept := (sy - slope*sx) / n
	// R² = 1 - SSres/SStot; a flat series (SStot 0) is a perfect fit to a constant, which the
	// slope rule rejects anyway.
	meanY := sy / n
	var ssTot, ssRes float64
	for _, p := range points {
		x := p.T.Sub(origin).Hours()
		pred := intercept + slope*x
		ssRes += (p.V - pred) * (p.V - pred)
		ssTot += (p.V - meanY) * (p.V - meanY)
	}
	r2 := 0.0
	if ssTot > 0 {
		r2 = 1 - ssRes/ssTot
	}
	return Line{origin: origin, Intercept: intercept, Slope: slope, R2: r2}, true
}

// Crossing returns when the line reaches limit, as a time, and whether it does so after now.
// It returns false for a line that is not rising or that is already past the limit at now.
func (l Line) Crossing(limit float64, now time.Time) (time.Time, bool) {
	if l.Slope <= 0 {
		return time.Time{}, false
	}
	hours := (limit - l.Intercept) / l.Slope
	at := l.origin.Add(time.Duration(hours * float64(time.Hour)))
	if !at.After(now) {
		return time.Time{}, false
	}
	return at, true
}

// Verdict is the outcome of the rules for one series.
type Verdict struct {
	Crosses     time.Time
	SlopePerDay float64
	R2          float64
	Value       float64 // the last value
}

// Predict applies the spec 056 rules to the samples of one series (ordered by time). It returns
// false, with no prediction, unless every rule holds: coverage, freshness, below the limit,
// rising, straight enough, and crossing within the horizon.
func Predict(points []Point, limit float64, now time.Time) (Verdict, bool) {
	if len(points) < MinSamples {
		return Verdict{}, false
	}
	first, last := points[0].T, points[len(points)-1].T
	if last.Sub(first) < MinSpan || now.Sub(last) > MaxAge || now.Sub(last) < 0 {
		return Verdict{}, false
	}
	value := points[len(points)-1].V
	if math.IsNaN(value) || value >= limit {
		return Verdict{}, false
	}
	line, ok := Fit(points)
	if !ok {
		return Verdict{}, false
	}
	slopePerDay := line.Slope * 24
	if slopePerDay < MinSlope || line.R2 < MinR2 {
		return Verdict{}, false
	}
	at, ok := line.Crossing(limit, now)
	if !ok || at.Sub(now) > Horizon {
		return Verdict{}, false
	}
	return Verdict{Crosses: at, SlopePerDay: slopePerDay, R2: line.R2, Value: value}, true
}
