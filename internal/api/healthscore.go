// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/healthscore"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/server"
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
}

// scoreInventoryTTL is how long the list of hosts and their checks is reused.
const scoreInventoryTTL = time.Minute

func (a *API) registerHealthScore() {
	a.handle("GET", "/health-score", access{perm: auth.PermRead}, a.healthScore)
}

// healthScoreView is the answer: the network's score and every host's, each with its losses
// (spec 076). Partial names what could not be read, so the screen can say it was not counted.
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
	open := openBeside(states)
	out := make([]healthscore.HostScore, 0, len(subjects))
	for _, s := range subjects {
		m := measures[s.Host]
		sev := severity[s.Host]
		state := "unknown"
		if st, ok := states["host:"+s.Host]; ok {
			state = st.State // disabled, maintenance and an on-demand host that is off are in it
		}
		ids := open[s.Host]
		if ids == nil {
			ids = []int64{}
		}
		out = append(out, healthscore.HostScore{Host: s.Host, Severity: sev, Weight: healthscore.SeverityWeight(sev),
			Score: healthscore.Of(healthscore.Input{State: state, AvailabilityPct: m.AvailabilityPct,
				LatencyNowS: m.LatencyNowS, LatencyUsualS: m.LatencyUsualS, TempC: m.TempC}), Open: ids})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	if partial == nil {
		partial = []string{}
	}
	return healthScoreView{Network: healthscore.Combine(out), Hosts: out, Partial: partial, At: now}, nil
}

// openBeside lists, per host, the open incidents on the objects that belong to it that the score
// does not count (spec 096, #313), oldest first. The one incident it does count is the one that makes
// a host "down now": its own while it is down, or the one it is impacted by, which its checks share.
// Its own incident while it answers (an unstable one, between two failures) is not counted, so it is
// listed.
func openBeside(states map[string]incident.ObjectState) map[string][]int64 {
	// A host that is down without an incident of its own is waiting to be confirmed: the incident that
	// holds its objects impacted (a parent's) is what explains it, so it is counted too. An object that
	// is down on its own incident is not explained by it: that one is beside the score.
	counted := map[string]map[int64]bool{}
	unconfirmed := map[string]bool{}
	for key, st := range states {
		if st.Host != "" && key == "host:"+st.Host && notUp(st.State) {
			counted[st.Host] = map[int64]bool{}
			if st.Incident != nil {
				counted[st.Host][*st.Incident] = true
			} else {
				unconfirmed[st.Host] = true
			}
		}
	}
	for _, st := range states {
		if st.Incident != nil && st.State == "impacted" && unconfirmed[st.Host] {
			counted[st.Host][*st.Incident] = true
		}
	}
	out := map[string][]int64{}
	for _, st := range states {
		if st.Host == "" || st.Incident == nil || counted[st.Host][*st.Incident] {
			continue
		}
		if !slices.Contains(out[st.Host], *st.Incident) {
			out[st.Host] = append(out[st.Host], *st.Incident)
		}
	}
	for _, ids := range out {
		slices.Sort(ids)
	}
	return out
}
