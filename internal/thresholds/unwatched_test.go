// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

// Spec 118, SC-001 and SC-002: a service left out of monitoring raises nothing and leaves the other
// services of its host as they were; leaving one out closes its incident at the next evaluation,
// nothing opens while it stays failed, and bringing it back opens one after the limit's time.
func TestAServiceLeftOutRaisesNothing(t *testing.T) {
	ev, q, eng, clk, chrony := failedService(t, Absence{})
	if err := ev.Store.Define(ctx, Definition{Package: "linux", Name: "task_failed", Expr: "tasks", Op: ">", Value: 0,
		ForS: 60, Severity: inventory.Info}); err != nil {
		t.Fatal(err)
	}
	off := map[string]map[string]bool{"web1": {"backup.service": true}}
	ev.Unwatched = func(context.Context) map[string]map[string]bool { return off }
	backup := map[string]string{"host": "web1", "unit": "backup.service"}
	q.set("failed", query.Sample{Labels: chrony, Value: 1}, query.Sample{Labels: backup, Value: 1})
	q.set("tasks", query.Sample{Labels: backup, Value: 1})
	step(ev, clk, 3*time.Minute)
	chronyKey := Key(3, chrony)
	if failingReports(eng, Key(3, backup)) != 0 || failingReports(eng, Key(4, backup)) != 0 || eng.state(chronyKey) != "failing" {
		t.Fatalf("one of two failed services left out: %v", eng.reports)
	}

	off["web1"]["chronyd.service"] = true
	step(ev, clk, 30*time.Second)
	if eng.forgot[chronyKey] != incident.Removed {
		t.Fatalf("left out, its incident: %q", eng.forgot[chronyKey])
	}
	before := failingReports(eng, chronyKey)
	step(ev, clk, 3*time.Minute)
	if failingReports(eng, chronyKey) != before {
		t.Errorf("reported again while left out: %v", eng.reports)
	}

	delete(off["web1"], "chronyd.service")
	step(ev, clk, 30*time.Second)
	if failingReports(eng, chronyKey) != before {
		t.Errorf("failing at once after it came back, before the limit's time")
	}
	step(ev, clk, 90*time.Second)
	if eng.state(chronyKey) != "failing" {
		t.Errorf("back and still failed, after the limit's time: %q", eng.state(chronyKey))
	}
}
