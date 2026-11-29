// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"math"
	"time"
)

// Level is one step of the rollup ladder (ADR-0003).
type Level struct {
	Index      int
	Resolution time.Duration
	Window     time.Duration // span of one rollup block; each divides the next (research R7)
}

const day = 24 * time.Hour

// Levels is the ladder: each resolution divides the next and divides one day, so every rollup
// is built exactly from the previous level.
var Levels = []Level{
	{0, time.Minute, day},
	{1, 5 * time.Minute, day},
	{2, 15 * time.Minute, day},
	{3, 30 * time.Minute, 7 * day},
	{4, time.Hour, 7 * day},
	{5, 2 * time.Hour, 7 * day},
	{6, 4 * time.Hour, 28 * day},
	{7, 8 * time.Hour, 28 * day},
	{8, day, 28 * day},
}

// maxRetentionDays is the end of the curve: five years (constitution, ADR-0003).
const maxRetentionDays = 1825

// Boundaries returns the ten age boundaries b(0)..b(9) for raw retention rawDays:
// b(k) = D × (1825 / D)^(k / 9). Level k covers ages from b(k) to b(k+1). They depend only on D;
// the total retention only cuts the curve.
func Boundaries(rawDays int) []time.Duration {
	n := len(Levels)
	out := make([]time.Duration, n+1)
	d := float64(rawDays)
	for k := 0; k <= n; k++ {
		days := d * math.Pow(maxRetentionDays/d, float64(k)/float64(n))
		out[k] = time.Duration(days * float64(day))
	}
	return out
}

// windowStart returns the start of the window of size w containing t, aligned to the Unix epoch
// in UTC.
func windowStart(t time.Time, w time.Duration) time.Time {
	ms := t.UnixMilli()
	wm := w.Milliseconds()
	start := ms - ((ms%wm)+wm)%wm // floor, also for times before 1970
	return time.UnixMilli(start).UTC()
}
