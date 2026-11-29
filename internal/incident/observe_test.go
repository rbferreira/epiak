// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/events"
)

// TestObserve: the observer gets each state change of an object once, and each change of an
// incident, including its resolution (spec 004, research R4); a guest held by its node's incident
// is impacted, not down.
func TestObserve(t *testing.T) {
	nodes, deps := nodeWithGuests()
	e := newEnv(t, nodes...)
	var mu sync.Mutex
	var got []events.Event
	e.eng.Observe(func(ev events.Event) {
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	states := func(key string) []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, ev := range got {
			if c, ok := ev.Data.(StateChange); ok && c.Key == key {
				out = append(out, c.State)
			}
		}
		return out
	}
	incidents := func() []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, ev := range got {
			if c, ok := ev.Data.(IncidentChange); ok && (len(out) == 0 || out[len(out)-1] != c.State) {
				out = append(out, c.State)
			}
		}
		return out
	}

	all := append([]string{"host:pve1"}, deps...)
	e.report(false, all...)
	if s := states("host:pve1"); len(s) != 1 || s[0] != "up" {
		t.Fatalf("first report: %v", s)
	}
	e.advance(90*time.Second, 10*time.Second, true, append(deps, "host:pve1")...)
	if s := states("host:pve1"); len(s) != 2 || s[1] != "down" {
		t.Errorf("node: %v", s)
	}
	if s := states(deps[0]); len(s) < 2 || s[len(s)-1] != "impacted" {
		t.Errorf("guest: %v", s)
	}
	if objs := e.eng.Objects(e.clk.Now()); objs[deps[0]].State != "impacted" || objs[deps[0]].Incident == nil {
		t.Errorf("guest in Objects: %+v", objs[deps[0]])
	}
	if st := e.eng.State(deps[0], e.clk.Now()); st != "down" {
		t.Errorf("State keeps reporting a held failure as down, got %q", st)
	}
	e.advance(10*time.Second, 10*time.Second, false, all...)
	if s := states("host:pve1"); s[len(s)-1] != "up" {
		t.Errorf("node after recovery: %v", s)
	}
	if inc := incidents(); len(inc) < 2 || inc[0] != "open" || inc[len(inc)-1] != "resolved" {
		t.Errorf("incident changes: %v", inc)
	}
}
