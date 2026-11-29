// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

// Matrixer runs range queries: query.Engine.
type Matrixer interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
}

// The raw metrics window of ADR-0016: an hour before the opening to the recovery, at most 6 hours,
// one row a minute.
const (
	rawBefore = time.Hour
	rawMost   = 6 * time.Hour
	rawStep   = time.Minute
)

// rawSeries are the host's main series, as node_exporter names them.
var rawSeries = []struct{ name, expr string }{
	{"cpu", `clamp(1 - avg(rate(node_cpu_seconds_total{host=H,mode="idle"}[2m])), 0, 1)`},
	{"memory", `1 - sum(node_memory_MemAvailable_bytes{host=H}) / sum(node_memory_MemTotal_bytes{host=H})`},
	{"swap", `1 - sum(node_memory_SwapFree_bytes{host=H}) / sum(node_memory_SwapTotal_bytes{host=H})`},
	{"load1", `max(node_load1{host=H})`},
	{"disk_bytes_s", `sum(rate(node_disk_read_bytes_total{host=H}[2m])) + sum(rate(node_disk_written_bytes_total{host=H}[2m]))`},
	{"net_bytes_s", `sum(rate(node_network_receive_bytes_total{host=H,device!="lo"}[2m])) + sum(rate(node_network_transmit_bytes_total{host=H,device!="lo"}[2m]))`},
}

// RawMetrics writes a host's main series around an incident as a compact table: a time column
// and one column per series, one row a minute. "" when the host has none.
func RawMetrics(ctx context.Context, q Matrixer, host string, opened time.Time, resolved *time.Time, now time.Time) (string, error) {
	start := opened.Add(-rawBefore)
	end := now
	if resolved != nil && resolved.Before(end) {
		end = *resolved
	}
	if end.Sub(start) > rawMost {
		end = start.Add(rawMost)
	}
	quoted := strconv.Quote(host)
	cols := map[string]map[int64]float64{}
	var names []string
	times := map[int64]bool{}
	for _, s := range rawSeries {
		res, err := q.Matrix(ctx, strings.ReplaceAll(s.expr, "host=H", "host="+quoted), start, end, rawStep)
		if err != nil {
			return "", err
		}
		if len(res) == 0 {
			continue
		}
		col := map[int64]float64{}
		for i, t := range res[0].Times {
			if v := res[0].Values[i]; !math.IsNaN(v) && !math.IsInf(v, 0) {
				col[t] = v
				times[t] = true
			}
		}
		if len(col) > 0 {
			cols[s.name] = col
			names = append(names, s.name)
		}
	}
	if len(names) == 0 {
		return "", nil
	}
	ts := make([]int64, 0, len(times))
	for t := range times {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	var w strings.Builder
	fmt.Fprintf(&w, "## Raw metrics of %s (UTC, one row a minute; cpu, memory and swap are fractions of 1)\n\n", host)
	w.WriteString("time," + strings.Join(names, ",") + "\n")
	for _, t := range ts {
		w.WriteString(time.UnixMilli(t).UTC().Format("15:04"))
		for _, n := range names {
			w.WriteByte(',')
			if v, ok := cols[n][t]; ok {
				w.WriteString(strconv.FormatFloat(v, 'g', 3, 64))
			}
		}
		w.WriteByte('\n')
	}
	return w.String(), nil
}
