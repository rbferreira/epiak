// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package study

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/notebook"
)

// A wave is many hosts failing within minutes of each other: a power cut, the network, a hypervisor.
// It is told once, for the installation; told under each host it became the same note ten times over
// (#460).
const (
	waveUnits = 5  // hosts and checks of no host, from which it is one
	waveNames = 12 // the most it names
)

type waveOut struct {
	Opened  string            `json:"opened"`
	Weekday string            `json:"weekday"`
	Minutes int               `json:"minutes"` // from the first incident to the last end
	Count   int               `json:"count"`   // of hosts and checks in it
	Names   []string          `json:"names"`
	Kinds   map[string]int    `json:"kinds"` // how many incidents of each threshold, or not_answering
	Sources []notebook.Source `json:"sources"`
}

// waves finds them and marks their incidents wide. Each incident of a wave opened at most together
// after the one before it.
func (in *inventory) waves(incs []*incident, loc *time.Location) []waveOut {
	sorted := slices.DeleteFunc(slices.Clone(incs), func(i *incident) bool { return i.resolved.IsZero() })
	slices.SortStableFunc(sorted, func(a, b *incident) int { return cmp.Or(a.opened.Compare(b.opened), cmp.Compare(a.id, b.id)) })
	var out []waveOut
	for len(sorted) > 0 {
		n := 1
		for n < len(sorted) && sorted[n].opened.Sub(sorted[n-1].opened) <= together {
			n++
		}
		list := sorted[:n]
		sorted = sorted[n:]
		units, kinds := map[string]bool{}, map[string]int{}
		end := list[0].opened
		for _, i := range list {
			if u := in.unitOf(i.subject); u != notebook.Installation {
				units[in.nameOf(u)] = true
			}
			if threshold, _, _ := crossed(i.rootName); strings.HasPrefix(i.root, "threshold:") {
				kinds[clean(threshold)]++
			} else {
				kinds["not_answering"]++
			}
			if i.resolved.After(end) {
				end = i.resolved
			}
		}
		if len(units) < waveUnits {
			continue
		}
		for _, i := range list {
			i.wide = true
		}
		names := slices.Sorted(maps.Keys(units))
		o := list[0].opened.In(loc)
		out = append(out, waveOut{Opened: o.Format("2006-01-02 15:04"), Weekday: weekday(o.Weekday()), Count: len(names),
			Minutes: int(end.Sub(list[0].opened).Round(time.Minute) / time.Minute), Names: names[:min(len(names), waveNames)], Kinds: kinds, Sources: cite(list, loc)})
	}
	return out
}

// nameOf is what a person calls a subject: web1, or web1/http for a check. A label and the
// installation are their own names.
func (in *inventory) nameOf(subject string) string {
	kind, rest, _ := strings.Cut(subject, ":")
	id, _ := strconv.ParseInt(strings.SplitN(rest, "/", 2)[0], 10, 64)
	if c := in.checkByID[id]; kind == "check" && c != nil {
		if h := in.hostByID[c.host]; h != nil {
			return clean(h.name) + "/" + clean(c.name)
		}
		return clean(c.name)
	}
	if kind == "host" {
		return rest
	}
	return subject
}

// endings are the codes of how an incident closed, in words a note may use.
var endings = map[string]string{
	"recovered":   "came back",
	"no_data":     "its data stopped coming, so nobody knows if it came back",
	"removed":     "no longer watched",
	"disabled":    "its host was disabled",
	"on_demand":   "its host was turned off on purpose",
	"maintenance": "went into maintenance",
	"merged":      "became part of another incident",
}
