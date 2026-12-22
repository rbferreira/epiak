// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// #640: an object listed in an incident, or held by it, whose root stops being something it depends
// on (the root removed, or the dependency taken away) is let go when that incident closes: still
// down, it is an incident of its own. Before, it stayed confirmed with no incident, and was never
// alerted again while it stayed down.

// webLimit is a limit of web1, as the evaluator ensures it: quiet, held by an incident above it.
var webLimit = inventory.Node{Key: "threshold:1/abc", Name: "web1 · /var", Parents: []string{"host:web1"}, Host: "web1",
	Quiet: true, Severity: inventory.High, Flapping: true, Reminders: true}

// listedEnv is pve1 down and web1 under it, listed in pve1's incident, with a limit of web1 held by
// it. order is the order the three are reported in at each step.
func listedEnv(t *testing.T, order ...string) *env {
	e := newEnv(t, host("pve1"), host("web1", "pve1"))
	e.eng.Ensure(webLimit)
	e.report(false, "host:pve1", "host:web1", webLimit.Key)
	e.advance(90*time.Second, 10*time.Second, true, order...)
	if open := e.eng.Open(); len(open) != 1 || open[0].Root != "host:pve1" || open[0].ImpactedCount != 1 {
		t.Fatalf("open: %+v", open)
	}
	e.expect("opened:pve1")
	e.sent.reset()
	return e
}

// stillDown checks that web1, down and no longer under pve1, opened its own incident, and that its
// limit is held by it in turn, then opens once web1 is back.
func (e *env) stillDown() {
	e.t.Helper()
	open := e.eng.Open()
	if len(open) != 1 || open[0].Root != "host:web1" {
		e.t.Fatalf("open: %+v", open)
	}
	e.sent.reset()
	e.clk.Advance(10 * time.Second)
	e.report(false, "host:web1")
	e.report(true, webLimit.Key)
	e.eng.Tick(ctx)
	e.advance(ReturnTime+10*time.Second, 10*time.Second, true, webLimit.Key)
	e.expect("resolved:web1", "opened:web1 · /var")
}

func TestListedObjectOfARemovedRootIsAlertedAgain(t *testing.T) {
	e := listedEnv(t, "host:pve1", "host:web1", webLimit.Key)
	e.reload(host("web1")) // pve1 deleted: nothing of web1 depends on it now
	e.advance(20*time.Second, 10*time.Second, true, "host:web1", webLimit.Key)
	e.expect("resolved:pve1", "opened:web1")
	e.stillDown()
}

// The same when web1 failed first and waited for its node.
func TestListedObjectOfARemovedRootIsAlertedAgainChildFirst(t *testing.T) {
	e := listedEnv(t, "host:web1", webLimit.Key, "host:pve1")
	e.reload(host("web1"))
	e.advance(20*time.Second, 10*time.Second, true, webLimit.Key, "host:web1")
	e.expect("resolved:pve1", "opened:web1")
	e.stillDown()
}

// The dependency is taken away while pve1 is still down: web1 stays listed until pve1's incident
// closes, then it is decided on its own, with no return time: pve1 coming back explains nothing of it.
func TestDependencyTakenAwayWhileTheRootIsDown(t *testing.T) {
	e := listedEnv(t, "host:pve1", "host:web1", webLimit.Key)
	e.reload(host("pve1"), host("web1"))
	e.advance(30*time.Second, 10*time.Second, true, "host:pve1", "host:web1", webLimit.Key)
	e.expect()
	e.clk.Advance(10 * time.Second)
	e.report(false, "host:pve1")
	e.report(true, "host:web1", webLimit.Key)
	e.eng.Tick(ctx)
	e.advance(20*time.Second, 10*time.Second, true, "host:web1", webLimit.Key)
	e.expect("resolved:pve1", "opened:web1")
	e.stillDown()
}

// The server restarts with pve1 gone: web1 counts from its first result after the start.
func TestListedObjectOfARootRemovedAcrossARestart(t *testing.T) {
	e := listedEnv(t, "host:pve1", "host:web1", webLimit.Key)
	e.nodes = []inventory.Node{host("web1")}
	e.start()
	e.eng.Ensure(webLimit)
	e.expect("resolved:pve1")
	e.advance(70*time.Second, 10*time.Second, true, "host:web1", webLimit.Key)
	e.expect("resolved:pve1", "opened:web1")
	e.stillDown()
}
