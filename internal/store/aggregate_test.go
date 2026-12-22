// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"math"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestBoundariesMatchADR checks the ladder for D = 15 against the table of ADR-0003, to the day.
func TestBoundariesMatchADR(t *testing.T) {
	want := []float64{15, 26, 44, 74, 127, 216, 368, 628, 1070, 1825}
	got := Boundaries(15)
	for k, w := range want {
		if d := math.Round(got[k].Hours() / 24); d != w {
			t.Errorf("b(%d) = %v days, want %v", k, d, w)
		}
	}
	// Every resolution divides the next and divides one day; every window holds whole buckets.
	for i, l := range Levels {
		if day%l.Resolution != 0 || l.Window%l.Resolution != 0 {
			t.Errorf("level %d: resolution %v does not divide a day or its window", i, l.Resolution)
		}
		if i > 0 && l.Resolution%Levels[i-1].Resolution != 0 {
			t.Errorf("level %d: %v is not a multiple of %v", i, l.Resolution, Levels[i-1].Resolution)
		}
		if i > 0 && l.Window%Levels[i-1].Window != 0 {
			t.Errorf("level %d: window %v is not a multiple of %v", i, l.Window, Levels[i-1].Window)
		}
	}
}

func TestWindowStart(t *testing.T) {
	ts := time.Date(2026, 10, 14, 13, 45, 0, 0, time.UTC)
	if got := windowStart(ts, day); !got.Equal(time.Date(2026, 10, 14, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("day window: %v", got)
	}
	if got := windowStart(time.Unix(-1, 0), day); !got.Equal(time.Unix(-86400, 0).UTC()) {
		t.Errorf("before the epoch: %v", got)
	}
}

func TestKindFromName(t *testing.T) {
	for name, want := range map[string]Kind{"node_cpu_seconds_total": Counter, "http_request_duration_seconds_bucket": Counter,
		"rpc_duration_seconds_count": Counter, "node_load1": Gauge, "up": Gauge} {
		if KindFromName(name) != want {
			t.Errorf("%s", name)
		}
	}
}

// genSeries draws raw samples: irregular gaps, gauge values anywhere, counters that grow and
// sometimes reset.
func genSeries(t *rapid.T, kind Kind) []Sample {
	n := rapid.IntRange(1, 400).Draw(t, "n")
	ts := rapid.Int64Range(1_700_000_000_000, 1_700_100_000_000).Draw(t, "start")
	var out []Sample
	v := 0.0
	for range n {
		ts += rapid.Int64Range(1_000, 600_000).Draw(t, "gap") // 1 s to 10 min
		switch kind {
		case Gauge:
			v = float64(rapid.IntRange(-1000, 1000).Draw(t, "v")) / 8
		case Counter:
			if rapid.IntRange(0, 30).Draw(t, "reset") == 0 {
				v = 0
			}
			v += float64(rapid.IntRange(0, 500).Draw(t, "inc")) / 4
		}
		out = append(out, Sample{T: ts, V: v})
	}
	return out
}

func near(a, b float64) bool {
	return a == b || math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

func sameBuckets(t *rapid.T, kind Kind, a, b []Bucket) {
	if len(a) != len(b) {
		t.Fatalf("bucket counts differ: %d vs %d", len(a), len(b))
	}
	for i := range a {
		x, y := a[i], b[i]
		ok := x.T == y.T
		if kind == Gauge {
			ok = ok && x.Min == y.Min && x.Max == y.Max && near(x.Sum, y.Sum) && x.Count == y.Count
		} else {
			ok = ok && near(x.Increase, y.Increase) && x.Last == y.Last
		}
		if !ok {
			t.Fatalf("bucket %d differs:\n chained %+v\n direct  %+v", i, x, y)
		}
	}
}

// TestLevelByLevelEqualsDirect is the property of ADR-0003: rolling up level by level gives the
// same min, max, sum, count, increase and last as rolling up the raw samples directly.
func TestLevelByLevelEqualsDirect(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind := Kind(rapid.IntRange(0, 1).Draw(t, "kind"))
		samples := genSeries(t, kind)
		target := rapid.IntRange(1, len(Levels)-1).Draw(t, "level")
		chained := FromSamples(kind, samples, Levels[0].Resolution.Milliseconds(), nil)
		for k := 1; k <= target; k++ {
			chained = Merge(kind, chained, Levels[k].Resolution.Milliseconds())
		}
		direct := FromSamples(kind, samples, Levels[target].Resolution.Milliseconds(), nil)
		sameBuckets(t, kind, chained, direct)
	})
}

// TestWindowedEqualsWhole: rolling up window by window, carrying the counter's last value from
// one window to the next, gives the same buckets as rolling up all samples at once.
func TestWindowedEqualsWhole(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kind := Kind(rapid.IntRange(0, 1).Draw(t, "kind"))
		samples := genSeries(t, kind)
		res := Levels[0].Resolution.Milliseconds()
		win := rapid.SampledFrom([]int64{(30 * time.Minute).Milliseconds(), time.Hour.Milliseconds()}).Draw(t, "window")
		whole := FromSamples(kind, samples, res, nil)
		var pieces []Bucket
		var prev *float64
		for i := 0; i < len(samples); {
			w := samples[i].T - ((samples[i].T%win)+win)%win
			j := i
			for j < len(samples) && samples[j].T < w+win {
				j++
			}
			pieces = append(pieces, FromSamples(kind, samples[i:j], res, prev)...)
			last := samples[j-1].V
			prev = &last
			i = j
		}
		sameBuckets(t, kind, pieces, whole)
	})
}

// TestIncreaseIsExact: the increases add up to the counter's real growth, resets included.
func TestIncreaseIsExact(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		samples := genSeries(t, Counter)
		want := 0.0
		for i := 1; i < len(samples); i++ {
			want += counterDelta(samples[i-1].V, samples[i].V)
		}
		got := 0.0
		for _, b := range Merge(Counter, FromSamples(Counter, samples, time.Minute.Milliseconds(), nil), day.Milliseconds()) {
			got += b.Increase
		}
		if !near(got, want) {
			t.Fatalf("increase %v, want %v", got, want)
		}
	})
}

func TestIdempotent(t *testing.T) {
	s := []Sample{{1000, 1}, {61_000, 3}, {130_000, 2}}
	if a, b := FromSamples(Gauge, s, 60_000, nil), FromSamples(Gauge, s, 60_000, nil); !reflect.DeepEqual(a, b) {
		t.Errorf("two runs differ: %v %v", a, b)
	}
}

func TestKeepsRaw(t *testing.T) {
	every := func(gap int64) []Sample {
		var s []Sample
		for i := range int64(10) {
			s = append(s, Sample{T: i * gap, V: 1})
		}
		return s
	}
	if !keepsRaw(every(60_000), 60_000) || keepsRaw(every(15_000), 60_000) || !keepsRaw(every(300_000), 60_000) {
		t.Error("keepsRaw")
	}
}

// TestCounterRawAfterFinerBuckets: a counter bucketed in the first finer blocks of a window and kept
// raw in the later ones (its interval was raised) has each raw increase measured from the bucket just
// before it, not from the value before the window, so its growth is counted once (#680).
func TestCounterRawAfterFinerBuckets(t *testing.T) {
	const minute = int64(60_000)
	// One a minute from 0, as finer buckets and raw samples.
	for _, c := range []struct {
		name    string
		buckets []Bucket
		raw     []Sample
		want    float64
	}{
		{"buckets, then raw", []Bucket{{T: 15*minute - 1, Increase: 15, Last: 15}, {T: 30*minute - 1, Increase: 15, Last: 30}},
			[]Sample{{40 * minute, 40}, {60 * minute, 60}}, 60},
		{"raw, a bucket, raw", []Bucket{{T: 30*minute - 1, Increase: 20, Last: 30}},
			[]Sample{{10 * minute, 10}, {40 * minute, 40}}, 40},
	} {
		prev := 0.0
		got := 0.0
		for _, b := range append(fromSamplesAmong(Counter, c.raw, c.buckets, 30*minute, &prev), c.buckets...) {
			got += b.Increase
		}
		if got != c.want {
			t.Errorf("%s: increase %v, want %v", c.name, got, c.want)
		}
	}
}
