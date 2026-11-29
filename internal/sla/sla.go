// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package sla computes availability reports from the check series (spec 002, Story 6; research
// R5, R13). Every scheduled run of a check adds its interval in seconds to the series of its
// state and maintenance, so availability is a ratio of sums: time-weighted, and exact over rolled
// up data, which keeps sums exactly.
package sla

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/query"
)

// Querier runs an instant query: query.Engine.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// Subject is what a report is about: one check, by its series labels and object key.
type Subject struct {
	Host  string // "" for a standalone check
	Check string
	Key   string // the object incidents name: host:<name> for a host check, check:<id> otherwise
}

// Report is an availability report (contract Availability).
type Report struct {
	From               time.Time           `json:"from"`
	To                 time.Time           `json:"to"`
	IncludeMaintenance bool                `json:"include_maintenance"`
	Percent            *float64            `json:"availability_percent"` // nil when nothing was observed
	UpS                float64             `json:"up_s"`
	DownS              float64             `json:"down_s"`
	MaintenanceS       float64             `json:"maintenance_s"`
	NoDataS            float64             `json:"no_data_s"`
	Incidents          []incident.Snapshot `json:"incidents"`
}

// quote makes a label value safe inside a PromQL string.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// Compute builds the report of s over (from, to]. With includeMaintenance, time in maintenance
// counts like any other; by default it is left out of the percentage and reported apart
// (clarification of 2026-10-14).
func Compute(ctx context.Context, q Querier, d *db.DB, s Subject, from, to time.Time, includeMaintenance bool) (Report, error) {
	r := Report{From: from, To: to, IncludeMaintenance: includeMaintenance, Incidents: []incident.Snapshot{}}
	if !to.After(from) {
		return r, fmt.Errorf("sla: the period ends before it starts")
	}
	sel := fmt.Sprintf(`%s{check=%s,host=%s}`, checks.MetricSeconds, quote(s.Check), quote(s.Host))
	expr := fmt.Sprintf(`sum by (state, maintenance) (sum_over_time(%s[%ds]))`, sel, int64(to.Sub(from).Seconds()))
	samples, err := q.Vector(ctx, expr, to)
	if err != nil {
		return r, err
	}
	var upIn, downIn, upOut, downOut float64
	for _, smp := range samples {
		inMaint := smp.Labels["maintenance"] == "true"
		switch {
		case smp.Labels["state"] == "up" && inMaint:
			upIn += smp.Value
		case smp.Labels["state"] == "up":
			upOut += smp.Value
		case inMaint:
			downIn += smp.Value
		default:
			downOut += smp.Value
		}
	}
	observed := upIn + downIn + upOut + downOut
	r.NoDataS = max(to.Sub(from).Seconds()-observed, 0)
	r.MaintenanceS = upIn + downIn
	r.UpS, r.DownS = upOut, downOut
	if includeMaintenance {
		r.UpS, r.DownS = upOut+upIn, downOut+downIn
	}
	if total := r.UpS + r.DownS; total > 0 {
		p := r.UpS / total * 100
		r.Percent = &p
	}
	r.Incidents, err = incident.List(ctx, d, incident.Filter{State: "all", Object: s.Key, Since: from, Until: to, Limit: 1000})
	return r, err
}
