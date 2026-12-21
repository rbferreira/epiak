// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"
)

// nodeGuestService is a node, a guest on it and a service of the guest.
func nodeGuestService(t *testing.T) *env {
	e := newEnv(t, host("pve1"), host("guest1", "pve1"), svc(1, "guest1"))
	e.report(false, "host:pve1", "host:guest1", "check:1")
	return e
}

func (e *env) none() {
	e.t.Helper()
	e.expect()
	if got, err := List(ctx, e.db, Filter{State: "all"}); err != nil || len(got) != 0 {
		e.t.Errorf("incidents: %+v %v", got, err)
	}
}

// TestGuestStartingAfterItsNodeAnsweredIsNotAnIncident (#470): a node restarts in under a minute, so
// its own failure never opens anything. Its guest, confirmed meanwhile, waited for it; when the
// node answers again the guest is still starting, and gets time to come back. Before, it opened in
// the instant the node answered and closed seconds later.
func TestGuestStartingAfterItsNodeAnsweredIsNotAnIncident(t *testing.T) {
	e := nodeGuestService(t)
	e.advance(30*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.advance(40*time.Second, 10*time.Second, true, "host:guest1", "check:1", "host:pve1") // the guest confirms and waits
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1")                          // the node answers
	e.none()
	e.advance(20*time.Second, 10*time.Second, true, "host:guest1", "check:1") // the guest is starting
	e.advance(10*time.Second, 10*time.Second, false, "host:guest1")           // the guest answers
	e.advance(40*time.Second, 10*time.Second, true, "check:1")                // its service is starting
	e.advance(10*time.Second, 10*time.Second, false, "check:1")
	e.advance(5*time.Minute, 10*time.Second, false, "host:pve1", "host:guest1", "check:1")
	e.none()
}

// TestGuestThatDoesNotComeBackOpensAfterItsReturnTime: the return time counts from the moment the
// node answered. The guest's service is listed in the guest's incident: it never announces itself
// ahead of the guest it waits for.
func TestGuestThatDoesNotComeBackOpensAfterItsReturnTime(t *testing.T) {
	e := nodeGuestService(t)
	e.advance(30*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.advance(40*time.Second, 10*time.Second, true, "host:guest1", "check:1", "host:pve1")
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1")
	e.advance(ReturnTime-10*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.none()
	e.advance(20*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.expect("opened:guest1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:guest1" || open[0].ImpactedCount != 1 {
		t.Errorf("open: %+v", open)
	}
}

// TestServiceGetsItsOwnReturnTimeAfterItsHost: each level counts from the return of what it depends
// on. The guest answers two minutes after its node; its service then has the return time from
// there, and failing past it is an incident of the service alone.
func TestServiceGetsItsOwnReturnTimeAfterItsHost(t *testing.T) {
	e := nodeGuestService(t)
	e.advance(30*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.advance(40*time.Second, 10*time.Second, true, "host:guest1", "check:1", "host:pve1")
	e.advance(10*time.Second, 10*time.Second, false, "host:pve1")
	e.advance(2*time.Minute, 10*time.Second, true, "host:guest1", "check:1")
	e.advance(10*time.Second, 10*time.Second, false, "host:guest1")
	e.advance(ReturnTime-10*time.Second, 10*time.Second, true, "check:1")
	e.none()
	e.advance(20*time.Second, 10*time.Second, true, "check:1")
	e.expect("opened:guest1/svc1")
}

// TestDependentWaitsWhileItsParentWaits: a service confirmed while its host, confirmed too, still
// waits for the node's outcome does not open ahead of it. Before, it opened and was merged into the
// host's incident in the same instant: two messages for one outage.
func TestDependentWaitsWhileItsParentWaits(t *testing.T) {
	e := nodeGuestService(t)
	e.advance(50*time.Second, 10*time.Second, true, "host:guest1", "check:1")
	e.advance(20*time.Second, 10*time.Second, true, "host:guest1", "check:1", "host:pve1") // both confirm and wait
	e.none()
	e.advance(50*time.Second, 10*time.Second, true, "host:guest1", "check:1", "host:pve1") // the node confirms
	e.expect("opened:pve1")
	if open := e.eng.Open(); len(open) != 1 || open[0].ImpactedCount != 2 {
		t.Errorf("open: %+v", open)
	}
}

// TestAParentThatKeepsBlinkingDoesNotPostponeForEver: a node that fails for a moment every three
// minutes, each time as its guest's return time ends, gives the guest time again and again. A guest
// that never comes back still gets its incident: past ReturnMax its failure is its own.
func TestAParentThatKeepsBlinkingDoesNotPostponeForEver(t *testing.T) {
	e := nodeGuestService(t)
	start := e.clk.Now()
	nodeFails := func() bool { // 20 s of failure ending 5 s after each of the guest's confirmations
		d := e.clk.Now().Sub(start) - 45*time.Second
		return d >= 0 && d%(ReturnTime+5*time.Second) < 20*time.Second
	}
	opened := time.Duration(0)
	for e.clk.Now().Sub(start) < 30*time.Minute {
		e.clk.Advance(5 * time.Second)
		e.report(true, "host:guest1")
		e.report(nodeFails(), "host:pve1")
		e.eng.Tick(ctx)
		if len(e.eng.Open()) > 0 {
			opened = e.clk.Now().Sub(start)
			break
		}
	}
	if opened == 0 || opened < ReturnMax || opened > ReturnMax+2*ReturnTime {
		t.Fatalf("the guest's incident opened after %v, want a little after %v", opened, ReturnMax)
	}
	if open := e.eng.Open(); open[0].Root != "host:guest1" {
		t.Errorf("open: %+v", open)
	}
}

// TestACircleOfDependenciesStillOpens: a circle is refused where dependencies are declared. If one
// reaches the engine anyway, the two objects do not wait for each other for ever: one opens and
// lists the other.
func TestACircleOfDependenciesStillOpens(t *testing.T) {
	e := newEnv(t, host("a1", "b1"), host("b1", "a1"))
	e.report(false, "host:a1", "host:b1")
	e.advance(2*time.Minute, 10*time.Second, true, "host:a1", "host:b1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].ImpactedCount != 1 {
		t.Fatalf("open: %+v", open)
	}
}
