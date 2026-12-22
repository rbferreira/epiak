// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package tuning suggests confirmation times and threshold settings from the incident history of
// the last 30 days (spec 057). The rules are fixed and need no AI: they read what specs 002 and 008
// already store, write nothing, and never change a setting. The rules R1 to R8 are in
// specs/057-tuning-suggestions/spec.md.
package tuning

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// The rules' constants (spec 057, R1 to R8). They are returned with every report, so the screen
// states the figures it used.
const (
	window       = 30 * 24 * time.Hour
	shortDur     = 10 * time.Minute // R1
	minIncidents = 3                // R2, R5
	confirmMin   = 120              // R2, seconds
	confirmMax   = 600              // R2, seconds
	forShort     = 900              // R6, seconds: a shorter "for" gets a longer duration
	forMin       = 300              // R6, seconds
	forMax       = 900              // R6, seconds
	valueStep    = 0.10             // R7
	topN         = 10               // R8
)

// Kinds of suggestion.
const (
	KindConfirmation = "confirmation"
	KindDuration     = "threshold_duration"
	KindValue        = "threshold_value"
)

// Rules are the constants a report was computed with.
type Rules struct {
	WindowS      int64   `json:"window_s"`
	ShortS       int64   `json:"short_s"`
	MinIncidents int     `json:"min_incidents"`
	ConfirmMinS  int64   `json:"confirm_min_s"`
	ConfirmMaxS  int64   `json:"confirm_max_s"`
	ForShortS    int64   `json:"for_short_s"`
	ForMaxS      int64   `json:"for_max_s"`
	ValueStep    float64 `json:"value_step"`
}

// Object is what a suggestion is about: a check (or a host through its ping check), or a threshold.
type Object struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Suggestion is one proposed change. Epiak does not make it; the link leads to the screen that does.
type Suggestion struct {
	Kind      string  `json:"kind"`
	Object    Object  `json:"object"`
	Current   float64 `json:"current"`
	Proposed  float64 `json:"proposed"`
	Unit      string  `json:"unit"`
	Incidents int     `json:"incidents"`
	Flapping  int     `json:"flapping"`
	Short     int     `json:"short"`
	Avoided   *int    `json:"avoided"`
	Link      string  `json:"link"`
}

// Report is the response of GET /insights/tuning.
type Report struct {
	Window      Period       `json:"window"`
	Rules       Rules        `json:"rules"`
	Suggestions []Suggestion `json:"suggestions"`
}

// Period is an interval of the report.
type Period struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// inc is one incident as the rules see it.
type inc struct {
	opened    time.Time
	resolved  *time.Time
	recovered bool // resolution "recovered": the object came back (R1)
	changes   int  // state changes while unstable; above zero means flapping
}

// duration is how long the incident lasted from opening to resolution, in seconds.
func (i inc) duration() float64 { return i.resolved.Sub(i.opened).Seconds() }

// short says whether the incident is an R1 short incident.
func (i inc) short() bool {
	return i.recovered && i.resolved != nil && i.duration() <= shortDur.Seconds()
}

// target is one object that can be tuned, with the setting the rules read.
type target struct {
	key       string // the root of its incidents without "/blips": check:<id>, host:<name> or threshold:<id>
	threshold bool   // a threshold series (R5 to R7); otherwise a confirmation time (R2 to R4)
	name      string
	link      string
	enabled   bool
	current   float64 // confirmation seconds, or a threshold's "for" seconds
	op        string  // thresholds: ">" or "<"
	value     float64 // thresholds: the value
	percent   bool    // thresholds: the value is a percentage, so it cannot pass 100
	own       []inc   // incidents of the object itself
	blips     []inc   // micro-outage incidents, root suffix "/blips"
}

// Compute builds the report for the 30 days ending at now. It only reads.
func Compute(ctx context.Context, d *db.DB, now time.Time) (Report, error) {
	from := now.Add(-window)
	targets, err := loadTargets(ctx, d)
	if err != nil {
		return Report{}, err
	}
	if err := loadIncidents(ctx, d, from, now, targets); err != nil {
		return Report{}, err
	}
	rep := Report{Window: Period{From: from, To: now}, Rules: rules(), Suggestions: []Suggestion{}}
	for _, t := range targets {
		if !t.enabled {
			continue
		}
		if s, ok := suggest(t); ok {
			rep.Suggestions = append(rep.Suggestions, s)
		}
	}
	slices.SortStableFunc(rep.Suggestions, func(a, b Suggestion) int {
		if c := cmpAvoided(b.Avoided, a.Avoided); c != 0 {
			return c
		}
		if a.Incidents != b.Incidents {
			return b.Incidents - a.Incidents
		}
		return strings.Compare(a.Object.Key, b.Object.Key)
	})
	if len(rep.Suggestions) > topN {
		rep.Suggestions = rep.Suggestions[:topN]
	}
	return rep, nil
}

func rules() Rules {
	return Rules{WindowS: int64(window.Seconds()), ShortS: int64(shortDur.Seconds()), MinIncidents: minIncidents,
		ConfirmMinS: confirmMin, ConfirmMaxS: confirmMax, ForShortS: forShort, ForMaxS: forMax, ValueStep: valueStep}
}

// cmpAvoided orders by avoided incidents, a null count counting as none.
func cmpAvoided(a, b *int) int {
	av, bv := 0, 0
	if a != nil {
		av = *a
	}
	if b != nil {
		bv = *b
	}
	return av - bv
}

// suggest applies R2 to R7 to one target.
func suggest(t *target) (Suggestion, bool) {
	if t.threshold {
		return suggestThreshold(t)
	}
	return suggestConfirmation(t)
}

// suggestConfirmation applies R2 and R3 to a check, or to a host through its ping check.
func suggestConfirmation(t *target) (Suggestion, bool) {
	cur := t.current
	if cur >= confirmMax {
		return Suggestion{}, false
	}
	flapping, short := 0, 0
	for _, i := range t.own {
		if i.changes > 0 {
			flapping++
		}
		if i.short() {
			short++
		}
	}
	short += len(t.blips) // micro-outage incidents are short by definition
	if flapping == 0 && short < minIncidents {
		return Suggestion{}, false
	}
	proposed := math.Min(math.Max(2*cur, confirmMin), confirmMax)
	avoided := 0
	for _, i := range append(slices.Clone(t.own), t.blips...) {
		if i.recovered && i.resolved != nil && i.duration()+cur < proposed {
			avoided++
		}
	}
	if avoided == 0 {
		return Suggestion{}, false
	}
	return Suggestion{Kind: KindConfirmation, Object: Object{Key: t.key, Name: t.name}, Current: cur,
		Proposed: proposed, Unit: "s", Incidents: len(t.own) + len(t.blips), Flapping: flapping, Short: short,
		Avoided: &avoided, Link: t.link}, true
}

// suggestThreshold applies R5 to R7 to a threshold series.
func suggestThreshold(t *target) (Suggestion, bool) {
	short := 0
	for _, i := range t.own {
		if i.short() {
			short++
		}
	}
	if short < minIncidents {
		return Suggestion{}, false
	}
	base := Suggestion{Object: Object{Key: t.key, Name: t.name}, Current: t.current, Incidents: len(t.own),
		Short: short, Link: t.link}
	if t.current < forShort {
		proposed := math.Min(math.Max(2*t.current, forMin), forMax)
		avoided := 0
		for _, i := range t.own {
			if i.recovered && i.resolved != nil && i.duration()+t.current < proposed {
				avoided++
			}
		}
		if avoided == 0 {
			return Suggestion{}, false
		}
		base.Kind, base.Proposed, base.Unit, base.Avoided = KindDuration, proposed, "s", &avoided
		return base, true
	}
	proposed := t.value * (1 + valueStep)
	if t.op == "<" {
		proposed = t.value * (1 - valueStep)
	}
	proposed = math.Round(proposed*100) / 100
	if proposed == t.value || t.percent && proposed >= 100 {
		return Suggestion{}, false
	}
	base.Current, base.Kind, base.Proposed, base.Unit = t.value, KindValue, proposed, "value"
	return base, true
}
