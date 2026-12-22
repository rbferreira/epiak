// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/insights"
	"github.com/rbferreira/epiak/internal/sla"
)

const (
	topObjects      = 10
	topAvailability = 10
	maxOpen         = 50
	maxHostsChecked = 300
)

// Builder gathers the figures. Every source is optional: one that fails leaves its section out and
// is logged; the report is never the thing that fails.
type Builder struct {
	DB    *db.DB
	Query sla.Querier // nil: no certificates, disks or backups, and no availability
	// Agents lists the agents behind the server's version; nil leaves the item out.
	Agents func(ctx context.Context) ([]OldAgent, error)
	// Name words an object's coded name in the installation's language; nil keeps it as it is.
	Name func(name string) string
	// OwnHost is Epiak's own host, "" when there is none (spec 111); nil means none.
	OwnHost func(ctx context.Context) (string, error)
	Log     *slog.Logger
}

func (b *Builder) name(s string) string {
	if b.Name != nil {
		return b.Name(s)
	}
	return s
}

func (b *Builder) logf(what string, err error) {
	if b.Log != nil {
		b.Log.Warn("health report: a section was left out", "section", what, "err", err)
	}
}

// resolver maps an object's key to its host, to apply the exclusions.
type resolver struct {
	labels  map[string]map[string]string // host → labels
	checks  map[string]string            // check id → host
	targets map[string]string
}

func (b *Builder) load(ctx context.Context) (*resolver, error) {
	r := &resolver{labels: map[string]map[string]string{}, checks: map[string]string{}, targets: map[string]string{}}
	rows, err := b.DB.Read().QueryContext(ctx, `SELECT name, labels FROM hosts`)
	if err != nil {
		return nil, fmt.Errorf("healthreport: hosts: %w", err)
	}
	for rows.Next() {
		var name, labels string
		if err := rows.Scan(&name, &labels); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m := map[string]string{}
		_ = json.Unmarshal([]byte(labels), &m)
		r.labels[name] = m
	}
	_ = rows.Close()
	for _, q := range []struct {
		sql string
		to  map[string]string
	}{
		{`SELECT CAST(c.id AS TEXT), IFNULL(h.name, '') FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`, r.checks},
		{`SELECT t.name, IFNULL(h.name, '') FROM targets t LEFT JOIN hosts h ON h.id = t.host_id`, r.targets},
	} {
		rows, err := b.DB.Read().QueryContext(ctx, q.sql)
		if err != nil {
			return nil, fmt.Errorf("healthreport: inventory: %w", err)
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				_ = rows.Close()
				return nil, err
			}
			q.to[k] = v
		}
		_ = rows.Close()
	}
	return r, nil
}

// host is the host a root key belongs to; "" for an object with none (Epiak's own).
func (r *resolver) host(key, name string) string {
	kind, id, _ := strings.Cut(key, ":")
	base, _, _ := strings.Cut(id, "/")
	switch kind {
	case "host", "agent":
		return base
	case "check":
		return r.checks[base]
	case "target":
		return r.targets[id]
	case "threshold":
		if parts := strings.Split(name, " · "); len(parts) > 1 {
			if _, ok := r.labels[parts[1]]; ok {
				return parts[1]
			}
		}
	}
	// A container, or a limit on a series that is gone, names its host itself.
	h, coded := insights.HostNamed(key, name)
	if _, ok := r.labels[h]; coded && !ok {
		return ""
	}
	return h
}

// filter says what a report leaves out.
type filter struct {
	r      *resolver
	hosts  map[string]bool
	labels []string
}

func newFilter(r *resolver, s ReportSettings) filter {
	f := filter{r: r, hosts: map[string]bool{}, labels: s.ExcludeLabels}
	for _, h := range s.ExcludeHosts {
		f.hosts[h] = true
	}
	return f
}

func (f filter) active() bool { return len(f.hosts) > 0 || len(f.labels) > 0 }

// hostOut says whether a host (by name) is left out.
func (f filter) hostOut(host string) bool {
	if host == "" {
		return false
	}
	if f.hosts[host] {
		return true
	}
	for _, l := range f.labels {
		k, v, _ := strings.Cut(l, "=")
		if got, ok := f.r.labels[host][strings.TrimSpace(k)]; ok && got == strings.TrimSpace(v) {
			return true
		}
	}
	return false
}

func (f filter) out(key, name string) bool { return f.hostOut(f.r.host(key, name)) }

// Report builds the health report of (from, to] without the check-up.
func (b *Builder) Report(ctx context.Context, s ReportSettings, from, to, now time.Time, loc *time.Location) (*Body, bool, error) {
	res, err := b.load(ctx)
	if err != nil {
		return nil, false, err
	}
	f := newFilter(res, s)
	ins, err := insights.Compute(ctx, b.DB, insights.Params{From: from, To: to, Now: now, Loc: loc, SkipMaintenance: true})
	if err != nil {
		return nil, false, fmt.Errorf("healthreport: insights: %w", err)
	}
	body := &Body{BySeverity: []SeverityRow{}, Objects: []ObjectRow{}, Open: []OpenRow{}, TakenBy: []TakenRow{},
		Intermittent: []Intermittent{}, Availability: []Availability{}}
	roots := map[string]bool{}
	for _, o := range ins.ByObject {
		if f.out(o.Object, o.Name) {
			continue
		}
		roots[o.Object] = true
		body.Opened += o.Incidents
		body.DownS += o.DownS
		if o.Incidents > 0 || o.DownS > 0 {
			body.Objects = append(body.Objects, ObjectRow{Object: o.Object, Name: b.name(o.Name), Incidents: o.Incidents, DownS: o.DownS, OpenNow: o.OpenNow})
		}
		if o.FixDidNotHold != nil && *o.FixDidNotHold > 0 {
			body.Intermittent = append(body.Intermittent, Intermittent{Object: o.Object, Name: b.name(o.Name), Incidents: o.Incidents, Share: *o.FixDidNotHold})
		}
	}
	sort.SliceStable(body.Objects, func(i, j int) bool {
		a, c := body.Objects[i], body.Objects[j]
		if a.Incidents != c.Incidents {
			return a.Incidents > c.Incidents
		}
		return a.DownS > c.DownS
	})
	if len(body.Objects) > topObjects {
		body.Objects = body.Objects[:topObjects]
	}
	sort.SliceStable(body.Intermittent, func(i, j int) bool { return body.Intermittent[i].Share > body.Intermittent[j].Share })
	if len(body.Intermittent) > topObjects {
		body.Intermittent = body.Intermittent[:topObjects]
	}
	if !f.active() { // the noise figure counts everything; with exclusions it would not match the rest
		if v := ins.Overview.Noise.UnstableIncidents.Value; v != nil {
			body.Unstable = int(*v)
		}
	}

	list, err := incident.List(ctx, b.DB, incident.Filter{State: "all", Since: from, Until: to.Add(time.Nanosecond), Limit: 1000})
	if err != nil {
		return nil, false, err
	}
	sev := map[string]int{}
	taken := map[string]int{}
	for _, sn := range list {
		if sn.Maintenance || (sn.Resolution != nil && *sn.Resolution == "merged") || f.out(sn.Root, sn.RootName) {
			continue
		}
		if sn.OpenedAt.After(from) && !sn.OpenedAt.After(to) && roots[sn.Root] {
			sev[sn.Severity]++
			if sn.AcknowledgedBy != nil && *sn.AcknowledgedBy != "" {
				taken[*sn.AcknowledgedBy]++
			} else if sn.Severity != "info" {
				body.NotTaken++
			}
		}
	}
	for _, s := range []string{"critical", "high", "medium", "info"} {
		if sev[s] > 0 {
			body.BySeverity = append(body.BySeverity, SeverityRow{Severity: s, Count: sev[s]})
		}
	}
	for by, n := range taken {
		body.TakenBy = append(body.TakenBy, TakenRow{By: by, Count: n})
	}
	sort.Slice(body.TakenBy, func(i, j int) bool {
		if body.TakenBy[i].Count != body.TakenBy[j].Count {
			return body.TakenBy[i].Count > body.TakenBy[j].Count
		}
		return body.TakenBy[i].By < body.TakenBy[j].By
	})

	open, err := incident.List(ctx, b.DB, incident.Filter{State: "open", Limit: 1000})
	if err != nil {
		return nil, false, err
	}
	rank := map[string]int{"critical": 0, "high": 1, "medium": 2, "info": 3}
	sort.SliceStable(open, func(i, j int) bool { return rank[open[i].Severity] < rank[open[j].Severity] })
	for _, sn := range open {
		if sn.Maintenance || f.out(sn.Root, sn.RootName) {
			continue
		}
		body.OpenTotal++
		if len(body.Open) < maxOpen {
			body.Open = append(body.Open, OpenRow{ID: sn.ID, Severity: sn.Severity, Object: sn.Root, Name: b.name(sn.RootName), Since: sn.OpenedAt})
		}
	}

	b.availability(ctx, body, f, from, to)
	return body, f.active(), nil
}

// awayIn is how long Epiak itself was away in (from, to) (spec 111), by the absences of the period.
func awayIn(as []absence.Absence, from, to time.Time) float64 {
	var s float64
	for _, a := range as {
		start, end := a.Start, a.End
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		s += max(end.Sub(start).Seconds(), 0)
	}
	return s
}

// availability fills the hosts' availability: each host's own host check, maintenance left out.
func (b *Builder) availability(ctx context.Context, body *Body, f filter, from, to time.Time) {
	if b.Query == nil {
		return
	}
	rows, err := b.DB.Read().QueryContext(ctx, `SELECT h.name, c.name FROM hosts h JOIN checks c ON c.id = h.host_check_id
		WHERE c.enabled = 1 ORDER BY h.name LIMIT ?`, maxHostsChecked)
	if err != nil {
		b.logf("availability", err)
		return
	}
	type hc struct{ host, check string }
	var hosts []hc
	for rows.Next() {
		var x hc
		if err := rows.Scan(&x.host, &x.check); err == nil && !f.hostOut(x.host) {
			hosts = append(hosts, x)
		}
	}
	_ = rows.Close()
	own := ""
	if b.OwnHost != nil {
		if own, err = b.OwnHost(ctx); err != nil {
			b.logf("availability", err)
		}
	}
	// One query for every host and one read of the absences, shared (#509).
	absences, err := absence.List(ctx, b.DB, from, to, 100_000)
	if err != nil {
		b.logf("availability", err)
		return
	}
	subjects := make([]sla.Subject, len(hosts))
	for i, h := range hosts {
		subjects[i] = sla.Subject{Host: h.host, Check: h.check, Key: "host:" + h.host, Own: own == h.host}
	}
	reports, err := sla.ComputeMany(ctx, b.Query, b.DB, subjects, absences, from, to)
	if err != nil {
		b.logf("availability", err)
		return
	}
	var all []Availability
	for i, rep := range reports {
		if rep.Percent != nil {
			all = append(all, Availability{Host: hosts[i].host, Percent: *rep.Percent, DownS: rep.DownS})
		}
	}
	body.AvailabilityHosts = len(all)
	body.AwayS = awayIn(absences, from, to)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Percent < all[j].Percent })
	for _, a := range all {
		if math.Round(a.Percent*100) < 10000 && len(body.Availability) < topAvailability { // as it is printed, two digits
			body.Availability = append(body.Availability, a)
		}
	}
}

// Build makes the page of a kind for (from, to]. The check-up needs no period: it is a picture of
// now. A report carries it as its last section when include is set.
func (b *Builder) Build(ctx context.Context, kind string, s Settings, from, to, now time.Time, loc *time.Location) (Content, error) {
	tz := "local"
	if loc != nil {
		tz = loc.String()
	}
	c := Content{Kind: kind, From: from, To: to, TZ: tz, BuiltAt: now}
	res, err := b.load(ctx)
	if err != nil {
		return c, err
	}
	f := newFilter(res, s.Report)
	if kind == KindReport {
		body, excluded, err := b.Report(ctx, s.Report, from, to, now, loc)
		if err != nil {
			return c, err
		}
		c.Report, c.Excluded = body, excluded
		if s.Report.IncludeCheckup {
			c.Checkup = b.Checkup(ctx, f, now)
		}
		return c, nil
	}
	c.Checkup = b.Checkup(ctx, f, now)
	c.Excluded = f.active()
	return c, nil
}

// sortHosts keeps the lists stable.
func sortHosts[T any](xs []T, key func(T) string) {
	slices.SortStableFunc(xs, func(a, b T) int { return strings.Compare(key(a), key(b)) })
}
