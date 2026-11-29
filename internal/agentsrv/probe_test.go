// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func (e *env) results(a *agent, res agentproto.Results) {
	e.t.Helper()
	body, _ := json.Marshal(res)
	if code, msg := a.post(e.t, e.srv.URL, agentproto.PathResults, body); code != http.StatusNoContent {
		e.t.Fatalf("results: %d %s", code, msg)
	}
}

func (e *env) storedPolicy(host string) (bool, agentproto.ProbePolicy) {
	e.t.Helper()
	var can bool
	var raw string
	if err := e.db.Read().QueryRow(`SELECT can_probe, probe_policy FROM agents WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`, host).Scan(&can, &raw); err != nil {
		e.t.Fatal(err)
	}
	var p agentproto.ProbePolicy
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return can, p
}

type probeOut struct {
	res agentproto.ProbeResult
	err error
}

func TestProbeGoesToTheAgentAndOnlyItsAnswerComesBack(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	e.addHost("other")
	a := e.enrolledAgent("edge")
	b := e.enrolledAgent("other")
	lines := e.openStream(a, agentproto.FeatureScan+","+agentproto.FeatureProbe)
	e.waitConnected("edge")
	if can, _ := e.storedPolicy("edge"); !can || !e.svc.CanProbe("edge") {
		t.Fatal("an agent announcing the feature is not remembered as able")
	}
	e.results(a, agentproto.Results{ProbePolicy: &agentproto.ProbePolicy{State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"},
		Kinds: []string{"tcp"}, RunsPerMinute: 30}})
	if _, p := e.storedPolicy("edge"); p.State != agentproto.PolicyOn || p.Targets[0] != "192.0.2.0/24" {
		t.Fatalf("stored policy %+v", p)
	}

	done := make(chan probeOut, 1)
	job := agentproto.ProbeJob{ID: 11, Check: 4, Kind: "tcp", Params: agentproto.ProbeParams{Address: "192.0.2.4", Port: 443}, TimeoutMS: 2000}
	go func() {
		r, err := e.svc.Probe(ctx, "edge", job)
		done <- probeOut{r, err}
	}()
	req := e.nextRequest(lines)
	if req.Type != agentproto.TypeProbe || req.Probe == nil || req.Probe.ID != 11 || req.Probe.Params.Port != 443 {
		t.Fatalf("request %+v", req)
	}
	// Another agent answering this run, and an answer to a run nobody waits for, are dropped.
	e.results(b, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 11, State: agentproto.ProbeDown, Reason: "@timeout"}}})
	e.results(a, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 99, State: agentproto.ProbeDown}}})
	select {
	case out := <-done:
		t.Fatalf("answered by the wrong report: %+v", out)
	case <-time.After(50 * time.Millisecond):
	}
	e.results(a, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 11, Check: 4, State: agentproto.ProbeUp, DurationMS: 12}}})
	out := <-done
	if out.err != nil || out.res.State != agentproto.ProbeUp || out.res.DurationMS != 12 {
		t.Fatalf("answer %+v %v", out.res, out.err)
	}
	e.svc.mu.Lock()
	waiting := len(e.svc.probeWaits)
	e.svc.mu.Unlock()
	if waiting != 0 {
		t.Error("a finished run is still waited for")
	}
}

func TestProbeIsNeverSentToAnAgentThatCannot(t *testing.T) {
	e := newEnv(t)
	e.addHost("old")
	a := e.enrolledAgent("old")
	lines := e.openStream(a, agentproto.FeatureScan) // an agent from before spec 092
	e.waitConnected("old")
	if _, err := e.svc.Probe(ctx, "old", agentproto.ProbeJob{ID: 1, Kind: "tcp"}); !errors.Is(err, ErrProbeUnsupported) {
		t.Errorf("old agent: %v", err)
	}
	if _, err := e.svc.Probe(ctx, "nobody", agentproto.ProbeJob{ID: 2, Kind: "tcp"}); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
	select {
	case l := <-lines:
		t.Fatalf("the old agent was sent %s", l)
	case <-time.After(100 * time.Millisecond):
	}
	if can, _ := e.storedPolicy("old"); can {
		t.Error("an old agent is remembered as able")
	}
}

func TestProbeSecretOnlyWhenTheHostAcceptsIt(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureProbe)
	e.waitConnected("edge")
	job := agentproto.ProbeJob{ID: 3, Kind: "http", Secret: "hunter2", TimeoutMS: 1000}
	// No report yet on this stream, then one without secrets: the secret is never sent.
	if _, err := e.svc.Probe(ctx, "edge", job); !errors.Is(err, ErrSecretRefused) {
		t.Errorf("no policy: %v", err)
	}
	e.results(a, agentproto.Results{ProbePolicy: &agentproto.ProbePolicy{State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"}, Kinds: []string{"http"}}})
	if _, err := e.svc.Probe(ctx, "edge", job); !errors.Is(err, ErrSecretRefused) {
		t.Errorf("secrets not allowed: %v", err)
	}
	select {
	case l := <-lines:
		t.Fatalf("sent %s", l)
	case <-time.After(50 * time.Millisecond):
	}
	e.results(a, agentproto.Results{ProbePolicy: &agentproto.ProbePolicy{State: agentproto.PolicyOn, Targets: []string{"192.0.2.0/24"},
		Kinds: []string{"http"}, Allow: agentproto.ProbeAllow{Secrets: true}}})
	c, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	go func() { _, _ = e.svc.Probe(c, "edge", job) }()
	if req := e.nextRequest(lines); req.Probe == nil || req.Probe.Secret != "hunter2" {
		t.Errorf("allowed: %+v", req)
	}
}

func TestProbeEndsWhenTheAgentGoes(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureProbe)
	e.waitConnected("edge")
	done := make(chan probeOut, 1)
	go func() {
		r, err := e.svc.Probe(ctx, "edge", agentproto.ProbeJob{ID: 5, Kind: "tcp", TimeoutMS: 1000})
		done <- probeOut{r, err}
	}()
	e.nextRequest(lines)
	e.svc.closeStream("edge")
	if out := <-done; !errors.Is(out.err, ErrOffline) {
		t.Errorf("disconnected: %+v", out)
	}
	// And a run nobody answers ends with its context.
	e.openStream(a, agentproto.FeatureProbe)
	e.waitConnected("edge")
	c, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := e.svc.Probe(c, "edge", agentproto.ProbeJob{ID: 6, Kind: "tcp", TimeoutMS: 1000}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("no answer: %v", err)
	}
}

func TestBoundPolicy(t *testing.T) {
	long := strings.Repeat("x", 1000)
	p := boundPolicy(agentproto.ProbePolicy{State: "weird", Reason: long, Targets: make([]string, 200), Ports: make([]int, 200),
		Kinds: []string{"tcp", "averyveryverylongkind"}, RunsPerMinute: 1e6})
	if p.State != agentproto.PolicyIgnored || len(p.Reason) != maxPolicyReason || len(p.Targets) != agentproto.ProbeMaxTargets ||
		len(p.Ports) != agentproto.ProbeMaxTargets || len(p.Kinds) != 1 || p.RunsPerMinute != agentproto.ProbeMaxRunsPerMinute {
		t.Errorf("bounded: state %s, reason %d, targets %d, ports %d, kinds %v, rate %d", p.State, len(p.Reason), len(p.Targets), len(p.Ports), p.Kinds, p.RunsPerMinute)
	}
}

func TestProbeDropsAnAnswerOfAnotherCheck(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureProbe)
	e.waitConnected("edge")
	done := make(chan probeOut, 1)
	go func() {
		r, err := e.svc.Probe(ctx, "edge", agentproto.ProbeJob{ID: 42, Check: 8, Kind: "tcp", TimeoutMS: 1000})
		done <- probeOut{r, err}
	}()
	e.nextRequest(lines)
	// The same number from another check: an answer from before a restart.
	e.results(a, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 42, Check: 7, State: agentproto.ProbeDown}}})
	select {
	case out := <-done:
		t.Fatalf("a stale answer was taken: %+v", out)
	case <-time.After(50 * time.Millisecond):
	}
	e.results(a, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 42, Check: 8, State: agentproto.ProbeUp}}})
	if out := <-done; out.err != nil || out.res.State != agentproto.ProbeUp {
		t.Errorf("answer %+v", out)
	}
}

func TestProbeKeepsAnAnswerThatCameWithTheDisconnect(t *testing.T) {
	e := newEnv(t)
	e.addHost("edge")
	a := e.enrolledAgent("edge")
	lines := e.openStream(a, agentproto.FeatureProbe)
	e.waitConnected("edge")
	done := make(chan probeOut, 1)
	go func() {
		r, err := e.svc.Probe(ctx, "edge", agentproto.ProbeJob{ID: 43, Check: 8, Kind: "tcp", TimeoutMS: 1000})
		done <- probeOut{r, err}
	}()
	e.nextRequest(lines)
	e.results(a, agentproto.Results{Probes: []agentproto.ProbeResult{{ID: 43, Check: 8, State: agentproto.ProbeUp}}})
	e.svc.closeStream("edge")
	if out := <-done; out.err != nil || out.res.State != agentproto.ProbeUp {
		t.Errorf("answer %+v", out)
	}
}
