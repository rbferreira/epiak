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
