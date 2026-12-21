// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/healthscore"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// scoreCache is what the score needs of the inventory: who is a host and the severity of its host
// check. The figures from the series are the reader's (internal/healthscore); the state is read at
// every request, so a host that goes down scores 0 at once.
type scoreCache struct {
	mu       sync.Mutex
	reader   *healthscore.Reader
	at       time.Time
	subjects []healthscore.Subject
	severity map[string]string // the severity of each host's host check
	// threshold reads a threshold's row, to know whether its package calls it an occurrence; nil is
	// the store's Get (a test counts or fails the reads).
	threshold func(ctx context.Context, id int64) (thresholds.Threshold, error)
}

// scoreInventoryTTL is how long the list of hosts and their checks is reused.
const scoreInventoryTTL = time.Minute

func (a *API) registerHealthScore() {
	a.handle("GET", "/health-score", access{perm: auth.PermRead}, a.healthScore)
}

// healthScoreView is the answer: the network's score and every host's, each with its losses
// (spec 076), open incidents among them (spec 100). Partial names what could not be read, so the screen can say it was not counted.
type healthScoreView struct {
	Network healthscore.Network     `json:"network"`
	Hosts   []healthscore.HostScore `json:"hosts"`
	Partial []string                `json:"partial"`
	At      time.Time               `json:"at"`
}

// healthScore gives the health score of the network and of every host (spec 076). It is a read;
// the formula is in internal/healthscore and its figures are the ones the rest of the screens show.
func (a *API) healthScore(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	v, err := a.buildHealthScore(r)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

// scoreSubjects lists the hosts and the severity of their host checks, from the inventory.
func (a *API) scoreSubjects(r *http.Request, now time.Time) ([]healthscore.Subject, map[string]string, error) {
	c := &a.scores
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subjects != nil && now.Sub(c.at) < scoreInventoryTTL {
		return c.subjects, c.severity, nil
	}
	hosts, err := a.Inventory.ListHosts(r.Context())
	if err != nil {
		return nil, nil, err
	}
	all, err := a.Inventory.ListChecks(r.Context(), "")
	if err != nil {
		return nil, nil, err
	}
	byHost := map[string]map[string]string{}
	for _, ch := range all {
		if ch.Host == "" {
			continue
		}
		if byHost[ch.Host] == nil {
			byHost[ch.Host] = map[string]string{}
		}
		byHost[ch.Host][ch.Name] = ch.Severity
	}
	subjects := make([]healthscore.Subject, 0, len(hosts))
	severity := make(map[string]string, len(hosts))
	for _, h := range hosts {
		s := healthscore.Subject{Host: h.Name}
		if h.HostCheck != nil {
			s.Check = *h.HostCheck
			severity[h.Name] = byHost[h.Name][s.Check]
		}
		subjects = append(subjects, s)
	}
	c.at, c.subjects, c.severity = now, subjects, severity
	return subjects, severity, nil
}

func (a *API) buildHealthScore(r *http.Request) (healthScoreView, error) {
	now := a.Clock.Now()
	subjects, severity, err := a.scoreSubjects(r, now)
	if err != nil {
		return healthScoreView{}, err
	}
	a.scores.mu.Lock()
	if a.scores.reader == nil {
		a.scores.reader = &healthscore.Reader{Query: a.Query, Log: a.Log}
	}
	reader := a.scores.reader
	a.scores.mu.Unlock()
	measures, partial, err := reader.Read(r.Context(), subjects, now)
	if err != nil {
		return healthScoreView{}, err
	}
	states := a.Engine.Objects(now)
	noted := a.occurrences(r)
	out := make([]healthscore.HostScore, 0, len(subjects))
	unread := false
	for _, s := range subjects {
		m := measures[s.Host]
		sev := severity[s.Host]
		state := "unknown"
		if st, ok := states["host:"+s.Host]; ok {
			state = st.State // disabled, maintenance and an on-demand host that is off are in it
		}
		var incidents []healthscore.Incident
		if state == "up" { // only a host that answers is charged for its incidents
			var skipped bool
			incidents, skipped = a.hostIncidents(r, s.Host, states, noted)
			unread = unread || skipped
		}
		score := healthscore.Of(healthscore.Input{State: state, AvailabilityPct: m.AvailabilityPct,
			LatencyNowS: m.LatencyNowS, LatencyUsualS: m.LatencyUsualS, TempC: m.TempC, Incidents: incidents})
		out = append(out, healthscore.HostScore{Host: s.Host, Severity: sev, Weight: healthscore.SeverityWeight(sev),
			Score: score, Open: score.Counted()})
	}
	if unread {
		partial = append(partial, healthscore.PartialIncidents)
		slices.Sort(partial)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	if partial == nil {
		partial = []string{}
	}
	return healthScoreView{Network: healthscore.Combine(out), Hosts: out, Partial: partial, At: now}, nil
}

// hostIncidents lists the incidents open on objects that belong to host, for its score (spec 100):
// each with its name in the reader's language, and what the score needs to leave it out (the host's
// own outage, something only noted, an object in maintenance). An incident rooted on another host
// that affects this one is counted on its own host only. An incident whose threshold could not be read
// is left out, not charged, and skipped says so: a score never invents a loss.
func (a *API) hostIncidents(r *http.Request, host string, states map[string]incident.ObjectState,
	noted func(root string) (bool, bool)) (out []healthscore.Incident, skipped bool) {
	open := a.Engine.OpenOfHost(host)
	out = make([]healthscore.Incident, 0, len(open))
	for _, inc := range open {
		occurrence, known := inc.Occurrence, true
		if !occurrence {
			occurrence, known = noted(inc.Root)
		}
		if !known {
			skipped = true
			continue
		}
		a.translateReason(r, &inc)
		title := inc.Title // the situation as a sentence (MESSAGES.md), as every other line says it
		if title == "" {
			title = inc.RootName
		}
		out = append(out, healthscore.Incident{ID: inc.ID, Severity: inc.Severity, Title: title,
			Own: inc.Root == "host:"+host, Noted: occurrence, Planned: states[inc.Root].State == "maintenance" || states[inc.Root].State == "restarting"})
	}
	return out, skipped
}

// occurrences returns, for one request, whether an incident's root is a series of a package threshold
// its package declares an occurrence (spec 099): something that happened, not a state. The engine
// knows it of a series once the evaluator has seen it; the package says it before, after a restart
// too. Each threshold is read once per request. known is false when a threshold-rooted incident's
// threshold could not be read (a failing read, a row gone with a package change): it is not charged.
func (a *API) occurrences(r *http.Request) func(root string) (occurrence, known bool) {
	get := a.scores.threshold
	if get == nil && a.Thresholds != nil {
		get = a.Thresholds.Get
	}
	type answer struct{ occurrence, known bool }
	seen := map[int64]answer{}
	return func(root string) (bool, bool) {
		rest, ok := strings.CutPrefix(root, "threshold:")
		if !ok {
			return false, true
		}
		idText, _, _ := strings.Cut(rest, "/")
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			return false, true // an alert rule's series (threshold:r…): never an occurrence
		}
		if got, ok := seen[id]; ok {
			return got.occurrence, got.known
		}
		var ans answer
		if get != nil && a.Packages != nil {
			if t, err := get(r.Context(), id); err == nil {
				ans.known = true
				if p := a.Packages.Get(t.Package); p != nil {
					for _, pt := range p.Thresholds {
						if pt.Name == t.Name {
							ans.occurrence = pt.Occurrence
						}
					}
				}
			} else if !errors.Is(err, context.Canceled) {
				a.Log.Warn("health score: reading a threshold", "threshold", id, "err", err)
			}
		}
		seen[id] = ans
		return ans.occurrence, ans.known
	}
}
