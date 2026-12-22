// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package statuspages

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

// Days is how many daily blocks a page's strip has (spec 055, FR-004).
const Days = 90

const cacheFor = time.Minute

// The states a page shows.
const (
	Operational = "operational"
	Degraded    = "degraded"
	Down        = "down"
	Maintenance = "maintenance"
	Unknown     = "unknown"
)

// Inventory is the part of the inventory a page reads.
type Inventory interface {
	GetHost(ctx context.Context, name string) (inventory.Host, error)
	GetCheck(ctx context.Context, id int64) (inventory.Check, error)
	ListHosts(ctx context.Context) ([]inventory.Host, error)
}

// States is the incident engine's view of every object.
type States interface {
	Objects(at time.Time) map[string]incident.ObjectState
}

// Series is the query engine: the check series, over days.
type Series interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
	Vector(ctx context.Context, qs string, ts time.Time) ([]query.Sample, error)
}

// Public is a page as anyone with its link sees it. Everything here was chosen by the
// administrator: the page's name and, per entry, its display name. No host name, address, label,
// check name or incident wording is ever part of it.
type Public struct {
	Name        string        `json:"name"`
	GeneratedAt time.Time     `json:"generated_at"`
	Entries     []PublicEntry `json:"entries"`
}

// PublicEntry is one row of a public page.
type PublicEntry struct {
	Name          string           `json:"name"`
	State         string           `json:"state"`
	UptimePercent *float64         `json:"uptime_percent"`
	Days          []*float64       `json:"days"` // oldest first, UTC days, null when nothing was observed
	Incidents     []PublicIncident `json:"incidents"`
}

// PublicIncident is an open incident of an entry. Its title is the entry's display name.
type PublicIncident struct {
	Title    string    `json:"title"`
	OpenedAt time.Time `json:"opened_at"`
}

// Builder makes the public answer of a page.
type Builder struct {
	DB        *db.DB
	Clock     clock.Clock
	Inventory Inventory
	States    States
	Series    Series

	mu     sync.Mutex
	cache  map[int64]cached
	flight map[int64]*sync.Mutex // one computation of a page at a time
}

type cached struct {
	version time.Time // the page's last change, so an edit is live at once
	at      time.Time
	answer  Public
}

// Build returns the public answer of p, computed at most once a minute per page.
func (b *Builder) Build(ctx context.Context, p Page) (Public, error) {
	if pub, ok := b.fresh(p, b.Clock.Now()); ok {
		return pub, nil
	}
	// Requests that arrive together on a cold cache wait for one computation and share its answer.
	b.mu.Lock()
	if b.flight == nil {
		b.flight = map[int64]*sync.Mutex{}
	}
	fl := b.flight[p.ID]
	if fl == nil {
		fl = &sync.Mutex{}
		b.flight[p.ID] = fl
	}
	b.mu.Unlock()
	fl.Lock()
	defer fl.Unlock()
	now := b.Clock.Now()
	if pub, ok := b.fresh(p, now); ok {
		return pub, nil
	}
	pub, err := b.compute(ctx, p, now)
	if err != nil {
		return Public{}, err
	}
	b.mu.Lock()
	if b.cache == nil {
		b.cache = map[int64]cached{}
	}
	b.cache[p.ID] = cached{version: p.UpdatedAt, at: now, answer: pub}
	b.mu.Unlock()
	return pub, nil
}

// fresh is the cached answer of p, when it is still good.
func (b *Builder) fresh(p Page, now time.Time) (Public, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.cache[p.ID]
	if ok && c.version.Equal(p.UpdatedAt) && now.Sub(c.at) < cacheFor && !now.Before(c.at) {
		return c.answer, true
	}
	return Public{}, false
}

// member is one object an entry stands for.
type member struct {
	key              string
	host, check      string
	disabled, absent bool
}

func (b *Builder) compute(ctx context.Context, p Page, now time.Time) (Public, error) {
	objs := b.States.Objects(now)
	var hosts []inventory.Host // listed once, if a label needs it
	pub := Public{Name: p.Name, GeneratedAt: now.UTC(), Entries: make([]PublicEntry, 0, len(p.Entries))}
	for _, e := range p.Entries {
		var ms []member
		switch e.Kind {
		case KindHost:
			h, err := b.Inventory.GetHost(ctx, e.Ref)
			ms = []member{hostMember(h, err)}
		case KindCheck:
			ms = []member{b.checkMember(ctx, e.Ref)}
		case KindLabel:
			if hosts == nil {
				var err error
				if hosts, err = b.Inventory.ListHosts(ctx); err != nil {
					return Public{}, err
				}
			}
			k, v, _ := strings.Cut(e.Ref, "=")
			for _, h := range hosts {
				if h.Labels[k] == v {
					ms = append(ms, hostMember(h, nil))
				}
			}
		}
		out, err := b.entry(ctx, e, ms, objs, now)
		if err != nil {
			return Public{}, err
		}
		pub.Entries = append(pub.Entries, out)
	}
	return pub, nil
}

func hostMember(h inventory.Host, err error) member {
	if err != nil {
		return member{absent: true}
	}
	m := member{key: h.Key(), host: h.Name, disabled: h.Disabled}
	if h.HostCheck != nil { // without a host check there is no series: the state is the engine's
		m.check = *h.HostCheck
	}
	return m
}

func (b *Builder) checkMember(ctx context.Context, ref string) member {
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil {
		return member{absent: true}
	}
	c, err := b.Inventory.GetCheck(ctx, id)
	if err != nil {
		return member{absent: true}
	}
	m := member{key: c.Key(), host: c.Host, check: c.Name}
	if c.Host != "" {
		if h, err := b.Inventory.GetHost(ctx, c.Host); err == nil {
			m.disabled = h.Disabled
			if h.HostCheck != nil && *h.HostCheck == c.Name {
				m.key = h.Key()
			}
		}
	}
	return m
}

func (b *Builder) entry(ctx context.Context, e Entry, ms []member, objs map[string]incident.ObjectState, now time.Time) (PublicEntry, error) {
	out := PublicEntry{Name: e.DisplayName, State: Unknown, Days: make([]*float64, Days), Incidents: []PublicIncident{}}
	var states []string
	seen := map[int64]bool{}
	up := make([]float64, Days)
	down := make([]float64, Days)
	for _, m := range ms {
		if m.absent {
			continue
		}
		st := stateOf(m, objs)
		if st != Unknown && st != Down {
			// an open incident that impacts an object still up is a degradation
			inc, err := incident.List(ctx, b.DB, incident.Filter{State: "open", Object: m.key, Limit: 50})
			if err != nil {
				return out, err
			}
			for _, s := range inc {
				if s.MergedInto != nil || s.Maintenance {
					continue
				}
				if st == Operational {
					st = Degraded
				}
				if !seen[s.ID] {
					seen[s.ID] = true
					out.Incidents = append(out.Incidents, PublicIncident{Title: e.DisplayName, OpenedAt: s.OpenedAt})
				}
			}
		} else if st == Down {
			inc, err := incident.List(ctx, b.DB, incident.Filter{State: "open", Object: m.key, Limit: 50})
			if err != nil {
				return out, err
			}
			for _, s := range inc {
				if s.MergedInto == nil && !s.Maintenance && !seen[s.ID] {
					seen[s.ID] = true
					out.Incidents = append(out.Incidents, PublicIncident{Title: e.DisplayName, OpenedAt: s.OpenedAt})
				}
			}
		}
		states = append(states, st)
		if m.check == "" {
			continue
		}
		if err := b.days(ctx, m, now, up, down); err != nil {
			return out, err
		}
	}
	out.State = combine(states)
	sortIncidents(out.Incidents)
	var tu, td float64
	for i := range Days {
		tu, td = tu+up[i], td+down[i]
		if up[i]+down[i] > 0 {
			p := up[i] / (up[i] + down[i]) * 100
			out.Days[i] = &p
		}
	}
	if tu+td > 0 {
		p := tu / (tu + td) * 100
		out.UptimePercent = &p
	}
	return out, nil
}

func sortIncidents(in []PublicIncident) {
	slices.SortStableFunc(in, func(a, b PublicIncident) int { return a.OpenedAt.Compare(b.OpenedAt) })
}

// stateOf maps the engine's state of one object to a page state.
func stateOf(m member, objs map[string]incident.ObjectState) string {
	if m.disabled {
		return Unknown
	}
	switch objs[m.key].State {
	case "up":
		return Operational
	case "down", "impacted":
		return Down
	case "maintenance", "restarting": // spec 116: a machine that restarts is shown as one in maintenance
		return Maintenance
	}
	return Unknown
}

// combine is the state of a row that stands for several objects: some down is degraded, all down is
// down; objects that say nothing (unknown) count only when nothing else does.
func combine(states []string) string {
	var n, down, degraded, maint, ok int
	for _, s := range states {
		switch s {
		case Down:
			down++
		case Degraded:
			degraded++
		case Maintenance:
			maint++
		case Operational:
			ok++
		default:
			continue
		}
		n++
	}
	switch {
	case n == 0:
		return Unknown
	case down == n:
		return Down
	case down > 0 || degraded > 0:
		return Degraded
	case ok == 0 && maint > 0:
		return Maintenance
	}
	return Operational
}

// days adds the observed seconds of m, day by day over the last Days UTC days, to up and down.
// Time in maintenance is left out, as in the availability report.
func (b *Builder) days(ctx context.Context, m member, now time.Time, up, down []float64) error {
	today := now.UTC().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, -(Days - 1)) // the first block's day
	sel := fmt.Sprintf(`%s{check=%s,host=%s,maintenance="false"}`, checks.MetricSeconds, query.Quote(m.check), query.Quote(m.host))
	// The closed days: evaluated at each day's end over the day before it.
	ser, err := b.Series.Matrix(ctx, fmt.Sprintf(`sum by (state) (sum_over_time(%s[1d]))`, sel),
		first.Add(24*time.Hour), today, 24*time.Hour)
	if err != nil {
		return err
	}
	for _, s := range ser {
		for i, t := range s.Times {
			day := int(time.UnixMilli(t).UTC().Sub(first)/(24*time.Hour)) - 1
			if day < 0 || day >= Days-1 {
				continue
			}
			add(up, down, day, s.Labels["state"], s.Values[i])
		}
	}
	// Today so far.
	if secs := int64(now.UTC().Sub(today).Seconds()); secs >= 1 {
		smp, err := b.Series.Vector(ctx, fmt.Sprintf(`sum by (state) (sum_over_time(%s[%ds]))`, sel, secs), now)
		if err != nil {
			return err
		}
		for _, s := range smp {
			add(up, down, Days-1, s.Labels["state"], s.Value)
		}
	}
	return nil
}

func add(up, down []float64, day int, state string, v float64) {
	if v <= 0 {
		return
	}
	if state == "up" {
		up[day] += v
	} else {
		down[day] += v
	}
}
