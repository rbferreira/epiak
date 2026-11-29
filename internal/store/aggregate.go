// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"math"
	"slices"
	"strings"
)

// Kind is how a series rolls up (ADR-0003, Rollup contents).
type Kind int

// Series kinds.
const (
	Gauge   Kind = iota // gauges, untyped metrics, summary quantiles: min, max, sum, count
	Counter             // counters and histogram buckets: increase, last
)

// KindFromName guesses the kind from the metric name when the exporter's metadata is unknown
// (data-model.md).
func KindFromName(name string) Kind {
	for _, suffix := range []string{"_total", "_count", "_sum", "_bucket"} {
		if strings.HasSuffix(name, suffix) {
			return Counter
		}
	}
	return Gauge
}

// Stat label values written on rollup series, as the label StatLabel.
const (
	StatLabel = "__epiak_stat__"

	StatMin      = "min"
	StatMax      = "max"
	StatSum      = "sum"
	StatCount    = "count"
	StatIncrease = "increase"
	StatLast     = "last"
	// StatRaw marks samples kept as they were, because the series is collected no more often than
	// the level's resolution (ADR-0003: such a series keeps its raw samples through that level).
	StatRaw = "raw"
)

// Sample is one raw value.
type Sample struct {
	T int64 // milliseconds
	V float64
}

// Bucket is one rollup point. Gauges use Min, Max, Sum, Count; counters use Increase, Last.
// T is the last millisecond of the bucket, so the point describes data up to that instant.
type Bucket struct {
	T              int64
	Min, Max, Sum  float64
	Count          float64
	Increase, Last float64
}

// bucketEnd returns the timestamp of the bucket containing t for resolution res (ms).
func bucketEnd(t, res int64) int64 {
	start := t - ((t%res)+res)%res
	return start + res - 1
}

// FromSamples rolls raw samples (sorted by time, stale markers removed) into buckets of res
// milliseconds. For counters, prev is the last value before the first sample, if known: the
// first increase is measured from it, so increases add up exactly across windows.
func FromSamples(kind Kind, samples []Sample, res int64, prev *float64) []Bucket {
	var out []Bucket
	last, havePrev := 0.0, false
	if prev != nil {
		last, havePrev = *prev, true
	}
	for _, s := range samples {
		end := bucketEnd(s.T, res)
		if len(out) == 0 || out[len(out)-1].T != end {
			out = append(out, Bucket{T: end, Min: math.Inf(1), Max: math.Inf(-1)})
		}
		b := &out[len(out)-1]
		switch kind {
		case Gauge:
			b.Min = math.Min(b.Min, s.V)
			b.Max = math.Max(b.Max, s.V)
			b.Sum += s.V
			b.Count++
		case Counter:
			if havePrev {
				b.Increase += counterDelta(last, s.V)
			}
			b.Last = s.V
			last, havePrev = s.V, true
		}
	}
	if kind == Counter {
		for i := range out {
			out[i].Min, out[i].Max = 0, 0
		}
	}
	return out
}

// counterDelta is the increase from prev to v, treating a drop as a reset to zero.
func counterDelta(prev, v float64) float64 {
	if v < prev {
		return v
	}
	return v - prev
}

// Merge rolls buckets of a finer level (sorted by time) into buckets of res milliseconds:
// min of mins, max of maxes, sum of sums and counts; sum of increases, last of lasts.
func Merge(kind Kind, in []Bucket, res int64) []Bucket {
	var out []Bucket
	for _, b := range in {
		end := bucketEnd(b.T, res)
		if len(out) == 0 || out[len(out)-1].T != end {
			out = append(out, Bucket{T: end, Min: math.Inf(1), Max: math.Inf(-1)})
		}
		o := &out[len(out)-1]
		switch kind {
		case Gauge:
			o.Min = math.Min(o.Min, b.Min)
			o.Max = math.Max(o.Max, b.Max)
			o.Sum += b.Sum
			o.Count += b.Count
		case Counter:
			o.Increase += b.Increase
			o.Last = b.Last
		}
	}
	if kind == Counter {
		for i := range out {
			out[i].Min, out[i].Max = 0, 0
		}
	}
	return out
}

// keepsRaw reports whether a series sampled like this keeps its raw samples at a level of
// resolution res: when it is never sampled more often than res (ADR-0003). The median gap is
// used so one late sample does not change the decision.
func keepsRaw(samples []Sample, res int64) bool {
	if len(samples) < 2 {
		return true
	}
	gaps := make([]int64, 0, len(samples)-1)
	for i := 1; i < len(samples); i++ {
		gaps = append(gaps, samples[i].T-samples[i-1].T)
	}
	slices.Sort(gaps)
	return gaps[len(gaps)/2] >= res
}
