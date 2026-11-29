// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/insights"
)

// Insights counts an incident as silenced by maintenance when it was never notified and is not
// Info (spec 008, research R3). This pins that reading to how the engine announces.
func TestInsightsReadsMaintenanceSilence(t *testing.T) {
	e := newEnv(t, host("pve1"))
	keys := []string{"host:pve1"}
	start := e.clk.Now()
	e.maint.set("host:pve1", true)
	// Down and back inside the window: recorded, never notified.
	e.advance(2*time.Minute, 10*time.Second, true, keys...)
	e.advance(time.Minute, 10*time.Second, false, keys...)
	// Down again, still down when the window ends: notified then, so not silenced.
	e.advance(2*time.Minute, 10*time.Second, true, keys...)
	e.maint.set("host:pve1", false)
	e.advance(10*time.Second, 10*time.Second, true, keys...)
	e.advance(time.Minute, 10*time.Second, false, keys...)
	e.expect("opened:pve1", "resolved:pve1")

	rep, err := insights.Compute(ctx, e.db, insights.Params{From: start, To: e.clk.Now().Add(time.Second),
		Now: e.clk.Now(), Loc: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	// Since spec 032 nothing opens inside the window: the one that outlasted it is the only incident.
	if v := rep.Overview.Opened.Value; v == nil || *v != 1 {
		t.Fatalf("opened = %v, want 1", v)
	}
	if v := rep.Overview.Noise.MaintenanceSilenced.Value; v == nil || *v != 0 {
		t.Errorf("silenced by maintenance = %v, want 0", v)
	}
}
