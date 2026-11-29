// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package cause

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The metric rule's shape (research R5): 15-minute values, the last hour against the seven days
// before it.
const (
	metricStep     = 15 * time.Minute
	metricRecent   = time.Hour
	metricBaseline = 7 * 24 * time.Hour
	metricMinData  = 24 * time.Hour
	metricMost     = 2
)

// labels that name where a series comes from, not what it measures.
var plainLabels = map[string]bool{"__name__": true, "host": true, "job": true, "instance": true}

type excess struct {
	c     Candidate
	score float64
}

// metrics are the host's package chart series whose last hour left their seven-day range.
func (f *Finder) metrics(ctx context.Context, g graph, o Opening) []Candidate {
	host := g.hostOf(o.Root)
	if host == "" {
		return nil
	}
	recentFrom := o.OpenedAt.Add(-metricRecent)
	start := recentFrom.Add(-metricBaseline)
	var found []excess
	for _, chart := range f.Charts(ctx, host) {
		for _, s := range chart.Series {
			if s.Label == "total" {
				continue // a size, not a load: it changes when the hardware does
			}
			expr := strings.ReplaceAll(s.Expr, "$window", "15m")
			series, err := f.Query.Matrix(ctx, expr, start, o.OpenedAt, metricStep)
			if err != nil {
				if ctx.Err() != nil {
					return pick(found)
				}
				f.warn(err, "metrics")
				continue
			}
			for _, ser := range series {
				if e, ok := judge(ser.Times, ser.Values, recentFrom); ok {
					name := chart.ID
					if s.Label != "" {
						name += " " + s.Label
					}
					if extra := extraLabels(ser.Labels); extra != "" {
						name += " " + extra
					}
					e.c.Series = name
					e.c.Params = map[string]string{"host": host, "chart": chart.ID, "series": s.Label, "where": extraLabels(ser.Labels),
						"unit": chart.Unit, "value": fmtFloat(*e.c.Value), "low": fmtFloat(*e.c.Low), "high": fmtFloat(*e.c.High)}
					e.c.Ref = "chart:" + host + "/" + chart.ID + "@" + strconv.FormatInt(e.c.At.Unix(), 10)
					found = append(found, e)
				}
			}
		}
	}
	return pick(found)
}

func pick(found []excess) []Candidate {
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	var out []Candidate
	for i := 0; i < len(found) && i < metricMost; i++ {
		out = append(out, found[i].c)
	}
	return out
}

// judge compares the values from recentFrom on with the range before it. A series counts when the
// last hour goes past the range by more than 5% of the range, and by more than 1% of the value
// itself, so a flat series does not count for noise.
func judge(times []int64, values []float64, recentFrom time.Time) (excess, bool) {
	cut := recentFrom.UnixMilli()
	lo, hi := math.Inf(1), math.Inf(-1)
	rlo, rhi := math.Inf(1), math.Inf(-1)
	var first, last, rloAt, rhiAt int64 = -1, -1, 0, 0
	for i, t := range times {
		v := values[i]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		if t < cut {
			if first < 0 {
				first = t
			}
			last = t
			lo, hi = math.Min(lo, v), math.Max(hi, v)
			continue
		}
		if v < rlo {
			rlo, rloAt = v, t
		}
		if v > rhi {
			rhi, rhiAt = v, t
		}
	}
	if first < 0 || time.Duration(last-first)*time.Millisecond < metricMinData || math.IsInf(rhi, -1) {
		return excess{}, false
	}
	rng := hi - lo
	floor := 0.01 * math.Max(math.Abs(hi), math.Abs(lo))
	margin := math.Max(0.05*rng, floor)
	scale := math.Max(rng, floor)
	if scale == 0 {
		scale = 1
	}
	var (
		value float64
		at    int64
		diff  float64
	)
	switch {
	case rhi-hi > margin && rhi-hi >= lo-rlo:
		value, at, diff = rhi, rhiAt, rhi-hi
	case lo-rlo > margin:
		value, at, diff = rlo, rloAt, lo-rlo
	default:
		return excess{}, false
	}
	low, high := lo, hi
	return excess{c: Candidate{Kind: Metric, At: time.UnixMilli(at).UTC(), Value: &value, Low: &low, High: &high}, score: diff / scale}, true
}

func extraLabels(l map[string]string) string {
	var keys []string
	for k := range l {
		if !plainLabels[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, l[k])
	}
	return strings.Join(parts, " ")
}

func fmtFloat(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }
