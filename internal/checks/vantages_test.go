// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
)

// codedErr is an agent service error with its reason code.
type codedErr string

func (e codedErr) Error() string { return string(e) }
func (e codedErr) Code() string  { return string(e) }

// fakeAgents answers runs by host: a state, or an error.
type fakeAgents struct {
	mu    sync.Mutex
	state map[string]string // up, down, refused
	err   map[string]error
	jobs  []agentproto.ProbeJob
}

func (f *fakeAgents) Probe(_ context.Context, host string, job agentproto.ProbeJob) (agentproto.ProbeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, job)
	if err := f.err[host]; err != nil {
		return agentproto.ProbeResult{}, err
	}
	r := agentproto.ProbeResult{ID: job.ID, Check: job.Check, State: f.state[host], DurationMS: 20}
	switch r.State {
	case agentproto.ProbeDown:
		r.Reason = "@timeout"
	case agentproto.ProbeRefused:
		r.Reason = "@probe_out_of_scope"
	}
	return r, nil
}

func (f *fakeAgents) set(host, state string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state[host], f.err[host] = state, err
}

func multi(id int64, rule string, vantages ...string) inventory.Resolved {
	c := check(id, "web1", false)
	c.Params = inventory.Params{Address: "192.0.2.4", Port: 443}
	c.Vantages, c.VantageRule = vantages, rule
	return c
}

func TestCombine(t *testing.T) {
	up := func(v string) vantageRun { return vantageRun{vantage: v, state: "up", latency: time.Millisecond} }
	down := func(v string) vantageRun { return vantageRun{vantage: v, state: "down"} }
	unknown := func(v string) vantageRun { return vantageRun{vantage: v, state: "unknown"} }
	for name, tc := range map[string]struct {
		rule    string
		runs    []vantageRun
		known   bool
		failing bool
		reason  string
	}{
		"all, one of two down":       {inventory.RuleAll, []vantageRun{down("server"), up("agent:edge")}, true, false, ""},
		"all, both down":             {inventory.RuleAll, []vantageRun{down("server"), down("agent:edge")}, true, true, "@vantages_down|Epiak, edge|2|2"},
		"all, the other unknown":     {inventory.RuleAll, []vantageRun{down("server"), unknown("agent:edge")}, true, true, "@vantages_down|Epiak|1|1"},
		"any, one down":              {inventory.RuleAny, []vantageRun{up("server"), down("agent:edge"), up("agent:vps")}, true, true, "@vantages_down|edge|1|3"},
		"any, all up":                {inventory.RuleAny, []vantageRun{up("server"), up("agent:edge")}, true, false, ""},
		"any, the failing one gone":  {inventory.RuleAny, []vantageRun{up("server"), unknown("agent:edge")}, true, false, ""},
		"nobody knows":               {inventory.RuleAll, []vantageRun{unknown("server"), unknown("agent:edge")}, false, false, ""},
		"agents only, nobody knows":  {inventory.RuleAny, []vantageRun{unknown("agent:edge")}, false, false, ""},
		"agents only, the one fails": {inventory.RuleAll, []vantageRun{down("agent:edge")}, true, true, "@vantages_down|edge|1|1"},
	} {
		v := combine(tc.rule, tc.runs)
		if v.known != tc.known || v.failing != tc.failing || v.result.Reason != tc.reason || (v.known && v.result.Up == v.failing) {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func newMultiEnv(t *testing.T, agents *fakeAgents, cs ...inventory.Resolved) *env {
	t.Helper()
	return newEnvWith(t, func(s *Scheduler) { s.SetProbes(agents) }, cs...)
}

func lastReport(t *testing.T, e *env, key string) report {
	t.Helper()
	rs := e.rep.of(key)
	if len(rs) == 0 {
		t.Fatalf("no report for %s", key)
	}
	return rs[len(rs)-1]
}

func TestRoundsJudgeTheVantagesTogether(t *testing.T) {
	agents := &fakeAgents{state: map[string]string{"edge": "up"}, err: map[string]error{}}
	e := newMultiEnv(t, agents, multi(5, inventory.RuleAll, "server", "agent:edge"))
	step := offset(5, 30*time.Second) + time.Second

	// The server's path is down, edge reaches the service: the check is up.
	e.probers[5].set(false)
	e.advance(t, step)
	if r := lastReport(t, e, "check:5"); r.failing {
		t.Fatalf("all, one of two down: %+v", r)
	}
	st := e.sched.Status(5)
	if st.State != "up" || len(st.Vantages) != 2 || st.Vantages[0].State != "down" || st.Vantages[1].State != "up" ||
		st.Vantages[1].Vantage != "agent:edge" || *st.Vantages[1].LatencyMs != 20 {
		t.Fatalf("status %+v", st)
	}
	// The vantages' series carry the vantage; the check's own carry the combined state.
	vu := e.sink.find(MetricVantageUp)
	if len(vu) != 2 || vu[0].l.Get("vantage") != "server" || vu[0].v != 0 || vu[1].l.Get("vantage") != "edge" || vu[1].v != 1 {
		t.Fatalf("vantage series %v", vu)
	}
	if up := e.sink.find(MetricUp); len(up) != 1 || up[0].v != 1 || up[0].l.Get("vantage") != "" {
		t.Fatalf("check series %v", up)
	}

	// Both fail: one incident on the check, naming both.
	agents.set("edge", "down", nil)
	e.advance(t, 30*time.Second)
	if r := lastReport(t, e, "check:5"); !r.failing || r.reason != "@vantages_down|Epiak, edge|2|2" {
		t.Fatalf("both down: %+v", r)
	}

	// The agent goes away: its vantage is unknown, and the check is judged on the server alone.
	agents.set("edge", "", codedErr("probe_agent_offline"))
	e.probers[5].set(true)
	e.advance(t, 10*time.Second) // a retry, inside the confirmation time
	if r := lastReport(t, e, "check:5"); r.failing {
		t.Fatalf("agent gone, server up: %+v", r)
	}
	if st := e.sched.Status(5); st.Vantages[1].State != "unknown" || st.Vantages[1].LastError != "@probe_agent_offline" || st.Vantages[1].LastResultAt == nil ||
		st.Vantages[1].LatencyMs == nil || *st.Vantages[1].LatencyMs != 20 { // it keeps when it last knew
		t.Fatalf("an offline agent's vantage: %+v", st.Vantages[1])
	}

	// The job carried the check's kind, number and parameters, and no secret.
	agents.mu.Lock()
	j := agents.jobs[0]
	agents.mu.Unlock()
	if j.Kind != "tcp" || j.Check != 5 || j.Params.Address != "192.0.2.4" || j.Params.Port != 443 || j.Secret != "" || j.TimeoutMS != 5000 || j.ID == 0 {
		t.Errorf("job %+v", j)
	}
}

func TestAnAgentsOnlyCheckWithNobodyKnowingReportsNothing(t *testing.T) {
	agents := &fakeAgents{state: map[string]string{"edge": "refused"}, err: map[string]error{}}
	e := newMultiEnv(t, agents, multi(6, inventory.RuleAny, "agent:edge"))
	e.advance(t, offset(6, 30*time.Second)+time.Second)
	if rs := e.rep.of("check:6"); len(rs) != 0 {
		t.Fatalf("an unknown round reported %+v", rs)
	}
	if st := e.sched.Status(6); st.State != "unknown" || st.Vantages[0].LastError != "@probe_out_of_scope" {
		t.Fatalf("status %+v", st)
	}
	if n := len(e.sink.find(MetricUp)) + len(e.sink.find(MetricSeconds)) + len(e.sink.find(MetricVantageUp)); n != 0 {
		t.Errorf("an unknown round wrote %d samples: availability must not count it", n)
	}
	// The round wrote nothing, and its appender was given back.
	e.sink.mu.Lock()
	rolled := e.sink.rollbacks
	e.sink.mu.Unlock()
	if rolled == 0 {
		t.Error("an appender that wrote nothing was left open")
	}
	// The server never ran it.
	if n := e.probers[6].count(); n != 0 {
		t.Errorf("the server ran an agents-only check %d times", n)
	}
	// Any: the one agent failing fails the check.
	agents.set("edge", "down", nil)
	e.advance(t, 30*time.Second)
	if r := lastReport(t, e, "check:6"); !r.failing || r.reason != "@vantages_down|edge|1|1" {
		t.Fatalf("agent down: %+v", r)
	}
}

func TestSecretGoesOnlyWithAnAuthenticatedCheck(t *testing.T) {
	agents := &fakeAgents{state: map[string]string{"edge": "up"}, err: map[string]error{}}
	c := multi(7, inventory.RuleAll, "agent:edge")
	c.Type, c.Params, c.Secret = inventory.TypeHTTP, inventory.Params{URL: "https://shop.example.com/", AuthKind: "bearer"}, "token"
	plain := multi(8, inventory.RuleAll, "agent:edge")
	plain.Secret = "stale" // a secret stored from before authentication was switched off
	e := newMultiEnv(t, agents, c, plain)
	e.advance(t, 31*time.Second)
	agents.mu.Lock()
	defer agents.mu.Unlock()
	got := map[int64]string{}
	for _, j := range agents.jobs {
		got[j.Check] = j.Secret
	}
	if got[7] != "token" || got[8] != "" {
		t.Errorf("secrets sent: %v", got)
	}
}

func TestACheckWithNoVantageLeftDoesNotRun(t *testing.T) {
	c := multi(9, inventory.RuleAll)
	c.Vantages = []string{}
	e := newMultiEnv(t, &fakeAgents{state: map[string]string{}, err: map[string]error{}}, c)
	e.advance(t, 31*time.Second)
	if n := e.probers[9].count(); n != 0 || len(e.rep.of("check:9")) != 0 {
		t.Errorf("ran %d times", n)
	}
	if !slices.Equal(e.sched.Status(9).Vantages, nil) || e.sched.Status(9).State != "unknown" {
		t.Errorf("status %+v", e.sched.Status(9))
	}
}

// A run carries every parameter a probe of the agent reads: a field added to the check's
// parameters and forgotten in the wire would make an agent judge a check the server judges
// differently (the JSON expectation of spec 080 was, once). The fields only the server or a local
// check uses are named here on purpose.
func TestWireCarriesEveryProbeParameter(t *testing.T) {
	serverOnly := map[string]bool{"PlanDownMbps": true, "PlanUpMbps": true, "MinPercent": true, "Run": true, "File": true}
	pt, wt := reflect.TypeOf(inventory.Params{}), reflect.TypeOf(agentproto.ProbeParams{})
	for i := range pt.NumField() {
		f := pt.Field(i)
		if serverOnly[f.Name] {
			continue
		}
		if _, ok := wt.FieldByName(f.Name); !ok {
			t.Errorf("agentproto.ProbeParams has no %s", f.Name)
		}
	}
	yes := true
	p := inventory.Params{Address: "192.0.2.1", Port: 443, Name: "a.example.com", RecordType: "A", Server: "192.0.2.53:53", Expected: "192.0.2.2",
		URL: "https://a.example.com/", Method: "GET", Headers: map[string]string{"X-A": "1"}, Body: "b", ExpectedStatus: "200", ExpectedContent: "ok",
		ContentMatch: "contains", JSONPath: "status", JSONOp: "equals", JSONValue: "ok", FollowRedirects: &yes, AuthKind: "bearer",
		AuthUsername: "alex", ServerName: "a.example.com", NoticeDays: 30, AlertDays: 7, TLSCAPEM: "pem", TLSSkipVerify: true}
	w := reflect.ValueOf(wire(p))
	pv := reflect.ValueOf(p)
	for i := range pt.NumField() {
		name := pt.Field(i).Name
		if serverOnly[name] {
			continue
		}
		if got, want := w.FieldByName(name).Interface(), pv.Field(i).Interface(); !reflect.DeepEqual(got, want) {
			t.Errorf("wire %s = %v, want %v", name, got, want)
		}
	}
}

// oddAgent answers every run with the same, whatever the agent might say.
type oddAgent struct{ res agentproto.ProbeResult }

func (o oddAgent) Probe(_ context.Context, _ string, job agentproto.ProbeJob) (agentproto.ProbeResult, error) {
	r := o.res
	r.ID, r.Check = job.ID, job.Check
	return r, nil
}

func TestWhatAnAgentReportsIsBounded(t *testing.T) {
	far := time.Now().AddDate(500, 0, 0)
	for name, tc := range map[string]struct {
		in      agentproto.ProbeResult
		latency time.Duration
	}{
		"negative duration": {agentproto.ProbeResult{State: agentproto.ProbeUp, DurationMS: -5}, 0},
		"huge duration":     {agentproto.ProbeResult{State: agentproto.ProbeUp, DurationMS: 1 << 62}, 10 * time.Second},
		"far certificate":   {agentproto.ProbeResult{State: agentproto.ProbeUp, DurationMS: 7, NotAfter: &far}, 7 * time.Millisecond},
	} {
		l := &loop{s: &Scheduler{probes: oddAgent{tc.in}, clock: clock.Real()}, c: multi(1, inventory.RuleAll, "agent:edge")}
		run := l.runVantage(context.Background(), "agent:edge", 5*time.Second)
		if run.latency != tc.latency {
			t.Errorf("%s: latency %v", name, run.latency)
		}
		if !run.notAfter.IsZero() {
			t.Errorf("%s: the certificate's end %v was kept", name, run.notAfter)
		}
	}
}

func TestPlausibleNotAfter(t *testing.T) {
	now := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		at time.Time
		ok bool
	}{
		"zero":      {time.Time{}, false},
		"epoch":     {time.Unix(0, 0), false},
		"next year": {now.AddDate(1, 0, 0), true},
		"expired":   {now.AddDate(0, -1, 0), true},
		"far":       {now.AddDate(300, 0, 0), false},
	} {
		if got := plausibleNotAfter(tc.at, now); got != tc.ok {
			t.Errorf("%s: %v", name, got)
		}
	}
}
