// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The last report the engine heard about an agent is the state the service remembers, even when a
// contact lands while the silence is being reported (issue 376).
func TestLastLivenessReportMatchesTheMap(t *testing.T) {
	e := newEnv(t)
	e.enroll(e.token("web1"))
	var mu sync.Mutex
	var got []bool
	inSilent, release := make(chan struct{}), make(chan struct{})
	e.svc.cfg.Report = func(_ string, failing bool, _ string, _ time.Time) {
		if failing {
			close(inSilent)
			<-release
		}
		mu.Lock()
		got = append(got, failing)
		mu.Unlock()
	}
	e.clock.Advance(2 * agentproto.LivenessTimeout)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e.svc.checkLiveness(ctx) }()
	<-inSilent // the check has marked the agent silent and is reporting it
	go func() { defer wg.Done(); e.svc.touch("web1", func(*liveness) {}) }()
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	e.svc.mu.Lock()
	want := e.svc.reported["web1"]
	e.svc.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || got[len(got)-1] != want {
		t.Errorf("reports %v, but the service remembers failing=%v", got, want)
	}
}

// #641: after the server starts, an agent it has not heard from is reported only once its minute
// has passed, as silent. Reported as passing first, it closed its open incident as recovered at
// every restart, and opened it again a minute later.
func TestAgentNotHeardSinceTheStartIsNotReportedPassing(t *testing.T) {
	e := newEnv(t)
	e.enroll(e.token("web1"))
	e.clock.Advance(time.Hour)
	svc := New(e.svc.cfg) // the server starts again: nothing heard from anyone yet
	var mu sync.Mutex
	var got []bool
	var at []time.Time
	svc.cfg.Report = func(_ string, failing bool, _ string, when time.Time) {
		mu.Lock()
		defer mu.Unlock()
		got, at = append(got, failing), append(at, when)
	}
	start := e.clock.Now()
	for range 11 { // the liveness passes of the first 55 s
		e.clock.Advance(livenessEvery)
		svc.checkLiveness(ctx)
	}
	mu.Lock()
	if len(got) != 0 {
		t.Errorf("reported %v before the agent's minute had passed", got)
	}
	mu.Unlock()
	e.clock.Advance(livenessEvery)
	svc.checkLiveness(ctx)
	mu.Lock()
	if len(got) != 1 || !got[0] || !at[0].Equal(start.Add(agentproto.LivenessTimeout)) {
		t.Errorf("reports %v at %v, want one silence at %v", got, at, start.Add(agentproto.LivenessTimeout))
	}
	mu.Unlock()
	// Heard from at last: reported back at once.
	svc.touch("web1", func(*liveness) {})
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[1] {
		t.Errorf("reports %v, want the silence and then the return", got)
	}
}

// An agent that connects soon after the start is reported passing at the next liveness pass.
func TestAgentHeardSoonAfterTheStartIsReported(t *testing.T) {
	e := newEnv(t)
	e.enroll(e.token("web1"))
	svc := New(e.svc.cfg)
	var mu sync.Mutex
	var got []bool
	svc.cfg.Report = func(_ string, failing bool, _ string, _ time.Time) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, failing)
	}
	e.clock.Advance(livenessEvery)
	svc.checkLiveness(ctx)
	e.clock.Advance(2 * time.Second)
	svc.touch("web1", func(*liveness) {})
	e.clock.Advance(livenessEvery)
	svc.checkLiveness(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] {
		t.Errorf("reports %v, want one pass", got)
	}
}
