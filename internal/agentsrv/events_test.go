// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"encoding/json"
	"fmt"
	"strings"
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
