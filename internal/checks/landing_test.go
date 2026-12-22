// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
)

func TestLandingObserve(t *testing.T) {
	type step struct {
		remote  string
		changed bool
		want    string // the landing afterwards
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"three in a row set it", []step{{"a", false, ""}, {"a", false, ""}, {"a", true, "a"}, {"a", false, "a"}}},
		{"two are not enough", []step{{"a", false, ""}, {"a", false, ""}, {"b", false, ""}}},
		{"a break starts the count again", []step{{"a", false, ""}, {"a", false, ""}, {"b", false, ""}, {"a", false, ""}, {"a", false, ""}, {"a", true, "a"}}},
		{"one other run does not drop it", []step{{"a", false, ""}, {"a", false, ""}, {"a", true, "a"}, {"b", false, "a"}, {"a", false, "a"}, {"a", false, "a"}}},
		{"two other runs do not drop it", []step{{"a", false, ""}, {"a", false, ""}, {"a", true, "a"}, {"b", false, "a"}, {"b", false, "a"}}},
		{"three in a row on another address replace it", []step{{"a", false, ""}, {"a", false, ""}, {"a", true, "a"}, {"b", false, "a"}, {"b", false, "a"}, {"b", true, "b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var l landing
			for i, s := range tt.steps {
				if got := l.observe(s.remote); got != s.changed || l.addr != s.want {
					t.Fatalf("step %d (%s): changed=%v landing=%q, want %v %q", i, s.remote, got, l.addr, s.changed, s.want)
				}
			}
		})
	}
}

// landEnv runs checks by hand, one run at a time, with a prober that answers what the test says.
type landEnv struct {
	s       *Scheduler
	answers map[int64]*probe.Result
	changed int
}

func newLandEnv(cs ...inventory.Resolved) *landEnv {
	e := &landEnv{answers: map[int64]*probe.Result{}}
	e.s = New(&fakeSource{list: cs}, &recSink{}, &fakeReporter{}, clock.NewFake(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)),
		slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) time.Duration { return 10 * time.Second })
	e.s.SetLandingChanged(func() { e.changed++ })
	for _, c := range cs {
		e.answers[c.ID] = &probe.Result{Up: true}
		e.s.loops[c.ID] = &loop{c: c, s: e.s, prober: proberFunc(func() probe.Result { return *e.answers[c.ID] }),
			trigger: make(chan struct{}, 1), done: make(chan struct{})}
	}
	return e
}

// run makes the loop of check id run once, answering remote.
func (e *landEnv) run(id int64, up bool, remote string) {
	*e.answers[id] = probe.Result{Up: up, Remote: remote}
	e.s.loops[id].runOnce(context.Background(), false)
}

func TestLandings(t *testing.T) {
	http := check(1, "web1", false)
	http.Type = inventory.TypeHTTP
	e := newLandEnv(http)
	e.run(1, true, "192.0.2.20")
	e.run(1, true, "192.0.2.20")
	if got := e.s.Landings(); len(got) != 0 || e.changed != 0 {
		t.Fatalf("after two runs: %v, told %d times", got, e.changed)
	}
	e.run(1, true, "192.0.2.20")
	if got := e.s.Landings(); got[1] != "192.0.2.20" || e.changed != 1 {
		t.Fatalf("after three runs: %v, told %d times", got, e.changed)
	}
	// It is a copy.
	got := e.s.Landings()
	got[1] = "changed"
	if e.s.Landings()[1] != "192.0.2.20" {
		t.Error("Landings gave the live map")
	}
	// Kept while the check fails; a run that connected to nothing says nothing either way.
	e.run(1, false, "")
	e.run(1, false, "")
	e.run(1, false, "")
	e.run(1, false, "192.0.2.20")
	if got := e.s.Landings(); got[1] != "192.0.2.20" || e.changed != 1 {
		t.Fatalf("while failing: %v, told %d times", got, e.changed)
	}
	// The address moves: two runs are not enough, three are.
	e.run(1, true, "192.0.2.30")
	e.run(1, true, "192.0.2.30")
	if e.s.Landings()[1] != "192.0.2.20" {
		t.Fatal("dropped on two runs")
	}
	e.run(1, true, "192.0.2.30")
	if got := e.s.Landings(); got[1] != "192.0.2.30" || e.changed != 2 {
		t.Fatalf("after the move: %v, told %d times", got, e.changed)
	}
}

func TestLandingsOnlyWhatConnected(t *testing.T) {
	cases := map[string]func(c *inventory.Resolved){
		"a run that connected to nothing": nil,
		"a dns check":                     func(c *inventory.Resolved) { c.Type = inventory.TypeDNS },
		"a host's own check":              func(c *inventory.Resolved) { c.IsHostCheck = true },
		"an agent's vantage":              func(c *inventory.Resolved) { c.Vantages = []string{inventory.AgentVantage("web9")} },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			c := check(1, "web1", false)
			if mod != nil {
				mod(&c)
			}
			e := newLandEnv(c)
			remote := "192.0.2.20"
			if mod == nil {
				remote = ""
			}
			for range 5 {
				e.run(1, true, remote)
			}
			if got := e.s.Landings(); len(got) != 0 || e.changed != 0 {
				t.Fatalf("%v, told %d times", got, e.changed)
			}
		})
	}
}

func TestLandingForgottenWithItsCheck(t *testing.T) {
	c1, c2, c3 := check(1, "web1", false), check(2, "web1", false), check(3, "web1", false)
	e := newLandEnv(c1, c2, c3)
	for range 3 {
		e.run(1, true, "192.0.2.20")
		e.run(2, true, "192.0.2.20")
		e.run(3, true, "192.0.2.20")
	}
	if len(e.s.Landings()) != 3 || e.changed != 3 {
		t.Fatalf("%v, told %d times", e.s.Landings(), e.changed)
	}
	// Check 1 is removed and check 3 tests another address now: both are forgotten, and the engine is
	// told once. Check 2 is changed otherwise: it keeps where it lands, which its loop restarting does
	// not change (#649).
	c2.IntervalS = 60
	c3.Params.Address = "192.0.2.30"
	e.s.source = &fakeSource{list: []inventory.Resolved{c2, c3}}
	for _, l := range e.s.loops {
		l.key = "stale" // so that Reload stops what it finds
		l.cancel = func() {}
		close(l.done)
	}
	e.s.base = context.Background()
	e.s.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result { return probe.Result{Up: true} }), nil
	})
	before := e.changed
	if err := e.s.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.s.Stop)
	if got := e.s.Landings(); !maps.Equal(got, map[int64]string{2: "192.0.2.20"}) {
		t.Errorf("after the reload: %v", got)
	}
	if e.changed != before+1 {
		t.Errorf("told %d times by the reload, want 1", e.changed-before)
	}
}

// memLandings is the inventory's column of landings, in memory.
type memLandings struct {
	mu sync.Mutex
	m  map[int64]string
}

func (s *memLandings) Landings(context.Context) (map[int64]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.m), nil
}

func (s *memLandings) SetLanding(_ context.Context, id int64, addr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if addr == "" {
		delete(s.m, id)
	} else {
		s.m[id] = addr
	}
	return nil
}

func (s *memLandings) get() map[int64]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.m)
}

// Where a check lands is kept across a restart of the server: written when it settles or moves,
// read at the start, so a check that cannot connect after the restart still depends on the host it
// landed on; forgotten with its check (#649).
func TestLandingKeptAcrossARestart(t *testing.T) {
	c := check(1, "web1", false)
	c.Type = inventory.TypeHTTP
	e := newLandEnv(c)
	st := &memLandings{m: map[int64]string{}}
	e.s.SetLandingStore(st)
	for range 3 {
		e.run(1, true, "192.0.2.20")
	}
	if got := st.get(); !maps.Equal(got, map[int64]string{1: "192.0.2.20"}) {
		t.Fatalf("stored when it settled: %v", got)
	}

	// The server restarts. The check has not run yet (the clock does not move), and its host is down.
	s := New(&fakeSource{list: []inventory.Resolved{c}}, &recSink{}, &fakeReporter{}, clock.NewFake(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)),
		slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) time.Duration { return 10 * time.Second })
	s.SetLandingStore(st)
	told := 0
	s.SetLandingChanged(func() { told++ })
	s.SetProber(func(inventory.Check, string, func() time.Time) (probe.Prober, error) {
		return proberFunc(func() probe.Result { return probe.Result{} }), nil
	})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	if got := s.Landings(); !maps.Equal(got, map[int64]string{1: "192.0.2.20"}) {
		t.Errorf("after the restart: %v", got)
	}
	if told != 1 {
		t.Errorf("the engine was told %d times at the start, want once: it learns the landing at its next apply", told)
	}

	// The check is removed: forgotten in the store too.
	s.source = &fakeSource{}
	if err := s.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := st.get(); len(got) != 0 {
		t.Errorf("kept after its check went: %v", got)
	}
}
