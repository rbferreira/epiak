// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/server"
)

// Live updates (spec 004, research R4 and R5): the event stream and the overview it keeps current.

// keepAlive is how often an idle stream gets a comment line, so proxies do not close it.
const keepAlive = 15 * time.Second

// recheck is how often an open stream checks that its caller may still read: a session that
// ended (here, from another browser, by a password change or by reset-two-factor run on the
// server), a disabled user or a revoked token stop the stream within this time. Seconds, not a
// minute: ending a session is what someone does when it was stolen (review of spec 089, finding
// 2). A check reads one row; the session's last use is written at most every few minutes.
const recheck = 5 * time.Second

// Open event streams per owner (spec 033), so one viewer cannot hold the hub's streams for everyone
// else. A browser opens one stream per tab, so a user or an API token may hold 16, and a panel
// access, which an office runs on several screens, 32.
const (
	maxStreamsPerUser  = 16 // a user (all its sessions) or an API token
	maxStreamsPerPanel = 32 // a panel access
)

// streamSlots counts the open streams of each owner.
type streamSlots struct {
	mu sync.Mutex
	n  map[string]int
}

// take reserves a stream for owner; false when the owner already has max open.
func (s *streamSlots) take(owner string, max int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n == nil {
		s.n = map[string]int{}
	}
	if s.n[owner] >= max {
		return false
	}
	s.n[owner]++
	return true
}

// release gives back a slot taken by take when its stream ends.
func (s *streamSlots) release(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[owner]--; s.n[owner] <= 0 {
		delete(s.n, owner)
	}
}

// streamOwner names the principal a stream counts against: an API token, a panel access, or a
// user (all of that user's sessions together).
func streamOwner(p auth.Principal) string {
	switch {
	case p.TokenID != 0:
		return "token:" + strconv.FormatInt(p.TokenID, 10)
	case p.Panel != 0:
		return "panel:" + strconv.FormatInt(p.Panel, 10)
	default:
		return "user:" + strconv.FormatInt(p.User.ID, 10)
	}
}

func (a *API) registerLive() {
	a.handle("GET", "/events", access{perm: auth.PermRead, panel: true}, a.events)
	a.handle("GET", "/overview", access{perm: auth.PermRead, panel: true}, a.overview)
	a.handle("GET", "/settling", access{perm: auth.PermRead, panel: true}, a.settling) // spec 101
	a.handle("GET", "/outages", access{perm: auth.PermRead}, a.outages)                // spec 119
}

// settlingView says whether Epiak is settling after an outage, since and until when, and how many
// things are still out (spec 101, FR-005).
type settlingView struct {
	Settling bool       `json:"settling"`
	Since    *time.Time `json:"since,omitempty"`
	Until    *time.Time `json:"until,omitempty"`
	Out      int        `json:"out"`
	// Restarting lists the machines whose agent said they are shutting down, while Epiak waits for
	// them (spec 116, FR-020); absent when there is none.
	Restarting []restartView `json:"restarting,omitempty"`
}

// restartView is one open restart window: the host, how it left (reboot, kexec, poweroff, halt or
// unknown), since when and until when Epiak waits.
type restartView struct {
	Host  string    `json:"host"`
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

func (a *API) settling(w http.ResponseWriter, _ *http.Request, p auth.Principal) error {
	if err := panelShows(p); err != nil {
		return err
	}
	var v settlingView
	if st, ok := a.Engine.Settling(); ok {
		since, until := st.Since.UTC(), st.Until.UTC()
		v = settlingView{Settling: true, Since: &since, Until: &until, Out: st.Out}
	}
	for _, r := range a.Engine.Restarting() {
		v.Restarting = append(v.Restarting, restartView{Host: r.Host, Kind: r.Kind, Since: r.Since.UTC(), Until: r.Until.UTC()})
	}
	server.WriteJSON(w, http.StatusOK, v)
	return nil
}

// publish sends an event to the open streams, when there is a hub.
func (a *API) publish(typ string, data any) {
	if a.Events != nil {
		a.Events.Publish(events.Event{Type: typ, Data: data})
	}
}

// configChanged tells the open streams that the monitored objects changed, so their lists refetch.
func (a *API) configChanged(kind string) {
	a.forgetShape()
	a.publish(events.Config, map[string]string{"kind": kind})
}

func (a *API) events(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if a.Events == nil {
		return server.Errorf(http.StatusServiceUnavailable, "too_many_streams", nil)
	}
	owner, max := streamOwner(p), maxStreamsPerUser
	if p.Panel != 0 {
		max = maxStreamsPerPanel
	}
	if !a.streams.take(owner, max) {
		return server.Errorf(http.StatusTooManyRequests, "too_many_own_streams", map[string]any{"max": max})
	}
	defer a.streams.release(owner)
	sub, err := a.Events.Subscribe(p.Panel)
	if errors.Is(err, events.ErrTooMany) {
		return server.Errorf(http.StatusServiceUnavailable, "too_many_streams", nil)
	}
	if err != nil {
		return err
	}
	defer a.Events.Unsubscribe(sub)
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": epiak\n\n"); err != nil {
		return nil
	}
	_ = rc.Flush()

	alive := time.NewTicker(keepAlive)
	defer alive.Stop()
	check := time.NewTicker(recheck)
	defer check.Stop()
	bye := func(reason string) {
		_ = writeEvent(w, events.Event{Type: events.Bye, Data: map[string]string{"reason": reason}})
		_ = rc.Flush()
	}
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-sub.Done:
			bye(sub.Reason())
			return nil
		case e := <-sub.C:
			if !panelStreams(p, e) {
				continue
			}
			if err := writeEvent(w, e); err != nil {
				return nil
			}
			_ = rc.Flush()
		case <-alive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return nil
			}
			_ = rc.Flush()
		case <-check.C:
			// The fresh principal: a panel whose content changed keeps only what the new one shows.
			np, err := a.Authenticate(r)
			if err != nil {
				bye(events.ReasonEnded)
				return nil
			}
			p = np
		}
	}
}

func writeEvent(w http.ResponseWriter, e events.Event) error {
	data, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, data)
	return err
}

// overviewRow is one host or standalone object of the overview.
type overviewRow struct {
	Key      string            `json:"key"`
	Name     string            `json:"name"`
	Kind     string            `json:"kind"` // host, check, target
	State    string            `json:"state"`
	Since    *time.Time        `json:"since,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Incident *int64            `json:"incident,omitempty"`
	// Problems counts, for a host that is up, its checks, targets and agent that are not, so a
	// host that answers but has a failing service is not shown as all well.
	Problems int `json:"problems"`
	// HasHostCheck (hosts only, spec 038) says whether the host has a host check, the one check
	// that decides its state. Without one it has no availability of its own, so a screen that asks
	// for it can skip the call that would be refused with host_without_check.
	HasHostCheck *bool `json:"has_host_check,omitempty"`
	// BelowPlan (standalone checks only): a speed check down because it measured less than its
	// plan, which the screens word apart from an outage (#276).
	BelowPlan bool `json:"below_plan,omitempty"`
	// Alerts (hosts only, spec 078): the open incidents rooted on the host's threshold series, such
	// as its swap past the limit, and its own while it answers but the incident is still open (spec
	// 096), so the hosts list shows them on the host's row.
	Alerts []int64 `json:"alerts,omitempty"`
	// RestartKind (state "restarting" only, spec 116): how the machine left, so a row for one that
	// was shut down by a command is not called restarting.
	RestartKind string `json:"restart_kind,omitempty"`
}

// overviewIncident is an open incident on the overview, with the first sentence of its probable
// cause (spec 083): the model's text when one was written, else the rules' best candidate, in the
// reader's language. Absent when the incident has none.
type overviewIncident struct {
	incident.Snapshot
	Cause string `json:"cause,omitempty"`
}

type overviewView struct {
	Counts    map[string]int     `json:"counts"`
	Checks    int                `json:"checks"`    // every check there is, a host's own among them
	ChecksUp  int                `json:"checks_up"` // how many of them are up now
	Incidents []overviewIncident `json:"incidents"`
	Objects   []overviewRow      `json:"objects"`
}

// overview is what the first screen needs in one answer (research R5): counts by state, the open
// incidents, and a row per host and standalone object.
func (a *API) overview(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := panelShows(p); err != nil {
		return err
	}
	if a.Events == nil {
		v, err := a.buildOverview(r)
		if err != nil {
			return err
		}
		server.WriteJSONGzip(w, r, http.StatusOK, v)
		return nil
	}
	// The answer is kept, per language, until an event says something changed, or answerTTL
	// passes for what only time changes (a maintenance window starting). Encoding and compressing
	// it for every request kept the overview over its limit on a Raspberry Pi.
	lang := ""
	if a.Renderer != nil { // the language the incidents' reasons are written in
		lang = a.Renderer.Catalog.Negotiate(server.LanguageFrom(r.Context()), r.Header.Get("Accept-Language"))
	}
	gen := a.Events.Generation()
	now := a.Clock.Now()
	a.answerMu.Lock()
	c := a.answers[lang]
	a.answerMu.Unlock()
	if c == nil || c.gen != gen || now.Sub(c.at) >= answerTTL {
		v, err := a.buildOverview(r)
		if err != nil {
			return err
		}
		body, err := json.Marshal(v)
		if err != nil {
			return err
		}
		c = &cachedAnswer{gen: gen, at: now, json: body, gzip: server.Gzip(body)}
		a.answerMu.Lock()
		if a.answers == nil {
			a.answers = map[string]*cachedAnswer{}
		}
		a.answers[lang] = c
		a.answerMu.Unlock()
	}
	server.WriteEncoded(w, r, http.StatusOK, c.json, c.gzip)
	return nil
}

// answerTTL bounds how long a kept overview answer is served with no event.
const answerTTL = 15 * time.Second

// cachedAnswer is an overview answer, encoded and compressed, at an event generation.
type cachedAnswer struct {
	gen  uint64
	at   time.Time
	json []byte
	gzip []byte
}

// shapeTTL bounds how long the overview's shape is reused when nothing told the API it changed:
// local checks come from agents, not from the API.
const shapeTTL = 30 * time.Second

// overviewShape is what the overview shows that changes only with the configuration: every row's
// object, and the parts under each host. It is kept between requests (on a Raspberry Pi, reading it
// from the database for every request took the overview past its 300 ms limit).
type overviewShape struct {
	checks int                 // how many checks there are, on hosts and standalone
	keys   []string            // where each one's state is kept (its host's, for a host check), to count the ones that are up
	rows   []overviewRow       // key, name, kind and labels, in name order
	parts  map[string][]string // host name → the keys of its checks, enabled targets and agent
	at     time.Time
}

// shape returns the overview's shape, from the cache while it is fresh.
func (a *API) shape(ctx context.Context) (*overviewShape, error) {
	now := a.Clock.Now()
	a.shapeMu.Lock()
	defer a.shapeMu.Unlock()
	if a.shapeCache != nil && now.Sub(a.shapeCache.at) < shapeTTL {
		return a.shapeCache, nil
	}
	hosts, err := a.Inventory.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	sh := &overviewShape{parts: make(map[string][]string, len(hosts)), at: now}
	hostCheck := make(map[string]string, len(hosts)) // host name → the name of its host check
	for _, h := range hosts {
		hasCheck := h.HostCheck != nil
		if hasCheck {
			hostCheck[h.Name] = *h.HostCheck
		}
		sh.rows = append(sh.rows, overviewRow{Key: h.Key(), Name: h.Name, Kind: "host", Labels: h.Labels, HasHostCheck: &hasCheck})
		sh.parts[h.Name] = []string{"agent:" + h.Name}
	}
	checks, err := a.Inventory.CheckRefs(ctx)
	if err != nil {
		return nil, err
	}
	sh.checks = len(checks)
	for _, c := range checks {
		// A host's own check has no state of its own: it is the host's (spec 038).
		if name, ok := hostCheck[c.Host]; ok && c.Host != "" && name == c.Name {
			sh.keys = append(sh.keys, "host:"+c.Host)
		} else {
			sh.keys = append(sh.keys, c.Key())
		}
		if c.Host != "" {
			sh.parts[c.Host] = append(sh.parts[c.Host], c.Key())
			continue
		}
		sh.rows = append(sh.rows, overviewRow{Key: c.Key(), Name: c.Name, Kind: "check"})
	}
	if a.Targets != nil {
		ts, err := a.Targets.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range ts {
			switch {
			case !t.Enabled:
			case t.Host != "":
				sh.parts[t.Host] = append(sh.parts[t.Host], t.Key())
			default:
				sh.rows = append(sh.rows, overviewRow{Key: t.Key(), Name: t.Name, Kind: "target"})
			}
		}
	}
	sort.SliceStable(sh.rows, func(i, j int) bool { return sh.rows[i].Name < sh.rows[j].Name })
	a.shapeCache = sh
	return sh, nil
}

// forgetShape drops the cached shape, and the health score's list of hosts, after a change of the
// configuration.
func (a *API) forgetShape() {
	a.shapeMu.Lock()
	a.shapeCache = nil
	a.shapeMu.Unlock()
	a.scores.mu.Lock()
	a.scores.subjects = nil
	a.scores.mu.Unlock()
}

func (a *API) buildOverview(r *http.Request) (overviewView, error) {
	ctx := r.Context()
	sh, err := a.shape(ctx)
	if err != nil {
		return overviewView{}, err
	}
	states := a.Engine.Objects(a.Clock.Now())
	alerts := hostAlerts(states)
	v := overviewView{Counts: map[string]int{"up": 0, "down": 0, "impacted": 0, "maintenance": 0, "restarting": 0, "disabled": 0, "unknown": 0},
		Checks: sh.checks, Objects: make([]overviewRow, len(sh.rows))}
	for _, key := range sh.keys {
		if st, ok := states[key]; ok && st.State == "up" {
			v.ChecksUp++
		}
	}
	for i, base := range sh.rows {
		row := a.row(states, base.Key, base.Name, base.Kind)
		row.Labels, row.HasHostCheck = base.Labels, base.HasHostCheck
		if id, err := strconv.ParseInt(strings.TrimPrefix(row.Key, "check:"), 10, 64); err == nil && row.Kind == "check" && row.State == "down" && a.Checks != nil {
			row.BelowPlan = belowPlan(a.Checks.Status(id).LastError) // #276
		}
		if row.Kind == "host" {
			row.Alerts = alerts[row.Name]
		}
		if row.Kind == "host" && row.State == "up" {
			for _, key := range sh.parts[row.Name] {
				if st, ok := states[key]; ok && notUp(st.State) {
					row.Problems++
				}
			}
		}
		v.Objects[i] = row
		v.Counts[row.State]++
	}
	open, err := incident.List(ctx, a.DB, incident.Filter{State: "open"})
	if err != nil {
		return v, err
	}
	for i := range open {
		a.translateReason(r, &open[i])
	}
	v.Incidents = a.withCauses(r, open)
	return v, nil
}

// withCauses adds each incident's first cause sentence, from one query for all of them. A cause
// that cannot be read leaves the row without it: the overview does not depend on it.
func (a *API) withCauses(r *http.Request, open []incident.Snapshot) []overviewIncident {
	out := make([]overviewIncident, len(open))
	ids := make([]int64, len(open))
	for i, inc := range open {
		out[i].Snapshot, ids[i] = inc, inc.ID
	}
	if a.Causes == nil || a.Renderer == nil || len(open) == 0 {
		return out
	}
	causes, err := a.Causes.GetMany(r.Context(), ids)
	if err != nil {
		return out
	}
	lang := a.language(r)
	for i, inc := range open {
		if c, ok := causes[inc.ID]; ok {
			out[i].Cause = a.causeSentence(lang, c, inc.RootName)
		}
	}
	return out
}

// maxCauseSentence is the most characters of a cause on an overview row.
const maxCauseSentence = 160

// causeSentence is the first sentence of a cause: the model's text, or the rules' first candidate.
func (a *API) causeSentence(lang string, c cause.Cause, rootName string) string {
	text := ""
	if c.ModelText != nil {
		text = *c.ModelText
	} else {
		for _, cand := range c.Candidates {
			if meaningful(cand, rootName) {
				text = a.CauseWords.Text(lang, cand)
				break
			}
		}
	}
	return firstSentence(text, maxCauseSentence)
}

// meaningful says whether a rules' candidate is worth a line on the overview. A check that fails
// soon after it was added, by the person who added it, is not news: "added by admin, 0 min earlier"
// is true of every new check (or of its new host), and says nothing about why this one is down. The incident's own page
// still lists it; the row shows nothing rather than that.
func meaningful(c cause.Candidate, rootName string) bool {
	if c.Kind != cause.Change || !strings.HasSuffix(c.Params["action"], ".create") {
		return true
	}
	object := c.Params["object"] // the incident's own object, or the host it belongs to ("web1" for "web1/closed")
	return object != rootName && !strings.HasPrefix(rootName, object+"/") && !strings.HasSuffix(rootName, "/"+object)
}

// firstSentence cuts text after its first sentence end (a full stop, "!" or "?" followed by a
// space), and at limit characters at most, on a word.
func firstSentence(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	for i, r := range text {
		if (r == '.' || r == '!' || r == '?') && (i+1 == len(text) || text[i+1] == ' ') {
			text = text[:i+1]
			break
		}
	}
	return cause.Clip(text, limit)
}

func (a *API) row(states map[string]incident.ObjectState, key, name, kind string) overviewRow {
	st, ok := states[key]
	if !ok {
		st.State = "unknown"
	}
	return overviewRow{Key: key, Name: name, Kind: kind, State: st.State, Since: st.Since, Incident: st.Incident, RestartKind: st.RestartKind}
}

// hostAlerts lists, per host, the open incidents its row carries, oldest first: those rooted on its
// threshold series (spec 078), and its own while it answers but the incident is still open, as an
// unstable one is between two failures (spec 096). An incident is open until the engine closes it,
// whatever the state of its object at this instant: the overview lists it, so the row says it too
// (#315). A host that is down or impacted says so by its state, so its own incident is not repeated.
func hostAlerts(states map[string]incident.ObjectState) map[string][]int64 {
	out := map[string][]int64{}
	for key, st := range states {
		if st.Host == "" || st.Incident == nil {
			continue
		}
		own := key == "host:"+st.Host && st.State == "up"
		if !own && !strings.HasPrefix(key, incident.SelfAppearing) {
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

// notUp is a state that counts as a problem of its host.
func notUp(state string) bool { return state == "down" || state == "impacted" }
