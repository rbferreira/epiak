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
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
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
	// Own says the subject is Epiak's own host (spec 111): an absence of Epiak's that was not a
	// clean stop is time down for it.
	Own bool
}

// MaxAbsences is how many of the absences in a period a report lists.
const MaxAbsences = 100

// Absence is a time Epiak was away in the period (spec 111). Down is set on Epiak's own host for an
// absence that was not a clean stop: its machine went off.
type Absence struct {
	absence.Absence
	Down bool `json:"down"`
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
	// Spec 111: the part of the period Epiak was away, counted from when the check existed, and
	// not measured (Epiak's own host counts its unclean absences in DownS instead); the absences
	// that overlap the period, newest first, at most MaxAbsences; and whether this is Epiak's own host.
	AwayS     float64   `json:"away_s"`
	Absences  []Absence `json:"absences"`
	EpiakHost bool      `json:"epiak_host"`
}

// Compute builds the report of s over (from, to]. With includeMaintenance, time in maintenance
// counts like any other; by default it is left out of the percentage and reported apart
// (clarification of 2026-10-14).
func Compute(ctx context.Context, q Querier, d *db.DB, s Subject, from, to time.Time, includeMaintenance bool) (Report, error) {
	r := Report{From: from, To: to, IncludeMaintenance: includeMaintenance, Incidents: []incident.Snapshot{}, Absences: []Absence{}, EpiakHost: s.Own}
	if !to.After(from) {
		return r, fmt.Errorf("sla: the period ends before it starts")
	}
	sel := fmt.Sprintf(`%s{check=%s,host=%s}`, checks.MetricSeconds, query.Quote(s.Check), query.Quote(s.Host))
	expr := fmt.Sprintf(`sum by (state, maintenance) (sum_over_time(%s[%ds]))`, sel, int64(to.Sub(from).Seconds()))
	samples, err := q.Vector(ctx, expr, to)
	if err != nil {
		return r, err
	}
	r.tally(samples, includeMaintenance)
	if err := away(ctx, d, s, from, to, nil, &r); err != nil {
		return r, err
	}
	r.percent()
	r.Incidents, err = incident.List(ctx, d, incident.Filter{State: "all", Object: s.Key, Since: from, Until: to, Limit: 1000})
	return r, err
}

// ComputeMany is Compute for many hosts' own checks at once, as the health report needs them: one
// query for all of them, and the absences of the period (what absence.List gives for it) read once
// by the caller and shared. The figures are Compute's; the incidents and the list of absences are
// left out. Every subject has a Host. The reports come in the order of the subjects.
func ComputeMany(ctx context.Context, q Querier, d *db.DB, subjects []Subject, absences []absence.Absence, from, to time.Time) ([]Report, error) {
	if !to.After(from) {
		return nil, fmt.Errorf("sla: the period ends before it starts")
	}
	out := make([]Report, len(subjects))
	if len(subjects) == 0 {
		return out, nil
	}
	hosts, names := make([]string, len(subjects)), make([]string, len(subjects))
	for i, s := range subjects {
		hosts[i], names[i] = regexp.QuoteMeta(s.Host), regexp.QuoteMeta(s.Check)
	}
	expr := fmt.Sprintf(`sum by (host, check, state, maintenance) (sum_over_time(%s{host=~%s,check=~%s}[%ds]))`,
		checks.MetricSeconds, query.Quote(strings.Join(hosts, "|")), query.Quote(strings.Join(names, "|")), int64(to.Sub(from).Seconds()))
	samples, err := q.Vector(ctx, expr, to)
	if err != nil {
		return nil, err
	}
	type pair struct{ host, check string }
	by := map[pair][]query.Sample{}
	for _, smp := range samples {
		p := pair{smp.Labels["host"], smp.Labels["check"]}
		by[p] = append(by[p], smp)
	}
	for i, s := range subjects {
		r := Report{From: from, To: to, EpiakHost: s.Own}
		r.tally(by[pair{s.Host, s.Check}], false)
		if err := away(ctx, d, s, from, to, &absences, &r); err != nil {
			return nil, err
		}
		r.percent()
		out[i] = r
	}
	return out, nil
}

// tally fills the times of a report from the samples of its check, by state and maintenance.
func (r *Report) tally(samples []query.Sample, includeMaintenance bool) {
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
	r.NoDataS = max(r.To.Sub(r.From).Seconds()-observed, 0)
	r.MaintenanceS = upIn + downIn
	r.UpS, r.DownS = upOut, downOut
	if includeMaintenance {
		r.UpS, r.DownS = upOut+upIn, downOut+downIn
	}
}

// percent is the availability: time up over time observed; nil when nothing was observed.
func (r *Report) percent() {
	if total := r.UpS + r.DownS; total > 0 {
		p := r.UpS / total * 100
		r.Percent = &p
	}
}

// away fills what the report says of the times Epiak was away: from when the check existed, each
// absence's part of the period is not measured, or, on Epiak's own host when the stop was not
// clean, down. Nothing else is inferred. shared is the absences of (from, to) already read, or nil
// to read them here; with r.Absences nil, the list of them is not made.
func away(ctx context.Context, d *db.DB, s Subject, from, to time.Time, shared *[]absence.Absence, r *Report) error {
	since := from
	if created, ok := checkCreated(ctx, d, s); ok && created.After(since) {
		since = created
	}
	if !to.After(since) {
		return nil
	}
	var all []absence.Absence
	if shared != nil {
		all = *shared // a few that end before since are in it: they count for nothing below
	} else {
		var err error
		if all, err = absence.List(ctx, d, since, to, 100_000); err != nil {
			return err
		}
	}
	slices.SortFunc(all, func(a, b absence.Absence) int { return a.Start.Compare(b.Start) })
	covered := since // what is counted already, should two absences overlap
	for _, a := range all {
		down := ownDown(s, a)
		start, end := a.Start, a.End
		if start.Before(covered) {
			start = covered
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			if down {
				// Time down is no longer time with no data: the parts add up to the period.
				r.DownS += end.Sub(start).Seconds()
				r.NoDataS = max(r.NoDataS-end.Sub(start).Seconds(), 0)
			} else {
				r.AwayS += end.Sub(start).Seconds()
			}
			covered = end
		}
	}
	for i := len(all) - 1; r.Absences != nil && i >= 0 && len(r.Absences) < MaxAbsences; i-- {
		a := all[i]
		r.Absences = append(r.Absences, Absence{Absence: a, Down: ownDown(s, a)})
	}
	return nil
}

// OwnDownMin is how long Epiak must have been away for its own host to count as down whatever the
// way it stopped: a restart for an upgrade takes seconds and is only time not measured.
const OwnDownMin = 2 * time.Minute

// ownDown says whether an absence is time down for the subject: only for Epiak's own host, when
// Epiak did not stop cleanly or was away for OwnDownMin or more. While Epiak was off, so was the
// service that host is there for, however it stopped.
func ownDown(s Subject, a absence.Absence) bool {
	return s.Own && (a.How == absence.Unclean || a.End.Sub(a.Start) >= OwnDownMin)
}

// checkCreated is when the subject's check was created; false when it is not known (a check
// removed since), and then the whole period counts.
func checkCreated(ctx context.Context, d *db.DB, s Subject) (time.Time, bool) {
	var v string
	if err := d.Read().QueryRowContext(ctx, `SELECT c.created_at FROM checks c LEFT JOIN hosts h ON h.id = c.host_id
		WHERE c.name = ? AND IFNULL(h.name, '') = ?`, s.Check, s.Host).Scan(&v); err != nil {
		return time.Time{}, false
	}
	t, err := db.ParseTime(v)
	return t, err == nil
}
