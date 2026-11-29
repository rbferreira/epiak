// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"
	"time"

	tsstore "github.com/rbferreira/epiak/internal/store"
)

// The rollups signal stays up while a window keeps failing, though the runs around it build every
// other window, and it names that window (spec 091).
func TestRollupsFailure(t *testing.T) {
	at := time.Date(2026, 11, 29, 0, 8, 0, 0, time.UTC)
	later := at.Add(10 * time.Minute)
	window := tsstore.FailingWindow{Level: 0, Resolution: "1m", WindowStart: time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC),
		Error: "store: rollup append: out of bounds", Attempts: 1, Since: at, NextTry: at.Add(time.Hour)}
	for _, c := range []struct {
		name    string
		rs      tsstore.RollupStatus
		failing bool
		reason  string
	}{
		{"never ran", tsstore.RollupStatus{}, false, ""},
		{"healthy", tsstore.RollupStatus{LastRun: &later, LastSuccess: &later}, false, ""},
		{"run failed", tsstore.RollupStatus{LastRun: &later, LastSuccess: &at, LastError: "store: retention: closed"}, true,
			"@rollups|store: retention: closed"},
		{"recovered", tsstore.RollupStatus{LastRun: &later, LastSuccess: &later, LastError: ""}, false, ""},
		{"a window fails", tsstore.RollupStatus{LastRun: &later, LastSuccess: &at, LastError: "store: rollup windows failing: 1",
			Failing: []tsstore.FailingWindow{window}}, true,
			"@rollups_window|1m|2026-11-13T00:00:00Z|store: rollup append: out of bounds"},
	} {
		failing, reason := rollupsFailure(c.rs)
		if failing != c.failing || reason != c.reason {
			t.Errorf("%s: %v %q, want %v %q", c.name, failing, reason, c.failing, c.reason)
		}
	}
}
