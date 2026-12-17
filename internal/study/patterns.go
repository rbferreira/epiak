// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/notebook"
)

// What repeats and what comes together is counted here, not left to the model. internal/insights
// counts weekday and hour for the whole installation and has nothing on incidents that open
// together, so its report does not serve: these are per subject and per pair.
const (
	minTimes    = 3               // a bucket or a pair counts from three
	together    = 5 * time.Minute // incidents that open this close come together
	maxCitation = 10              // sources of one repeat or pair, the latest
)

// repeatOut is a weekday and hour where at least minTimes incidents of a subject opened.
type repeatOut struct {
	Subject   string            `json:"subject"`
	Weekday   string            `json:"weekday"`
	Hour      int               `json:"hour"`
	Incidents int               `json:"incidents"`
	Sources   []notebook.Source `json:"sources"`
}

// pairOut is two subjects whose incidents opened within five minutes of each other minTimes times
// or more: the times are the smaller of how many incidents of each side had one of the other near.
type pairOut struct {
	Subjects [2]string         `json:"subjects"`
	Names    [2]string         `json:"names"`
	Times    int               `json:"times"`
	Sources  []notebook.Source `json:"sources"`
}

// repeats are the buckets of weekday and hour, in the zone, where minTimes incidents of one subject
// opened; an incident joined to another is not one more, nor is one of a wave.
func repeats(incs []*incident, loc *time.Location) []repeatOut {
	type key struct {
		subject       string
		weekday, hour int
	}
	buckets := map[key][]*incident{}
	for _, i := range incs {
		if i.resolution == "merged" || i.wide {
			continue
		}
		o := i.opened.In(loc)
		k := key{i.subject, int(o.Weekday()), o.Hour()}
		buckets[k] = append(buckets[k], i)
	}
	var out []repeatOut
	for k, list := range buckets {
		if len(list) >= minTimes {
			out = append(out, repeatOut{Subject: k.subject, Weekday: weekday(time.Weekday(k.weekday)), Hour: k.hour,
				Incidents: len(list), Sources: cite(list, loc)})
		}
	}
	slices.SortFunc(out, func(a, b repeatOut) int {
		return cmp.Or(strings.Compare(a.Subject, b.Subject), cmp.Compare(day(a.Weekday), day(b.Weekday)), cmp.Compare(a.Hour, b.Hour))
	})
	return out
}

// pairs are the subjects whose incidents come together; joined ones count, since being joined is
// how Epiak said they came together.
func pairs(incs []*incident, loc *time.Location) []pairOut {
	sorted := slices.DeleteFunc(slices.Clone(incs), func(i *incident) bool { return i.wide }) // a wave is told once
	slices.SortStableFunc(sorted, func(a, b *incident) int { return a.opened.Compare(b.opened) })
	type key [2]string
	near := map[key]map[*incident]bool{}
	for x, a := range sorted {
		for _, b := range sorted[x+1:] {
			if b.opened.Sub(a.opened) > together {
				break
			}
			if a.subject == b.subject {
				continue
			}
			k := key{a.subject, b.subject}
			if k[0] > k[1] {
				k[0], k[1] = k[1], k[0]
			}
			if near[k] == nil {
				near[k] = map[*incident]bool{}
			}
			near[k][a], near[k][b] = true, true
		}
	}
	var out []pairOut
	for k, set := range near {
		var side [2]int
		var list []*incident
		for i := range set {
			if i.subject == k[0] {
				side[0]++
			} else {
				side[1]++
			}
			list = append(list, i)
		}
		if t := min(side[0], side[1]); t >= minTimes {
			out = append(out, pairOut{Subjects: k, Times: t, Sources: cite(list, loc)})
		}
	}
	slices.SortFunc(out, func(a, b pairOut) int {
		return cmp.Or(strings.Compare(a.Subjects[0], b.Subjects[0]), strings.Compare(a.Subjects[1], b.Subjects[1]))
	})
	return out
}

// cite are the sources of the latest maxCitation incidents of a list, oldest first.
func cite(list []*incident, loc *time.Location) []notebook.Source {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b *incident) int { return cmp.Or(a.opened.Compare(b.opened), cmp.Compare(a.id, b.id)) })
	if len(list) > maxCitation {
		list = list[len(list)-maxCitation:]
	}
	out := make([]notebook.Source, len(list))
	for x, i := range list {
		out[x] = source(i, loc)
	}
	return out
}

func source(i *incident, loc *time.Location) notebook.Source {
	return notebook.Source{Kind: "incident", Ref: itoa(i.id), Day: i.opened.In(loc).Format(time.DateOnly)}
}

var weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

func weekday(d time.Weekday) string { return weekdays[d] }

func day(name string) int { return slices.Index(weekdays, name) }
