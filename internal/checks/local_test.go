// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package checks

import (
	"context"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
)

// TestLocalChecksAreRecordedNotRun: the scheduler starts no loop for a local check, and its
// agent's results reach the engine, the status and the same series as the server's checks.
func TestLocalChecksAreRecordedNotRun(t *testing.T) {
	local := inventory.Resolved{Check: inventory.Check{ID: 7, Host: "web1", Name: "mail-queue", Type: inventory.TypeLocal,
		IntervalS: 60, TimeoutS: 20, Enabled: true, Params: inventory.Params{Run: "count"}}}
	e := newEnv(t, local)
	e.sched.mu.Lock()
	loops := len(e.sched.loops)
	e.sched.mu.Unlock()
	if loops != 0 {
		t.Fatalf("%d loops for a local check", loops)
	}
	v := 17.0
	at := e.clk.Now()
	e.sched.Record(context.Background(), local.Check, false, "queue too long", 12*time.Millisecond, &v, at)
	if got := e.rep.of("check:7"); len(got) != 1 || !got[0].failing || !got[0].at.Equal(at) {
		t.Errorf("reports %+v", got)
	}
	if st := e.sched.Status(7); st.State != "down" || st.LastError != "queue too long" {
		t.Errorf("status %+v", st)
	}
	up := e.sink.find(MetricUp)
	if len(up) != 1 || up[0].v != 0 || up[0].l.Get("type") != "local" || up[0].l.Get("host") != "web1" {
		t.Errorf("up %+v", up)
	}
	if secs := e.sink.find(MetricSeconds); len(secs) != 1 || secs[0].v != 60 || secs[0].l.Get("state") != "down" {
		t.Errorf("seconds %+v", secs)
	}
	val := e.sink.find(MetricLocalValue)
	if len(val) != 1 || val[0].v != 17 || val[0].l.Get("check") != "mail-queue" || val[0].l.Get("host") != "web1" {
		t.Errorf("value %+v", val)
	}
	// Once the check is gone, so is its status.
	e.sched.source = &fakeSource{}
	if err := e.sched.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := e.sched.Status(7); st.State != "unknown" {
		t.Errorf("status after removal %+v", st)
	}
}
