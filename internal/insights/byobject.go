// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// group accumulates the figures of a set of roots: one object, or every object of a label value.
type group struct {
	incidents          int
	down               float64
	recover, between   []float64
	fixFailed, fixDone int
	open               bool
	last               time.Time
}

func (g *group) add(same []row, p period, now time.Time) {
	for _, r := range same {
		if r.open() {
			g.open = true
		}
		if r.opened.After(g.last) && !r.opened.After(p.to) {
			g.last = r.opened
		}
		g.down += downtime(r, p, now)
		if p.has(r.opened) {
			g.incidents++
		}
		if p.hasPtr(r.resolved) && recovered(r) {
			g.recover = append(g.recover, r.resolved.Sub(r.opened).Seconds())
			if settled(r, p, now) {
				g.fixDone++
				if refired(same, r) {
					g.fixFailed++
				}
			}
		}
	}
	g.between = append(g.between, gaps(same, p)...)
}

// involved says whether a root had something to do with p: an incident opened in it, or failing
// during part of it.
func involved(same []row, p period, now time.Time) bool {
	for _, r := range same {
		if p.has(r.opened) || downtime(r, p, now) > 0 {
			return true
		}
	}
	return false
}

func byObject(rows []row, byRoot map[string][]row, objs *objects, names map[string]string, p period, now time.Time) []ObjectRow {
	out := []ObjectRow{}
	for root, same := range byRoot {
		if !involved(same, p, now) {
			continue
		}
		var g group
		g.add(same, p, now)
		_, exists := objs.resolve(root, names[root])
		out = append(out, ObjectRow{Object: root, Name: names[root], Incidents: g.incidents, DownS: g.down,
			RecoverMeanS: meanOrNil(g.recover), BetweenMeanS: meanOrNil(g.between),
			FixDidNotHold: ratio(g.fixFailed, g.fixDone), LastOpenedAt: g.last, OpenNow: g.open, Removed: !exists})
	}
	slices.SortFunc(out, func(a, b ObjectRow) int {
		return cmp.Or(cmp.Compare(b.Incidents, a.Incidents), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Object, b.Object))
	})
	return out
}

// labelKeys lists the label keys of the objects in the report, sorted.
func labelKeys(rows []ObjectRow, objs *objects) []string {
	seen := map[string]bool{}
	for _, r := range rows {
		for k := range objs.labels(r.Object, r.Name) {
			seen[k] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func byLabel(key string, rows []row, byRoot map[string][]row, objs *objects, names map[string]string, p period,
	b buckets, now time.Time) *ByLabel {
	groups := map[string]*group{} // value → figures; "" with present=false is the row without the key
	var without group
	opened, carrying := 0, 0
	for root, same := range byRoot {
		if !involved(same, p, now) {
			continue
		}
		v, ok := objs.labels(root, names[root])[key]
		g := &without
		if ok {
			if groups[v] == nil {
				groups[v] = &group{}
			}
			g = groups[v]
		}
		before := g.incidents
		g.add(same, p, now)
		opened += g.incidents - before
		if ok {
			carrying += g.incidents - before
		}
	}
	out := &ByLabel{Key: key, CarryingShare: ratio(carrying, opened), Rows: []LabelRow{}, Series: []LabelSeriesPoint{}}
	mk := func(v *string, g *group) LabelRow {
		return LabelRow{Value: v, Incidents: g.incidents, DownS: g.down, RecoverMeanS: meanOrNil(g.recover),
			BetweenMeanS: meanOrNil(g.between), FixDidNotHold: ratio(g.fixFailed, g.fixDone)}
	}
	for v, g := range groups {
		out.Rows = append(out.Rows, mk(&v, g))
	}
	slices.SortFunc(out.Rows, func(a, b LabelRow) int {
		return cmp.Or(cmp.Compare(b.Incidents, a.Incidents), cmp.Compare(*a.Value, *b.Value))
	})
	if without.incidents > 0 || without.down > 0 || without.open {
		out.Rows = append(out.Rows, mk(nil, &without))
	}
	// Objects with an incident open now, per value.
	openByValue := map[string]int{}
	openWithout := 0
	for root, same := range byRoot {
		if !slices.ContainsFunc(same, row.open) {
			continue
		}
		if v, ok := objs.labels(root, names[root])[key]; ok {
			openByValue[v]++
		} else {
			openWithout++
		}
	}
	for i, r := range out.Rows {
		if r.Value == nil {
			out.Rows[i].OpenNow = openWithout
		} else {
			out.Rows[i].OpenNow = openByValue[*r.Value]
		}
	}

	top := []string{}
	for _, r := range out.Rows {
		if r.Value != nil && len(top) < topLabelSlots {
			top = append(top, *r.Value)
		}
	}
	counts := map[string]map[string]int{}
	for _, r := range rows {
		if !p.has(r.opened) {
			continue
		}
		v, ok := objs.labels(r.root, r.name)[key]
		if !ok || !slices.Contains(top, v) {
			continue
		}
		k := b.key(r.opened)
		if counts[k] == nil {
			counts[k] = map[string]int{}
		}
		counts[k][v]++
	}
	for _, k := range b.keys {
		c := map[string]int{}
		for _, v := range top {
			c[v] = counts[k][v]
		}
		out.Series = append(out.Series, LabelSeriesPoint{Bucket: k, Counts: c})
	}
	return out
}
