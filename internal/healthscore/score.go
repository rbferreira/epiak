// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package healthscore turns what Epiak already knows about a host into one number from 0 to 100,
// and the hosts' numbers into one for the network (spec 076; open incidents count since spec 100).
//
// The formula is plain on purpose, and the answer carries its arithmetic: a score is 100 minus a
// list of losses, each with where it came from, so a reader can check every point. Nothing in this
// file reads a store; compute.go gathers the figures and Of only does the sums, so the formula is
// tested with fixed inputs.
package healthscore

import (
	"math"
	"slices"
	"sort"
)

// What each part can cost, and where it starts and ends. These are the whole calibration.
const (
	// Availability over the last 24 hours: the full loss at AvailFloorPct or below, none at 100.
	AvailMaxLoss  = 50.0
	AvailFloorPct = 95.0
	// AvailMinObservedS is how many seconds of the host check must have been observed in those 24
	// hours before there is an availability at all: a host seen for 20 minutes, whose first runs
	// failed, is not 92% available.
	AvailMinObservedS = 3600
	// Latency against the host's own 7 days: nothing up to LatencyFreeRatio times its usual, the
	// full loss at LatencyFullRatio times or more.
	LatencyMaxLoss   = 20.0
	LatencyFreeRatio = 1.5
	LatencyFullRatio = 4.0
	// LatencyFloorS is the smallest "usual" the ratio is taken against: 0.2 ms against 0.8 ms is
	// noise, not a slow host.
	LatencyFloorS = 0.005
	// LatencyMinNow is how many minutes, in the last hour, with a successful run the figure of the
	// hour needs: a few runs are not "now".
	LatencyMinNow = 20
	// LatencyMinHistoryHours is how many hours with a successful run the last 7 days need before
	// "usual" means anything: three days of history.
	LatencyMinHistoryHours = 72
	// Temperature of the host's own sensors, as a 5 minute average: nothing up to TempFreeC, the full
	// loss at TempFullC. These are the Linux package's own limits (high 85, critical 95); a host with
	// its own limits is not followed.
	TempMaxLoss = 20.0
	TempFreeC   = 85.0
	TempFullC   = 95.0
	// MinUpScore is the lowest score of a host that answers: 0 means down (spec 100).
	MinUpScore = 1
)

// IncidentPoints is what one open incident on a host costs, by its severity (spec 100): a critical
// problem open now is worse than half an hour of yesterday's downtime (−19 at 98.1%), and better
// than down. Info costs nothing: nobody needs to act on it.
func IncidentPoints(severity string) int {
	switch severity {
	case "critical":
		return 30
	case "high":
		return 20
	case "medium":
		return 10
	}
	return 0
}

// The kinds of loss.
const (
	KindDown         = "down"
	KindAvailability = "availability"
	KindLatency      = "latency"
	KindTemperature  = "temperature"
	KindIncident     = "incident"
)

// Incident is an incident open on an object of the host (its root belongs to the host).
type Incident struct {
	ID       int64
	Severity string
	Title    string // its name, as every screen shows it (spec 099)
	// Own is the host's own incident (root host:<name>): its outage, already paid for by "down now"
	// and by availability, so it costs nothing more.
	Own bool
	// Noted is something that happened, kept open for a window (spec 099's occurrences): nothing is
	// failing, so it costs nothing.
	Noted bool
	// Planned is an incident whose object is in maintenance now: planned work costs nothing.
	Planned bool
}

// Input is what is known of one host at the moment of the score. A nil figure is "not known", and
// costs nothing: a score never invents a loss.
type Input struct {
	State           string   // the host's state: up, down, impacted, unknown, maintenance, disabled
	AvailabilityPct *float64 // host check, last 24 h, time in maintenance left out
	LatencyNowS     *float64 // median of the last hour, successful runs only
	LatencyUsualS   *float64 // median of the last 7 days, successful runs only
	TempC           *float64 // hottest sensor of the host itself, 5 minute average
	Incidents       []Incident
}

// Loss is points taken off, with the figure that caused it.
// For latency, Usual is the figure the ratio was taken against: the median, or the minimum when the
// median was smaller, and then Floor says so. An incident's loss names the incident.
type Loss struct {
	Kind     string   `json:"kind"`
	Points   int      `json:"points"`
	Value    *float64 `json:"value,omitempty"`    // availability %, latency now (s), temperature °C
	Usual    *float64 `json:"usual,omitempty"`    // latency usual (s)
	Ratio    *float64 `json:"ratio,omitempty"`    // latency now ÷ usual
	Floor    bool     `json:"floor,omitempty"`    // latency: usual is the 5 ms minimum, not the median
	Incident *int64   `json:"incident,omitempty"` // incident: its id
	Severity string   `json:"severity,omitempty"` // incident: its severity
	Title    string   `json:"title,omitempty"`    // incident: its name, in the reader's language
}

// Score is one host's answer. Score is nil when the host is left out, and Excluded says why.
type Score struct {
	Score    *int   `json:"score"`
	Excluded string `json:"excluded,omitempty"` // maintenance, disabled or unknown
	Losses   []Loss `json:"losses"`
}

func clamp01(x float64) float64 { return math.Max(0, math.Min(1, x)) }

func ptr(f float64) *float64 { return &f }

// Of computes the score of one host. The points of its losses add up to exactly 100 minus the
// score: each loss is rounded on its own, and the score is what is left. A host that answers never
// goes below MinUpScore: the incidents are counted most severe first, oldest first, and the one that
// reaches the floor costs what is left; one left with nothing is not listed.
func Of(in Input) Score {
	out := Score{Losses: []Loss{}}
	switch in.State {
	case "maintenance", "restarting", "disabled":
		out.Excluded = in.State
		return out
	case "down", "impacted":
		zero := 0
		out.Score = &zero
		out.Losses = append(out.Losses, Loss{Kind: KindDown, Points: 100})
		return out
	case "up":
	default:
		out.Excluded = "unknown"
		return out
	}
	total := 0
	add := func(l Loss) {
		if l.Points > 0 {
			out.Losses = append(out.Losses, l)
			total += l.Points
		}
	}
	if p := in.AvailabilityPct; p != nil {
		loss := AvailMaxLoss * clamp01((100-*p)/(100-AvailFloorPct))
		add(Loss{Kind: KindAvailability, Points: int(math.Round(loss)), Value: ptr(*p)})
	}
	if now, usual := in.LatencyNowS, in.LatencyUsualS; now != nil && usual != nil {
		base, floor := *usual, false
		if base < LatencyFloorS {
			base, floor = LatencyFloorS, true
		}
		ratio := *now / base
		loss := LatencyMaxLoss * clamp01((ratio-LatencyFreeRatio)/(LatencyFullRatio-LatencyFreeRatio))
		add(Loss{Kind: KindLatency, Points: int(math.Round(loss)), Value: ptr(*now), Usual: ptr(base), Ratio: ptr(ratio), Floor: floor})
	}
	if t := in.TempC; t != nil {
		loss := TempMaxLoss * clamp01((*t-TempFreeC)/(TempFullC-TempFreeC))
		add(Loss{Kind: KindTemperature, Points: int(math.Round(loss)), Value: ptr(*t)})
	}
	var counted []Incident
	for _, inc := range in.Incidents {
		if !inc.Own && !inc.Noted && !inc.Planned && IncidentPoints(inc.Severity) > 0 {
			counted = append(counted, inc)
		}
	}
	sort.SliceStable(counted, func(i, j int) bool {
		if pi, pj := IncidentPoints(counted[i].Severity), IncidentPoints(counted[j].Severity); pi != pj {
			return pi > pj
		}
		return counted[i].ID < counted[j].ID
	})
	for _, inc := range counted {
		id := inc.ID
		add(Loss{Kind: KindIncident, Points: min(IncidentPoints(inc.Severity), 100-MinUpScore-total), Incident: &id,
			Severity: inc.Severity, Title: inc.Title})
	}
	s := 100 - total
	out.Score = &s
	return out
}

// Counted lists the ids of the incidents that cost the score points, oldest first.
func (s Score) Counted() []int64 {
	ids := []int64{}
	for _, l := range s.Losses {
		if l.Kind == KindIncident && l.Incident != nil {
			ids = append(ids, *l.Incident)
		}
	}
	slices.Sort(ids)
	return ids
}

// SeverityWeight is how much a host counts in the network's score, by the severity of its host
// check: what is critical matters most. A host with no host check counts as medium.
func SeverityWeight(severity string) int {
	switch severity {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium", "":
		return 2
	}
	return 1
}

// HostScore is a host's score with who it is.
type HostScore struct {
	Host     string `json:"host"`
	Severity string `json:"severity,omitempty"`
	Weight   int    `json:"weight"`
	Score
	// Open lists the open incidents that lower the host's score, one incident loss each, oldest first
	// (spec 100; spec 096 used it for those the score did not count).
	Open []int64 `json:"open"`
}

// Contributor is one host's share of what the network lost.
type Contributor struct {
	Host   string  `json:"host"`
	Score  int     `json:"score"`
	Weight int     `json:"weight"`
	Lost   float64 `json:"lost"`          // network points this host cost: weight × (100 − score) ÷ total weight
	Top    *Loss   `json:"top,omitempty"` // its largest loss

	exact float64 // Lost before it is rounded, to order by
}

// Network is the score of the whole network and the arithmetic behind it.
type Network struct {
	Score       *int          `json:"score"` // nil when no host has a score
	Scored      int           `json:"scored"`
	Excluded    int           `json:"excluded"`
	TotalWeight int           `json:"total_weight"`
	Worst       []Contributor `json:"worst"` // up to WorstCount, those that cost the most
}

// WorstCount is how many contributors the network lists.
const WorstCount = 3

// Combine computes the network's score: the mean of the scores of the hosts that have one,
// weighted by severity, and floored: a network with any host below 100 is never shown as 100. The
// Lost of every host adds up to 100 minus the mean before it is floored.
func Combine(hosts []HostScore) Network {
	n := Network{Worst: []Contributor{}}
	var sum float64
	for _, h := range hosts {
		if h.Score.Score == nil {
			n.Excluded++
			continue
		}
		n.Scored++
		n.TotalWeight += h.Weight
		sum += float64(h.Weight * *h.Score.Score)
	}
	if n.TotalWeight == 0 {
		return n
	}
	// Floored, never rounded: a network with a host losing points is not "100".
	s := int(math.Floor(sum / float64(n.TotalWeight)))
	n.Score = &s
	var cs []Contributor
	for _, h := range hosts {
		if h.Score.Score == nil || *h.Score.Score == 100 {
			continue
		}
		exact := float64(h.Weight*(100-*h.Score.Score)) / float64(n.TotalWeight)
		c := Contributor{Host: h.Host, Score: *h.Score.Score, Weight: h.Weight, exact: exact,
			Lost: roundLost(exact)}
		for i := range h.Losses {
			if c.Top == nil || h.Losses[i].Points > c.Top.Points {
				l := h.Losses[i]
				c.Top = &l
			}
		}
		cs = append(cs, c)
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].exact != cs[j].exact {
			return cs[i].exact > cs[j].exact
		}
		return cs[i].Host < cs[j].Host
	})
	if len(cs) > WorstCount {
		cs = cs[:WorstCount]
	}
	n.Worst = append(n.Worst, cs...)
	return n
}

// roundLost writes a share to one decimal, and to three when it is under 0.1: a network that is
// not at 100 always has someone to name, and "−0.0" would name nobody.
func roundLost(x float64) float64 {
	if x >= 0.1 {
		return math.Round(x*10) / 10
	}
	return math.Round(x*1000) / 1000
}
