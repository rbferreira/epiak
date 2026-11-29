// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"
	"time"

	tsstore "github.com/rbferreira/epiak/internal/store"
)

// The linux package's container_exited rule, on the real query engine: a container that stopped by
// itself is in breach; once it runs again it is 0 at once, though its last exit code stays readable
// for the five-minute look-back (review of spec 081, finding 4).
func TestContainerExitedRecoversWhenTheContainerRuns(t *testing.T) {
	e := newEnv(t, newPassword)
	var expr string
	for _, th := range e.api.Packages.Get("linux").Thresholds {
		if th.Name == "container_exited" {
			expr = th.Expr
		}
	}
	if expr == "" {
		t.Fatal("no container_exited rule in the linux package")
	}
	write := func(at time.Time, series map[string]float64) {
		t.Helper()
		app := e.series.Appender(t.Context())
		for name, v := range series {
			l := tsstore.Labels("__name__", name, "job", "node", "instance", "web1", "host", "web1", "container", "api")
			if _, err := app.Append(0, l, at.UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	value := func() (float64, bool) {
		t.Helper()
		got, err := e.api.Query.Vector(t.Context(), expr, e.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			return 0, false
		}
		return got[0].Value, true
	}
	write(e.clock.Now().Add(-30*time.Second), map[string]float64{"epiak_container_running": 0,
		"epiak_container_last_exit_code": 137, "epiak_container_exit_requested": 0})
	if v, ok := value(); !ok || v != 137 {
		t.Fatalf("stopped by itself: %v %v, want 137", v, ok)
	}
	e.clock.Advance(time.Minute)
	write(e.clock.Now().Add(-10*time.Second), map[string]float64{"epiak_container_running": 1})
	if v, ok := value(); !ok || v != 0 {
		t.Errorf("running again: %v %v, want 0", v, ok)
	}
	// Stopped on purpose: not a breach.
	e.clock.Advance(time.Minute)
	write(e.clock.Now().Add(-10*time.Second), map[string]float64{"epiak_container_running": 0,
		"epiak_container_last_exit_code": 137, "epiak_container_exit_requested": 1})
	if v, ok := value(); ok && v != 0 {
		t.Errorf("stopped on purpose: %v, want 0", v)
	}
}
