// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 014: a recovery time keeps an incident open until the object has passed for that long.

func recSvc(recoverS int64) inventory.Node {
	n := svc(1, "web1")
	n.ConfirmS, n.RecoverS, n.Parents = 0, recoverS, nil
	return n
}

func (e *env) resolvedDetail() string {
	e.t.Helper()
	var d string
	_ = e.db.Read().QueryRow(`SELECT detail FROM incident_events WHERE kind = 'resolved' ORDER BY id DESC LIMIT 1`).Scan(&d)
	return d
}

func TestRecoveryWindowClosesOnceAfterTheTime(t *testing.T) {
	e := newEnv(t, recSvc(120))
	e.clk.Advance(time.Second)
	e.report(true, "check:1")
	e.expect("opened:web1/svc1")
	e.advance(110*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1")
	if got := e.eng.State("check:1", e.clk.Now()); got != "down" || len(e.eng.Open()) != 1 {
		t.Fatalf("inside the window: %s, %v", got, e.eng.Open())
	}
	e.advance(20*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
	if len(e.eng.Open()) != 0 || e.eng.State("check:1", e.clk.Now()) != "up" {
		t.Errorf("after the window: %v", e.eng.Open())
	}
	if d := e.resolvedDetail(); d != `{"recovery_s":120,"resolution":"recovered"}` {
		t.Errorf("resolved detail: %s", d)
	}
}

// An incident closed at once because its object is stopped on purpose served no recovery window,
// whatever passes came before it: its closing says no "after N s of passing" (#386).
func TestASilencedCloseSaysNoRecoveryTime(t *testing.T) {
	e := newEnv(t, recSvc(120))
	m := &fakeMuter{muted: map[string]bool{}}
	e.eng.SetMuter(m)
	e.advance(30*time.Second, 10*time.Second, false, "check:1") // passing as usual
	e.clk.Advance(10 * time.Second)
	e.report(true, "check:1")
	e.expect("opened:web1/svc1")
	m.mu.Lock()
	m.muted["check:1"] = true
	m.mu.Unlock()
	e.clk.Advance(10 * time.Second)
	e.report(true, "check:1")
	if len(e.eng.Open()) != 0 {
		t.Fatalf("still open after the stop on purpose: %v", e.eng.Open())
	}
	if d := e.resolvedDetail(); strings.Contains(d, "recovery_s") {
		t.Errorf("resolved detail: %s", d)
	}
}

func TestRecoveryWindowRestartsOnAFailure(t *testing.T) {
	e := newEnv(t, recSvc(120))
	e.report(true, "check:1")
	e.advance(100*time.Second, 10*time.Second, false, "check:1")
	e.advance(10*time.Second, 10*time.Second, true, "check:1") // inside the window: same outage
	e.advance(100*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1") // no second incident, no resolved: the count started over
	e.advance(30*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
}

func TestRecoveryOffClosesAtTheFirstPass(t *testing.T) {
	e := newEnv(t, recSvc(0))
	e.report(true, "check:1")
	e.clk.Advance(10 * time.Second)
	e.report(false, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
	if d := e.resolvedDetail(); d != `{"resolution":"recovered"}` {
		t.Errorf("resolved detail: %s", d)
	}
}

// The engine clock closes the window even when the check reports nothing more after its pass.
func TestRecoveryWindowEndsByTick(t *testing.T) {
	e := newEnv(t, recSvc(120))
	e.report(true, "check:1")
	e.clk.Advance(10 * time.Second)
	e.report(false, "check:1")
	e.clk.Advance(110 * time.Second)
	e.eng.Tick(ctx)
	e.expect("opened:web1/svc1")
	e.clk.Advance(10 * time.Second)
	e.eng.Tick(ctx)
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
}

// A service that blips back for a probe and fails again is one outage, not a flapping one.
func TestRecoveryWindowSmoothsFlapping(t *testing.T) {
	e := newEnv(t, recSvc(120))
	for i := range 8 {
		e.clk.Advance(time.Minute)
		e.report(i%2 == 0, "check:1")
	}
	e.expect("opened:web1/svc1")
	if open := e.eng.Open(); len(open) != 1 || open[0].State != "open" {
		t.Errorf("open: %+v", open)
	}
}

func TestRecoveryWindowInMaintenanceClosesSilently(t *testing.T) {
	e := newEnv(t, recSvc(60))
	e.maint.set("check:1", true)
	e.report(true, "check:1")
	e.advance(30*time.Second, 10*time.Second, false, "check:1")
	if len(e.eng.Open()) != 0 {
		t.Fatalf("opened inside the window: %v", e.eng.Open())
	}
	e.advance(40*time.Second, 10*time.Second, false, "check:1")
	e.expect()
	if len(e.eng.Open()) != 0 {
		t.Errorf("open: %v", e.eng.Open())
	}
}

// A child recovering when its parent incident ends is passing: it must not be re-armed as failing.
func TestRecoveringChildIsNotReleasedAsFailing(t *testing.T) {
	child := svc(1, "pve1")
	child.RecoverS = 120
	e := newEnv(t, host("pve1"), child)
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1", "check:1")
	e.expect("opened:pve1")
	e.advance(10*time.Second, 10*time.Second, false, "check:1") // child passes, window running
	if open := e.eng.Open(); len(open) != 1 || open[0].ImpactedCount != 1 {
		t.Fatalf("child still impacted inside its window: %+v", open)
	}
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1", "check:1") // the parent is back
	e.expect("opened:pve1", "resolved:pve1")
	e.advance(5*time.Minute, 10*time.Second, false, "host:pve1", "check:1")
	e.expect("opened:pve1", "resolved:pve1") // no incident of its own
	if len(e.eng.Open()) != 0 {
		t.Errorf("open: %v", e.eng.Open())
	}
}

func TestRecoveringChildLeavesTheImpactsAfterItsTime(t *testing.T) {
	child := svc(1, "pve1")
	child.RecoverS = 60
	e := newEnv(t, host("pve1"), child)
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1", "check:1")
	e.advance(40*time.Second, 10*time.Second, false, "check:1")
	if open := e.eng.Open(); open[0].ImpactedCount != 1 {
		t.Fatalf("impacted: %+v", open)
	}
	e.advance(30*time.Second, 10*time.Second, false, "check:1")
	if open := e.eng.Open(); open[0].ImpactedCount != 0 {
		t.Errorf("impacted after the window: %+v", open)
	}
}

// The window is not stored: after a restart the first pass starts a full one.
func TestRecoveryWindowAfterARestart(t *testing.T) {
	e := newEnv(t, recSvc(120))
	e.report(true, "check:1")
	e.start()
	e.advance(110*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1")
	if len(e.eng.Open()) != 1 {
		t.Fatalf("open: %v", e.eng.Open())
	}
	e.advance(30*time.Second, 10*time.Second, false, "check:1")
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
}

// With the parent holding a window of its own, objects behind it stay impacted until it ends.
func TestParentRecoveryHoldsItsIncident(t *testing.T) {
	p := host("pve1")
	p.RecoverS = 60
	e := newEnv(t, p, svc(1, "pve1"))
	e.advance(70*time.Second, 10*time.Second, true, "host:pve1", "check:1")
	e.advance(40*time.Second, 10*time.Second, false, "host:pve1", "check:1")
	e.expect("opened:pve1")
	e.advance(30*time.Second, 10*time.Second, false, "host:pve1", "check:1")
	e.expect("opened:pve1", "resolved:pve1")
}
