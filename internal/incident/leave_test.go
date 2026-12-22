// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// EnqueueRestart makes the tests' notifier a RestartNotifier: a restart message is recorded as
// "host_restarted:pve1" or "host_restarted:pve1+guest1,guest2".
func (r *recNotifier) EnqueueRestart(_ context.Context, _ *sql.Tx, rep RestartReport) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := rep.Hosts[0].Name
	var with []string
	for _, h := range rep.Hosts[1:] {
		with = append(with, h.Name)
	}
	if len(with) > 0 {
		name += "+" + strings.Join(with, ",")
	}
	r.sent = append(r.sent, sent{EventHostRestarted, Snapshot{RootName: name}})
	return nil
}

// owned gives nodes their host, as the inventory does.
func owned(nodes ...inventory.Node) []inventory.Node {
	for i, n := range nodes {
		switch {
		case strings.HasPrefix(n.Key, "host:"):
			nodes[i].Host = n.Name
		case len(n.Parents) > 0:
			nodes[i].Host = strings.TrimPrefix(n.Parents[0], "host:")
		}
	}
	return nodes
}

func agentOf(host string) inventory.Node {
	return inventory.Node{Key: "agent:" + host, Name: host, Parents: []string{"host:" + host}, Severity: inventory.High, ReleaseS: 60}
}

// restartEnv is a node with its agent, two guests on it, one with an agent, and a service of each.
func restartEnv(t *testing.T) *env {
	e := newEnv(t, owned(host("pve1"), agentOf("pve1"), host("guest1", "pve1"), agentOf("guest1"), svc(1, "guest1"),
		host("guest2", "pve1"), svc(2, "guest2"))...)
	e.report(false, restartKeys...)
	return e
}

var restartKeys = []string{"host:pve1", "agent:pve1", "host:guest1", "agent:guest1", "check:1", "host:guest2", "check:2"}

// step moves time and reports what is failing among restartKeys; the rest passes.
func (e *env) step(d time.Duration, failing ...string) {
	for elapsed := time.Duration(0); elapsed < d; elapsed += 10 * time.Second {
		e.clk.Advance(10 * time.Second)
		for _, k := range restartKeys {
			bad := false
			for _, f := range failing {
				bad = bad || f == k
			}
			if strings.HasPrefix(k, "agent:") && !bad {
				continue // an agent is reported when its state changes, not at every step
			}
			e.eng.Report(k, bad, "test reason", e.clk.Now())
		}
		e.eng.Tick(ctx)
	}
}

func (e *env) noIncident() {
	e.t.Helper()
	if got, err := List(ctx, e.db, Filter{State: "all"}); err != nil || len(got) != 0 {
		e.t.Errorf("incidents: %+v %v", got, err)
	}
}

// TestAnnouncedRestartIsSaidOnce is 21 December 2026 as it should have gone (#472): the node says it
// is shutting down, its guests stop for two minutes while it still answers, it goes away for forty
// seconds, comes back, and the guests and their services start after it. No incident, one message.
func TestAnnouncedRestartIsSaidOnce(t *testing.T) {
	e := restartEnv(t)
	if !e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now()) {
		t.Fatal("no window opened")
	}
	e.eng.Leaving("guest1", agentproto.LeavePoweroff, e.clk.Now().Add(4*time.Second)) // stopped by its node
	guests := []string{"host:guest1", "agent:guest1", "check:1", "host:guest2", "check:2"}
	e.step(2*time.Minute, append([]string{"agent:pve1"}, guests...)...) // the node still answers
	if got := e.eng.State("host:guest1", e.clk.Now()); got != "restarting" {
		t.Errorf("a guest inside the window: %q", got)
	}
	e.step(40*time.Second, append([]string{"host:pve1", "agent:pve1"}, guests...)...)
	if got := e.eng.State("host:pve1", e.clk.Now()); got != "restarting" {
		t.Errorf("the node inside its window: %q", got)
	}
	e.expect()
	e.eng.Returned("pve1", e.clk.Now()) // its agent connects
	e.eng.Report("agent:pve1", false, "", e.clk.Now())
	if len(e.eng.Restarting()) != 1 { // the guest's own window is still open
		t.Errorf("windows: %+v", e.eng.Restarting())
	}
	e.step(20*time.Second, guests...)
	e.eng.Returned("guest1", e.clk.Now())
	e.eng.Report("agent:guest1", false, "", e.clk.Now())
	e.step(40*time.Second, "check:1", "check:2") // the guests answer, their services are starting
	e.step(10 * time.Minute)
	e.expect("host_restarted:pve1+guest1")
	e.noIncident()
}

// TestGuestThatDoesNotReturnAfterAnAnnouncedRestart: the return time counts from the node's return.
func TestGuestThatDoesNotReturnAfterAnAnnouncedRestart(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.step(2*time.Minute, "agent:pve1", "host:guest2", "check:2")
	e.eng.Returned("pve1", e.clk.Now())
	e.eng.Report("agent:pve1", false, "", e.clk.Now())
	e.step(ReturnTime-10*time.Second, "host:guest2", "check:2")
	e.expect("host_restarted:pve1")
	e.step(20*time.Second, "host:guest2", "check:2")
	e.expect("host_restarted:pve1", "opened:guest2")
	if open := e.eng.Open(); len(open) != 1 || open[0].ImpactedCount != 1 {
		t.Errorf("open: %+v", open)
	}
}

// TestNodeThatNeverComesBack: the window's time ends it, and one incident lists what it held, with
// the start it really had.
func TestNodeThatNeverComesBack(t *testing.T) {
	e := restartEnv(t)
	start := e.clk.Now()
	e.eng.Leaving("pve1", agentproto.LeaveReboot, start)
	e.step(LeaveMax-10*time.Second, restartKeys...)
	e.expect()
	e.step(20*time.Second, restartKeys...)
	e.expect("opened:pve1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:pve1" || open[0].ImpactedCount != 6 {
		t.Fatalf("open: %+v", open)
	}
	if open[0].OpenedAt.Sub(start) > time.Minute {
		t.Errorf("opened at %v, the failure began at %v", open[0].OpenedAt, start)
	}
	if len(e.eng.Restarting()) != 0 {
		t.Errorf("windows: %+v", e.eng.Restarting())
	}
}

// TestPowerOffIsToldSooner: nothing says a machine turned off comes back.
func TestPowerOffIsToldSooner(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("guest2", agentproto.LeavePoweroff, e.clk.Now())
	e.step(LeaveMaxOff-10*time.Second, "host:guest2", "check:2")
	e.expect()
	e.step(20*time.Second, "host:guest2", "check:2")
	e.expect("opened:guest2")
}

// TestAFailureFromBeforeTheNoticeIsNotHeld: what was failing a minute before is not the shutdown's.
func TestAFailureFromBeforeTheNoticeIsNotHeld(t *testing.T) {
	e := restartEnv(t)
	e.step(50*time.Second, "check:2")
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.step(30*time.Second, "check:2", "agent:pve1")
	e.expect("opened:guest2/svc2")
}

// TestAHostCannotKeepItselfQuiet: thirty minutes of window in a day, no more (FR-017).
func TestAHostCannotKeepItselfQuiet(t *testing.T) {
	e := restartEnv(t)
	for i := 0; i < 3; i++ {
		if !e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now()) {
			t.Fatalf("window %d did not open", i+1)
		}
		e.clk.Advance(LeaveMax)
		e.eng.Tick(ctx)
	}
	if e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now()) {
		t.Error("a fourth window opened past the budget")
	}
	e.step(90*time.Second, "host:guest2", "check:2")
	e.expect("opened:guest2")
	e.clk.Advance(24 * time.Hour)
	if !e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now()) {
		t.Error("a day later the budget is back")
	}
}

// TestTheWindowEndsWhenTheHostAnswersAgain: a host back with a dead agent is not restarting; its
// agent has the return time and then is an incident of its own. A connection right after the notice
// is not a return.
func TestTheWindowEndsWhenTheHostAnswersAgain(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("guest1", agentproto.LeaveReboot, e.clk.Now())
	e.eng.Returned("guest1", e.clk.Now().Add(2*time.Second))
	if len(e.eng.Restarting()) != 1 {
		t.Fatal("a connection two seconds after the notice ended the window")
	}
	e.step(40*time.Second, "host:guest1", "agent:guest1", "check:1")
	e.step(10*time.Second, "agent:guest1") // the host answers; its agent does not come back
	if len(e.eng.Restarting()) != 0 {
		t.Fatalf("windows: %+v", e.eng.Restarting())
	}
	e.step(ReturnTime-20*time.Second, "agent:guest1")
	e.expect("host_restarted:guest1")
	e.step(30*time.Second, "agent:guest1")
	e.expect("host_restarted:guest1", "opened:guest1")
}

// TestWhatFailsAfterAQuickRestartHasTheReturnTime: the agent is back in twenty seconds; a service
// probed for the first time after that is still starting.
func TestWhatFailsAfterAQuickRestartHasTheReturnTime(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("guest1", agentproto.LeaveReboot, e.clk.Now())
	e.step(20 * time.Second)
	back := e.clk.Now()
	e.eng.Returned("guest1", back)
	e.step(30 * time.Second)
	e.step(100*time.Second, "check:1") // past its minute of confirmation, inside the return time
	e.expect("host_restarted:guest1")
	e.step(time.Minute, "check:1")
	e.expect("host_restarted:guest1", "opened:guest1/svc1")
	if got := e.eng.Open()[0].OpenedAt.Sub(back); got < ReturnTime || got > ReturnTime+20*time.Second {
		t.Errorf("opened %v after the return", got)
	}
}

// TestUnrelatedRestartsAreSaidApart: two machines that depend on nothing of each other.
func TestUnrelatedRestartsAreSaidApart(t *testing.T) {
	e := newEnv(t, owned(host("web1"), host("db1"))...)
	e.report(false, "host:web1", "host:db1")
	for _, h := range []string{"web1", "db1"} {
		e.eng.Leaving(h, agentproto.LeaveReboot, e.clk.Now())
	}
	e.clk.Advance(time.Minute)
	for _, h := range []string{"web1", "db1"} {
		e.eng.Returned(h, e.clk.Now())
	}
	e.clk.Advance(restartSaidAfter)
	e.eng.Tick(ctx)
	e.expect("host_restarted:db1", "host_restarted:web1")
}

// TestNoRestartMessageWhileSettling: after Epiak's own outage the summary says it (spec 101).
func TestNoRestartMessageWhileSettling(t *testing.T) {
	e := restartEnv(t)
	e.eng.Settle(e.clk.Now(), false)
	e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now())
	e.clk.Advance(time.Minute)
	e.eng.Returned("guest2", e.clk.Now())
	e.clk.Advance(restartSaidAfter)
	e.eng.Tick(ctx)
	for _, k := range e.sent.kinds() {
		if strings.HasPrefix(k, EventHostRestarted) {
			t.Errorf("said while settling: %v", e.sent.kinds())
		}
	}
}

func TestLeavingAnUnknownHostOpensNothing(t *testing.T) {
	e := restartEnv(t)
	if e.eng.Leaving("nobody", agentproto.LeaveReboot, e.clk.Now()) {
		t.Error("a window for a host the engine does not know")
	}
	if e.eng.Leaving("pve1", "sideways", e.clk.Now()); len(e.eng.Restarting()) != 1 || e.eng.Restarting()[0].Kind != agentproto.LeaveUnknown {
		t.Errorf("an unknown kind: %+v", e.eng.Restarting())
	}
	if got := e.eng.Restarting()[0]; got.Until.Sub(got.Since) != LeaveMaxOff {
		t.Errorf("an unknown kind holds %v", got.Until.Sub(got.Since))
	}
}

// TestTheNodesWindowHoldsWhatTheGuestsOwnDoesNot: a guest stopped by its node opens a window of its
// own, later. A failure the node's notice explains is held, though it began before the guest's.
func TestTheNodesWindowHoldsWhatTheGuestsOwnDoesNot(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.step(40*time.Second, "check:1") // the guest's service stops first
	e.eng.Leaving("guest1", agentproto.LeavePoweroff, e.clk.Now())
	e.step(2*time.Minute, "check:1", "host:guest1")
	e.expect()
	e.noIncident()
}

// TestAnOlderFailurePassingInsideAWindowIsAnyDays: what was failing before the notice is not the
// shutdown's. Its passing is a micro-outage as on any day, and for the host's own check it is not
// the host's return: the window stays, and no restart is said.
func TestAnOlderFailurePassingInsideAWindowIsAnyDays(t *testing.T) {
	e := restartEnv(t)
	e.step(50*time.Second, "host:guest2")
	e.eng.Leaving("guest2", agentproto.LeaveReboot, e.clk.Now())
	e.step(10 * time.Second) // the older failure passes: not a return
	if len(e.eng.Restarting()) != 1 {
		t.Fatalf("the passing of an older failure ended the window: %+v", e.eng.Restarting())
	}
	e.step(40*time.Second, "host:guest2", "check:2") // the machine goes away now
	e.step(time.Minute)
	e.expect("host_restarted:guest2")
	e.noIncident()
}

// TestAHostRenamedInsideItsWindowFreesWhatItHeld: the nodes keep the old name until they are read
// again; what the window held is released at the return all the same.
func TestAHostRenamedInsideItsWindowFreesWhatItHeld(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.step(90*time.Second, "host:guest2", "check:2")
	e.eng.HostRenamed(ctx, "pve1", "pve9")
	e.eng.Returned("pve9", e.clk.Now())
	e.step(ReturnTime+20*time.Second, "host:guest2", "check:2")
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != "host:guest2" {
		t.Errorf("the guest that did not come back: %+v", open)
	}
}

// TestGuestsOfASlowNodeAreNamed (#479): a guest stopped by its node says it is powering off, so its
// own window is three minutes; the node takes four. The guest's window waits for the node's, and
// the guest is named in the one message when its agent is back.
func TestGuestsOfASlowNodeAreNamed(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.eng.Leaving("guest1", agentproto.LeavePoweroff, e.clk.Now().Add(4*time.Second))
	guests := []string{"host:guest1", "agent:guest1", "check:1", "host:guest2", "check:2"}
	e.step(2*time.Minute, append([]string{"agent:pve1"}, guests...)...)
	e.step(2*time.Minute, append([]string{"host:pve1", "agent:pve1"}, guests...)...) // past the guest's three minutes
	if len(e.eng.Restarting()) != 2 {
		t.Fatalf("the guest's window ended before its node came back: %+v", e.eng.Restarting())
	}
	e.eng.Returned("pve1", e.clk.Now())
	e.eng.Report("agent:pve1", false, "", e.clk.Now())
	e.step(30*time.Second, guests...)
	e.eng.Returned("guest1", e.clk.Now())
	e.eng.Report("agent:guest1", false, "", e.clk.Now())
	e.step(10 * time.Minute)
	e.expect("host_restarted:pve1+guest1")
	e.noIncident()
	// The guest pays, of its budget, no more than its own three minutes.
	if used := e.eng.leave.spent("guest1", e.clk.Now()); used > LeaveMaxOff {
		t.Errorf("the guest's budget was charged %v", used)
	}
}

// TestAGuestThatDoesNotFollowItsNodeBack: named or not, it has the return time from the node's
// return; then its window ends and it is an incident.
func TestAGuestThatDoesNotFollowItsNodeBack(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.eng.Leaving("guest1", agentproto.LeavePoweroff, e.clk.Now().Add(4*time.Second))
	guest := []string{"host:guest1", "agent:guest1", "check:1"}
	e.step(4*time.Minute, append([]string{"agent:pve1"}, guest...)...)
	e.eng.Returned("pve1", e.clk.Now())
	e.eng.Report("agent:pve1", false, "", e.clk.Now())
	e.step(ReturnTime-10*time.Second, guest...)
	e.noIncident()
	e.step(time.Minute, guest...)
	e.expect("host_restarted:pve1", "opened:guest1")
	if len(e.eng.Restarting()) != 0 {
		t.Errorf("windows: %+v", e.eng.Restarting())
	}
}

// TestGuestWindowsEndWithANodeThatNeverReturns: one incident, the node's, with everything listed.
func TestGuestWindowsEndWithANodeThatNeverReturns(t *testing.T) {
	e := restartEnv(t)
	e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now())
	e.eng.Leaving("guest1", agentproto.LeavePoweroff, e.clk.Now().Add(4*time.Second))
	e.step(LeaveMax-10*time.Second, restartKeys...)
	e.expect()
	e.step(20*time.Second, restartKeys...)
	e.expect("opened:pve1")
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:pve1" || open[0].ImpactedCount != 6 {
		t.Fatalf("open: %+v", open)
	}
	if len(e.eng.Restarting()) != 0 {
		t.Errorf("windows: %+v", e.eng.Restarting())
	}
}

// #643: a container rebooted in 8 s: its agent's connection comes too soon after the notice to be a
// return, and its ping never saw the gap. Its next heartbeat ends the window, and the restart is said
// (FR-017: no window ends in silence).
func TestAQuickReturnIsSaidAtTheNextHeartbeat(t *testing.T) {
	e := restartEnv(t)
	start := e.clk.Now()
	e.eng.Leaving("guest1", agentproto.LeaveReboot, start)
	e.eng.Returned("guest1", start.Add(8*time.Second)) // the stream connects again
	e.eng.Returned("guest1", start.Add(8*time.Second)) // and the first heartbeat, as soon
	e.step(20 * time.Second)
	if len(e.eng.Restarting()) != 1 {
		t.Fatalf("windows: %+v", e.eng.Restarting())
	}
	e.eng.Returned("guest1", e.clk.Now()) // the next heartbeat
	if len(e.eng.Restarting()) != 0 {
		t.Fatalf("windows after the heartbeat: %+v", e.eng.Restarting())
	}
	e.step(time.Minute)
	e.expect("host_restarted:guest1")
	e.noIncident()
}
