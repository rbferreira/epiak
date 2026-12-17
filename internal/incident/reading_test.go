// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"
)

// TestAReadingOnItsWaySpeaksFirst (#468): an object read every minute that confirms in a minute has
// its next reading under way when its failure is a minute old. If that reading says it is back,
// nothing opens and nothing is sent.
func TestAReadingOnItsWaySpeaksFirst(t *testing.T) {
	e := newEnv(t, svc(1, "web1"))
	e.report(true, "check:1")
	e.clk.Advance(time.Minute)
	began := e.clk.Now()
	e.clk.Advance(70 * time.Millisecond)
	e.eng.Tick(ctx) // between the start of the reading and its answer
	e.eng.Report("check:1", false, "", began)
	e.eng.Tick(ctx)
	e.expect()
	if got, err := List(ctx, e.db, Filter{State: "all"}); err != nil || len(got) != 0 {
		t.Errorf("incidents: %+v %v", got, err)
	}
}

// TestAFailureNoReadingFollows: an object that stops reporting is still told, one tick later, and an
// answer that began before its incident opened never closes it earlier than that.
func TestAFailureNoReadingFollows(t *testing.T) {
	e := newEnv(t, svc(1, "web1"))
	e.report(true, "check:1")
	e.clk.Advance(time.Minute)
	began := e.clk.Now()
	e.eng.Tick(ctx)
	e.expect()
	e.clk.Advance(readingGrace)
	e.eng.Tick(ctx)
	e.expect("opened:web1/svc1")
	e.clk.Advance(time.Second)
	e.eng.Report("check:1", false, "", began)
	e.expect("opened:web1/svc1", "resolved:web1/svc1")
	got, err := List(ctx, e.db, Filter{State: "all"})
	if err != nil || len(got) != 1 || got[0].ResolvedAt == nil || got[0].ResolvedAt.Before(got[0].OpenedAt) {
		t.Errorf("incidents: %+v %v", got, err)
	}
}
