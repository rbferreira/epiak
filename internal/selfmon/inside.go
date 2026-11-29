// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package selfmon

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

// Profile is one of the reference profiles of ADR-0011.
type Profile string

// The profiles of ADR-0011.
const (
	Small    Profile = "small"
	Standard Profile = "standard"
)

// Where a budget comes from.
const (
	BasisADR     = "adr-0011" // a limit the ADR states
	BasisDerived = "derived"  // worked out from what the ADR measured or limits elsewhere
)

// budgets are the limits of ADR-0011 for one profile.
type budgets struct {
	memoryBytes float64 // peak RSS
	cpuPercent  float64 // average CPU, in percent of one vCPU
	diskBytes   float64 // projected for five years
	series      float64 // derived: 216 series per host of the profile
	querySecs   float64 // derived: p95 of one query, under the page limit of 500 ms
}

var table = map[Profile]budgets{
	Small:    {memoryBytes: 384 << 20, cpuPercent: 25, diskBytes: 6e9, series: 10_800, querySecs: 0.5},
	Standard: {memoryBytes: 1536 << 20, cpuPercent: 25, diskBytes: 30e9, series: 108_000, querySecs: 0.5},
}

// Measure is one figure of the page: now, against its budget, with the expression of its history.
type Measure struct {
	ID     string   `json:"id"`
	Unit   string   `json:"unit"` // the chart units: bytes, percent, seconds, none
	Value  *float64 `json:"value"`
	Budget *float64 `json:"budget"`
	Basis  string   `json:"basis,omitempty"`
	Over   bool     `json:"over"`
	Query  string   `json:"query"` // PromQL of the history; $window is the rate window
}

// Inside is the answer of GET /status/inside.
type Inside struct {
	Profile        Profile   `json:"profile"`
	ProfileAssumed bool      `json:"profile_assumed"`
	Measures       []Measure `json:"measures"`
}

// Querier runs an instant query: query.Engine.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

const self = `{job="epiak"}`

func p95(metric string) string {
	return "histogram_quantile(0.95, sum by (le) (rate(" + metric + "_bucket" + self + "[$window])))"
}

// definition is one measure before it has a value.
type definition struct {
	id, unit, query string
	budget          func(budgets) float64
	basis           string
	disk            bool // the current value is the storage's size, not the series
}

var definitions = []definition{
	{id: "memory", unit: "bytes", query: "process_resident_memory_bytes" + self,
		budget: func(b budgets) float64 { return b.memoryBytes }, basis: BasisADR},
	{id: "cpu", unit: "percent", query: "rate(process_cpu_seconds_total" + self + "[$window]) * 100",
		budget: func(b budgets) float64 { return b.cpuPercent }, basis: BasisADR},
	{id: "series", unit: "none", query: "prometheus_tsdb_head_series" + self,
		budget: func(b budgets) float64 { return b.series }, basis: BasisDerived},
	{id: "scheduler_lag", unit: "seconds", query: p95("epiak_check_scheduler_lag_seconds")},
	{id: "query_latency", unit: "seconds", query: p95("epiak_query_duration_seconds"),
		budget: func(b budgets) float64 { return b.querySecs }, basis: BasisDerived},
	{id: "disk", unit: "bytes", disk: true,
		query:  "prometheus_tsdb_storage_blocks_bytes" + self + " + prometheus_tsdb_wal_storage_size_bytes" + self,
		budget: func(b budgets) float64 { return b.diskBytes }, basis: BasisADR},
	{id: "agents", unit: "none", query: "epiak_agents_connected" + self},
	// Spec 091: every window that is due is built; one that keeps failing holds back the windows
	// over it and the deletion of its data.
	{id: "rollup_failing", unit: "none", query: "epiak_rollup_failing_windows" + self,
		budget: func(budgets) float64 { return 0 }, basis: BasisDerived},
}

// Report reads every measure now. diskBytes gives the storage's size (nil: read from the series).
// A measure with no data yet has a null value, never a zero.
func Report(ctx context.Context, q Querier, p Profile, assumed bool, diskBytes func() int64, now time.Time) (Inside, error) {
	b, ok := table[p]
	if !ok {
		p, assumed = Standard, true
		b = table[p]
	}
	out := Inside{Profile: p, ProfileAssumed: assumed, Measures: make([]Measure, 0, len(definitions))}
	for _, d := range definitions {
		m := Measure{ID: d.id, Unit: d.unit, Query: d.query}
		if d.disk && diskBytes != nil {
			v := float64(diskBytes())
			m.Value = &v
		} else {
			samples, err := q.Vector(ctx, strings.ReplaceAll(d.query, "$window", "5m"), now)
			if err != nil {
				return Inside{}, err
			}
			if len(samples) > 0 && !math.IsNaN(samples[0].Value) && !math.IsInf(samples[0].Value, 0) {
				v := samples[0].Value
				m.Value = &v
			}
		}
		if d.budget != nil {
			lim := d.budget(b)
			m.Budget, m.Basis = &lim, d.basis
			m.Over = m.Value != nil && *m.Value > lim
		}
		out.Measures = append(out.Measures, m)
	}
	return out, nil
}
