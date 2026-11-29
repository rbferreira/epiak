// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package knowledge

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Fact kinds of the context document (spec 090, FR-001). A fact's id is its kind, a colon and what
// names it in Epiak's data, so the same fact always has the same id.
const (
	FactIncident  = "incident"   // the incident itself, a past one, or the one a candidate points at
	FactEvent     = "event"      // a timeline event, by its row
	FactHostEvent = "host_event" // a machine's reboot, OOM kill or container event (spec 087)
	FactObject    = "object"     // the incident's object, a dependency or a dependent, with its state
	FactImpact    = "impact"     // an object the incident impacted
	FactAudit     = "audit"      // a configuration change the rules found
	FactChart     = "chart"      // a metric out of its seven-day range the rules found
	FactKnowledge = "knowledge"  // a knowledge entry
)

// IncidentFact is the fact id of incident id.
func IncidentFact(id int64) string { return FactIncident + ":" + strconv.FormatInt(id, 10) }

// EventFact is the fact id of a timeline event; "" for an event without a row.
func EventFact(id int64) string {
	if id == 0 {
		return ""
	}
	return FactEvent + ":" + strconv.FormatInt(id, 10)
}

// ObjectFact is the fact id of an object and its state.
func ObjectFact(key string) string { return FactObject + ":" + key }

// ImpactFact is the fact id of an object an incident impacted.
func ImpactFact(key string) string { return FactImpact + ":" + key }

// KnowledgeFact is the fact id of a knowledge entry.
func KnowledgeFact(id int64) string { return FactKnowledge + ":" + strconv.FormatInt(id, 10) }

// factMark is the "[id] " a Markdown line starts with, or "" for a line that is no fact.
func factMark(id string) string {
	if id == "" {
		return ""
	}
	return "[" + id + "] "
}

// Fact is one fact of a document, in Epiak's own words: what the page shows under a claim that
// cites it. Text comes from stored data, never from a model.
type Fact struct {
	ID   string     `json:"id"`
	Kind string     `json:"kind"`
	At   *time.Time `json:"at"`
	Text string     `json:"text" i18n:"data"`
}

// FactKind is the kind of a fact id ("event" for "event:12"), "" when it has none.
func FactKind(id string) string {
	k, _, ok := strings.Cut(id, ":")
	if !ok {
		return ""
	}
	return k
}

// Facts lists every fact of a document by id, the first occurrence of an id winning: the index a
// model's answer is checked against. The model's own earlier text is not a fact.
func (b *Builder) Facts(bu Bundle) map[string]Fact {
	ts := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
	out := map[string]Fact{}
	add := func(id, kind string, at *time.Time, text string) {
		if id == "" {
			return
		}
		if _, ok := out[id]; ok {
			return
		}
		if at != nil {
			u := at.UTC()
			at = &u
		}
		out[id] = Fact{ID: id, Kind: kind, At: at, Text: strings.TrimSpace(text)}
	}
	o := bu.Subject.Object
	if inc := bu.Subject.Incident; inc != nil {
		at := inc.OpenedAt
		add(inc.Fact, FactIncident, &at, b.Catalog.Message(bu.Language, "bundle_incident_title", map[string]any{"id": inc.ID, "name": o.Name})+
			" · "+inc.Reason)
	}
	add(o.Fact, FactObject, nil, fmt.Sprintf("%s (%s), %s", o.Name, o.Key, o.State))
	for _, n := range append(append([]BundleObject{}, bu.Dependencies.DependsOn...), bu.Dependencies.Dependents...) {
		add(n.Fact, FactObject, nil, fmt.Sprintf("%s (%s), %s", n.Name, n.Key, n.State))
	}
	for _, e := range bu.Timeline.Events {
		at := e.At
		var extra []string
		keys := make([]string, 0, len(e.Detail))
		for k := range e.Detail {
			if k != "output" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			extra = append(extra, k+"="+e.Detail[k])
		}
		text := ts(e.At) + " " + e.Kind
		if e.Actor != "" {
			text += " · " + e.Actor
		}
		if len(extra) > 0 {
			text += " · " + strings.Join(extra, ", ")
		}
		add(e.Fact, FactEvent, &at, text)
	}
	for _, i := range bu.Timeline.Impacted {
		at := i.Since
		add(i.Fact, FactImpact, &at, fmt.Sprintf("%s (%s) since %s", i.Name, i.Key, ts(i.Since)))
	}
	if c, ok := bu.Signals["probable_cause"].(*CauseSignal); ok {
		for _, l := range c.Candidates {
			at := l.At
			add(l.Fact, FactKind(l.Fact), &at, l.Text)
		}
	}
	for _, h := range bu.History {
		at := h.OpenedAt
		dur := "open"
		if h.DurationS != nil {
			dur = (time.Duration(*h.DurationS) * time.Second).String()
		}
		add(h.Fact, FactIncident, &at, fmt.Sprintf("#%d %s, %s: %s", h.ID, ts(h.OpenedAt), dur, h.Reason))
	}
	for _, e := range bu.Knowledge {
		add(e.Fact, FactKnowledge, nil, fmt.Sprintf("#%d %s: %s", e.ID, e.Type, e.Title))
	}
	return out
}
