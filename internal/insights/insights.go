// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package insights computes how incidents behaved over a period (spec 008): counts against the
// previous period, response and recovery times, the objects and labels that fail most, and the
// noise Epiak's grouping kept away. It reads what spec 002 stores and stores nothing; the counting
// rules are in specs/008-insights-screen/research.md.
package insights

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Params is one request.
type Params struct {
	From, To  time.Time
	Now       time.Time
	Loc       *time.Location // the zone of buckets, hours and weekdays
	TZ        string         // how the request named it, echoed in the range
	Retention time.Duration  // history retention; zero for none
	Search    string         // part of an object's name, any case
	Label     string         // key=value on the object's host
	LabelKey  string         // asks for the breakdown by this key
	// SkipMaintenance leaves out the incidents opened under planned maintenance: a report that adds
	// them to the time down would count work that was meant.
	SkipMaintenance bool
}

const (
	topN          = 10
	topLabelSlots = 5
)

var severities = []string{"critical", "high", "medium", "info"}

// Compute builds the report for p.
func Compute(ctx context.Context, d *db.DB, p Params) (Report, error) {
	loc, tz := p.Loc, p.TZ
	if loc == nil {
		loc = time.UTC
	}
	if tz == "" {
		tz = "local"
	}
	from, to := p.From, p.To
	var clamped *time.Time
	var limit time.Time
	if p.Retention > 0 {
		limit = p.Now.Add(-p.Retention)
		if from.Before(limit) {
			c := from
			clamped, from = &c, limit
		}
	}
	if from.After(to) {
		from = to
	}
	cur := period{from, to}

	old, err := oldest(ctx, d)
	if err != nil {
		return Report{}, err
	}
	prevFrom := from.Add(-to.Sub(from))
	hasPrev := old != nil && !prevFrom.Before(*old) && (limit.IsZero() || !prevFrom.Before(limit)) && to.After(from)
	loadFrom := from
	if hasPrev {
		loadFrom = prevFrom
	}

	all, err := loadRows(ctx, d, loadFrom, to)
	if err != nil {
		return Report{}, err
	}
	if p.SkipMaintenance {
		all = slices.DeleteFunc(all, func(r row) bool { return r.maintenance })
	}
	objs, err := loadObjects(ctx, d)
	if err != nil {
		return Report{}, err
	}
	names := map[string]string{} // root → its latest display name
	for _, r := range all {
		names[r.root] = r.name
	}
	match := matcher(objs, names, p.Search, p.Label)
	var rows []row
	byRoot := map[string][]row{}
	for _, r := range all {
		if match(r.root) {
			rows = append(rows, r)
			byRoot[r.root] = append(byRoot[r.root], r)
		}
	}
	allDels, err := loadDeliveries(ctx, d, loadFrom, to)
	if err != nil {
		return Report{}, err
	}
	var dels []delivery
	for _, dl := range allDels {
		if match(dl.root) {
			dels = append(dels, dl)
		}
	}

	now := cur.tally(rows, byRoot, dels, p.Now)
	var prev *tally
	if hasPrev {
		t := period{prevFrom, from}.tally(rows, byRoot, dels, p.Now)
		prev = &t
	}
	b := newBuckets(from, to, loc)

	rep := Report{Range: Range{From: from, To: to, ClampedFrom: clamped, Granularity: b.granularity(), TZ: tz,
		Filtered: p.Search != "" || p.Label != ""}}
	if hasPrev {
		rep.Range.PreviousFrom = &prevFrom
	}
	var prevP *period
	if hasPrev {
		prevP = &period{prevFrom, from}
	}
	rep.Overview = overview(rows, objs, names, cur, prevP, b, now, prev)
	rep.Reliability = reliability(rows, cur, b, now, prev)
	rep.ByObject = byObject(rows, byRoot, objs, names, cur, p.Now)
	rep.LabelKeys = labelKeys(rep.ByObject, objs)
	if p.LabelKey != "" {
		rep.ByLabel = byLabel(p.LabelKey, rows, byRoot, objs, names, cur, b, p.Now)
	}
	if rep.ProbableCause, err = causeRates(ctx, d, rows, cur); err != nil {
		return Report{}, err
	}
	if rep.PromQL, err = promqlRates(ctx, d, cur); err != nil {
		return Report{}, err
	}
	return rep, nil
}

func (p period) tally(rows []row, byRoot map[string][]row, dels []delivery, now time.Time) tally {
	return count(rows, byRoot, dels, p, now)
}

// matcher keeps the roots whose name contains search, any case, and whose host carries label, as
// the overview's filter does (research R7).
func matcher(objs *objects, names map[string]string, search, label string) func(string) bool {
	search = strings.ToLower(search)
	lk, lv, _ := strings.Cut(label, "=")
	return func(root string) bool {
		name := names[root]
		if name == "" {
			name = root
		}
		if search != "" && !strings.Contains(strings.ToLower(name), search) {
			return false
		}
		if label != "" {
			v, ok := objs.labels(root, name)[lk]
			return ok && v == lv
		}
		return true
	}
}

// fig makes a Figure of a count and its previous value.
func fig(prev *tally, cur float64, prevOf func(tally) float64) Figure {
	f := Figure{Value: num(cur)}
	if prev != nil {
		f.Previous = num(prevOf(*prev))
	}
	return f
}

func overview(rows []row, objs *objects, names map[string]string, p period, pp *period, b buckets, now tally, prev *tally) Overview {
	o := Overview{
		Opened:   fig(prev, float64(now.opened), func(t tally) float64 { return float64(t.opened) }),
		Resolved: fig(prev, float64(now.resolved), func(t tally) float64 { return float64(t.resolved) }),
		Noise: Noise{
			ImpactsJoined:        fig(prev, float64(now.impacts), func(t tally) float64 { return float64(t.impacts) }),
			UnstableChanges:      fig(prev, float64(now.unstableChanges), func(t tally) float64 { return float64(t.unstableChanges) }),
			UnstableIncidents:    fig(prev, float64(now.unstableIncidents), func(t tally) float64 { return float64(t.unstableIncidents) }),
			ShortFailures:        fig(prev, float64(now.shortFailures), func(t tally) float64 { return float64(t.shortFailures) }),
			MicroOutageIncidents: fig(prev, float64(now.microIncidents), func(t tally) float64 { return float64(t.microIncidents) }),
			MaintenanceSilenced:  fig(prev, float64(now.maintSilenced), func(t tally) float64 { return float64(t.maintSilenced) }),
			MessagesSent:         fig(prev, float64(now.messages), func(t tally) float64 { return float64(t.messages) }),
		},
	}
	series := map[string]*SeriesPoint{}
	for _, k := range b.keys {
		pt := SeriesPoint{Bucket: k}
		if pp != nil {
			pt.PreviousOpened = new(int)
		}
		o.Series = append(o.Series, pt)
	}
	for i := range o.Series {
		series[o.Series[i].Bucket] = &o.Series[i]
	}
	sev := map[string]int{}
	perObject := map[string]int{}
	perLabel := map[string]int{}
	for _, r := range rows {
		if r.open() {
			o.OpenNow++
		}
		// The period before, bucket by bucket: an opening there counts in the bucket at the same
		// offset from the start, drawn behind this period's column.
		if pp != nil && pp.has(r.opened) {
			if s := series[b.key(r.opened.Add(p.from.Sub(pp.from)))]; s != nil {
				*s.PreviousOpened++
			}
		}
		if p.hasPtr(r.resolved) {
			if s := series[b.key(*r.resolved)]; s != nil {
				s.Resolved++
			}
		}
		if !p.has(r.opened) {
			continue
		}
		if s := series[b.key(r.opened)]; s != nil {
			s.Opened++
		}
		o.ByHour[b.hourOf(r.opened)]++
		o.ByWeekday[b.weekdayOf(r.opened)]++
		o.ByWeekdayHour[b.weekdayOf(r.opened)][b.hourOf(r.opened)]++
		sev[r.severity]++
		perObject[r.root]++
		for k, v := range objs.labels(r.root, r.name) {
			perLabel[k+"="+v]++
		}
	}
	for _, s := range severities {
		o.BySeverity = append(o.BySeverity, SeverityCount{Severity: s, Count: sev[s]})
	}
	o.TopObjects = []ObjectCount{}
	for root, n := range perObject {
		o.TopObjects = append(o.TopObjects, ObjectCount{Object: root, Name: names[root], Count: n})
	}
	slices.SortFunc(o.TopObjects, func(a, b ObjectCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Object, b.Object))
	})
	o.TopObjects = o.TopObjects[:min(topN, len(o.TopObjects))]
	o.TopLabels = []LabelCount{}
	for l, n := range perLabel {
		o.TopLabels = append(o.TopLabels, LabelCount{Label: l, Count: n})
	}
	slices.SortFunc(o.TopLabels, func(a, b LabelCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Label, b.Label))
	})
	o.TopLabels = o.TopLabels[:min(topN, len(o.TopLabels))]
	if o.Series == nil {
		o.Series = []SeriesPoint{}
	}
	return o
}

func reliability(rows []row, p period, b buckets, now tally, prev *tally) Reliability {
	rel := Reliability{
		Recover:         duration(now.recover),
		Take:            duration(now.take),
		BetweenFailures: duration(now.between),
		FixDidNotHold:   FixStat{Figure: Figure{Value: ratio(now.fixFailed, now.fixResolved)}, Failed: now.fixFailed, Resolved: now.fixResolved},
		TakenShare:      TakenStat{Figure: Figure{Value: ratio(now.taken, now.notified)}, Taken: now.taken, Notified: now.notified},
	}
	days := p.to.Sub(p.from).Hours() / 24
	if days > 0 {
		rel.PerDay.Value = num(float64(now.opened) / days)
	}
	if prev != nil {
		rel.Recover.PreviousMeanS = meanOrNil(prev.recover)
		rel.Take.PreviousMeanS = meanOrNil(prev.take)
		rel.BetweenFailures.PreviousMeanS = meanOrNil(prev.between)
		rel.FixDidNotHold.Previous = ratio(prev.fixFailed, prev.fixResolved)
		rel.TakenShare.Previous = ratio(prev.taken, prev.notified)
		if days > 0 {
			rel.PerDay.Previous = num(float64(prev.opened) / days)
		}
	}
	for _, s := range severities {
		st := SeverityTake{Severity: s, Take: duration(now.takeBySev[s]),
			TakenShare: Figure{Value: ratio(now.takenBySev[s], now.notifiedBySev[s])}}
		if prev != nil {
			st.Take.PreviousMeanS = meanOrNil(prev.takeBySev[s])
			st.TakenShare.Previous = ratio(prev.takenBySev[s], prev.notifiedBySev[s])
		}
		rel.TakeBySeverity = append(rel.TakeBySeverity, st)
	}
	// The trend follows the same populations as the figures: recoveries by the bucket they ended
	// in, takes by the bucket their incident opened in.
	rec, take := map[string][]float64{}, map[string][]float64{}
	for _, r := range rows {
		if p.hasPtr(r.resolved) && recovered(r) {
			k := b.key(*r.resolved)
			rec[k] = append(rec[k], r.resolved.Sub(r.opened).Seconds())
		}
		if p.has(r.opened) && r.notified && r.acked != nil {
			k := b.key(r.opened)
			take[k] = append(take[k], r.acked.Sub(r.opened).Seconds())
		}
	}
	rel.Trend = []TrendPoint{}
	for _, k := range b.keys {
		rel.Trend = append(rel.Trend, TrendPoint{Bucket: k, RecoverMeanS: meanOrNil(rec[k]), TakeMeanS: meanOrNil(take[k])})
	}
	return rel
}
