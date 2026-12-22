// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func (e *env) sendEvents(t *testing.T, a *agent, evs ...agentproto.HostEvent) {
	t.Helper()
	b, _ := json.Marshal(agentproto.Results{Events: evs})
	if code, body := a.post(t, e.srv.URL, agentproto.PathResults, b); code != 204 {
		t.Fatalf("results: %d %s", code, body)
	}
}

type storedEvent struct{ kind, dedupe, detail string }

func (e *env) events(t *testing.T) []storedEvent {
	t.Helper()
	rows, err := e.db.Read().QueryContext(ctx, `SELECT kind, dedupe, detail FROM host_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []storedEvent
	for rows.Next() {
		var s storedEvent
		if err := rows.Scan(&s.kind, &s.dedupe, &s.detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// An event the agent sends again is stored once; its detail is cut to short plain strings; a kind
// or key that is not plain is refused (spec 087, FR-009 and FR-011).
func TestHostEventsAreStoredOnceAndCleaned(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	ev := agentproto.HostEvent{Key: "reboot:abcd1234", At: e.clock.Now().Add(-time.Hour), Kind: agentproto.EventReboot,
		Detail: map[string]string{"shutdown": "unclean", "long": strings.Repeat("x", 200), "Bad Key": "x", "ctl": "a\x1b[31mb"}}
	e.sendEvents(t, a, ev, ev)
	e.sendEvents(t, a, ev, agentproto.HostEvent{Key: "bad key!", Kind: "oom_kill"}, agentproto.HostEvent{Key: "k", Kind: "Not Plain"})
	got := e.events(t)
	if len(got) != 1 || got[0].kind != "reboot" || got[0].dedupe != "reboot:abcd1234" {
		t.Fatalf("%+v", got)
	}
	var d map[string]string
	if err := json.Unmarshal([]byte(got[0].detail), &d); err != nil {
		t.Fatal(err)
	}
	if d["shutdown"] != "unclean" || len(d["long"]) != 64 || d["ctl"] != "a[31mb" || len(d) != 3 {
		t.Errorf("detail %v", d)
	}
}

// A host that floods events keeps the first sixty of the hour and a count of the rest, not a table
// that grows without end.
func TestHostEventsAreCappedPerHour(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	for batch := 0; batch < 3; batch++ {
		var evs []agentproto.HostEvent
		for i := 0; i < 30; i++ {
			evs = append(evs, agentproto.HostEvent{Key: fmt.Sprintf("oom:b:%d", batch*30+i), Kind: agentproto.EventOOM})
		}
		e.sendEvents(t, a, evs...)
	}
	got := e.events(t)
	oom, dropped := 0, ""
	for _, s := range got {
		switch s.kind {
		case agentproto.EventOOM:
			oom++
		case EventsDropped:
			dropped = s.detail
		}
	}
	if oom != maxEventsPerHour || dropped != `{"count":"30"}` {
		t.Errorf("%d stored, dropped %s", oom, dropped)
	}
}

type leaveCall struct {
	host, kind string
	at         time.Time
}

// leaveSpy records what the service tells the engine (spec 116).
type leaveSpy struct {
	mu      sync.Mutex
	leaves  []leaveCall
	returns []string
}

func (l *leaveSpy) Leaves() []leaveCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]leaveCall(nil), l.leaves...)
}

func (l *leaveSpy) Returns() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.returns...)
}

// leaveSpy sets the callbacks of spec 116 on the env's service, before any request.
func (e *env) leaveSpy() *leaveSpy {
	l := &leaveSpy{}
	e.svc.cfg.Leaving = func(host, kind string, at time.Time) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.leaves = append(l.leaves, leaveCall{host, kind, at})
	}
	e.svc.cfg.Returned = func(host string, _ time.Time) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.returns = append(l.returns, host)
	}
	return l
}

func (e *env) heartbeat(t *testing.T, a *agent, hb agentproto.Heartbeat) {
	t.Helper()
	b, _ := json.Marshal(hb)
	if code, body := a.post(t, e.srv.URL, agentproto.PathHeartbeat, b); code != 204 {
		t.Fatalf("heartbeat: %d %s", code, body)
	}
}

// A heartbeat that says the machine is leaving is stored once as a shutdown event with its kind,
// and the engine is told once (spec 116, FR-013). A kind the server does not know arrives as unknown.
func TestHeartbeatLeavingIsRecordedAndPassedOn(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
	got := e.events(t)
	if len(got) != 1 || got[0].kind != agentproto.EventShutdown || got[0].detail != `{"kind":"reboot"}` ||
		got[0].dedupe != fmt.Sprintf("shutdown:%d", e.clock.Now().Unix()) {
		t.Fatalf("events %+v", got)
	}
	if l := spy.Leaves(); len(l) != 1 || l[0].host != "web1" || l[0].kind != "reboot" || !l[0].at.Equal(e.clock.Now()) {
		t.Errorf("Leaving calls %+v", l)
	}

	e.clock.Advance(time.Minute)
	e.heartbeat(t, a, agentproto.Heartbeat{Leaving: &agentproto.Leaving{Kind: "teleport"}})
	got = e.events(t)
	if len(got) != 2 || got[1].detail != `{"kind":"unknown"}` {
		t.Fatalf("events %+v", got)
	}
	if l := spy.Leaves(); len(l) != 2 || l[1].kind != agentproto.LeaveUnknown {
		t.Errorf("Leaving calls %+v", l)
	}
}

// A heartbeat without the field records and calls nothing; a server without the callbacks takes
// the notice all the same.
// A notice repeated within the minute is taken once: one event, one call.
func TestHeartbeatLeavingRepeatedIsTakenOnce(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	for i := 0; i < 5; i++ {
		e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
		e.clock.Advance(2 * time.Second)
	}
	if l := spy.Leaves(); len(l) != 1 || len(e.events(t)) != 1 {
		t.Errorf("calls %+v, events %+v", l, e.events(t))
	}
	e.clock.Advance(leavingEvery)
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
	if l := spy.Leaves(); len(l) != 2 {
		t.Errorf("a minute later it is taken again: %+v", l)
	}
}

// A machine rebooted again within the minute is a second shutdown once its agent came back in
// between: the minute only stops repeats of one notice (#699).
func TestHeartbeatLeavingAfterAReturnIsTakenAgain(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
	e.clock.Advance(20 * time.Second)
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "returned", func() bool { return len(spy.Returns()) == 1 })
	e.clock.Advance(20 * time.Second)
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
	if l := spy.Leaves(); len(l) != 2 || len(e.events(t)) != 2 {
		t.Errorf("calls %+v, events %+v", l, e.events(t))
	}
}

func TestHeartbeatWithoutLeavingCallsNothing(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now()})
	if l := spy.Leaves(); len(l) != 0 || len(e.events(t)) != 0 {
		t.Errorf("calls %+v, events %+v", l, e.events(t))
	}

	e.svc.cfg.Leaving, e.svc.cfg.Returned = nil, nil
	e.heartbeat(t, a, agentproto.Heartbeat{Leaving: &agentproto.Leaving{Kind: agentproto.LeaveHalt}})
	if got := e.events(t); len(got) != 1 || got[0].detail != `{"kind":"halt"}` {
		t.Errorf("events %+v", got)
	}
}

// A stream that connects tells the engine its agent is back.
func TestStreamConnectingCallsReturned(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	_, _, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "returned", func() bool { return len(spy.Returns()) == 1 })
	if r := spy.Returns(); r[0] != "web1" {
		t.Errorf("Returned calls %v", r)
	}
}

// Events go with the retention and with the host.
func TestHostEventsArePrunedWithTheHistory(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	e.sendEvents(t, a, agentproto.HostEvent{Key: "old", Kind: "reboot", At: e.clock.Now().Add(-20 * 24 * time.Hour)},
		agentproto.HostEvent{Key: "new", Kind: "reboot", At: e.clock.Now().Add(-time.Hour)})
	if n, err := PruneHistory(ctx, e.db, e.clock.Now().Add(-10*24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if got := e.events(t); len(got) != 1 || got[0].dedupe != "new" {
		t.Errorf("%+v", got)
	}
}

// #643: a heartbeat says the agent is there, so it tells the engine as a connection does. An agent
// back within 10 s of its notice (a container reboots in 8 s) has its connection taken as the old one
// being replaced; its next heartbeat ends the window. The notice itself is no return.
func TestHeartbeatCallsReturned(t *testing.T) {
	e := newEnv(t)
	spy := e.leaveSpy()
	a, _, _ := e.enroll(e.token("web1"))
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Leaving: &agentproto.Leaving{Kind: agentproto.LeaveReboot}})
	if r := spy.Returns(); len(r) != 0 {
		t.Fatalf("the notice was taken as a return: %v", r)
	}
	e.clock.Advance(agentproto.HeartbeatInterval)
	e.heartbeat(t, a, agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now()})
	if r := spy.Returns(); len(r) != 1 || r[0] != "web1" {
		t.Errorf("Returned calls %v", r)
	}
}
