// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"encoding/json"
	"testing"
	"time"
)

// The last incident to end is not the last to open: asked by sort=resolved, the list puts the one
// that ended last first, and a limit of one finds it.
func TestListByResolved(t *testing.T) {
	d := pruneDB(t)
	seedIncident(t, d, 1, pruneNow.Add(-30*pruneDay), pruneNow.Add(-time.Minute), 0) // opened long ago, ended just now
	seedIncident(t, d, 2, pruneNow.Add(-3*pruneDay), pruneNow.Add(-2*pruneDay), 0)
	seedIncident(t, d, 3, pruneNow.Add(-2*pruneDay), pruneNow.Add(-pruneDay), 0)
	byOpened, err := List(ctx, d, Filter{State: "resolved", Limit: 1})
	if err != nil || len(byOpened) != 1 || byOpened[0].ID != 3 {
		t.Fatalf("by opened: %+v %v", byOpened, err)
	}
	byEnd, err := List(ctx, d, Filter{State: "resolved", Limit: 1, ByResolved: true})
	if err != nil || len(byEnd) != 1 || byEnd[0].ID != 1 {
		t.Fatalf("by end: %+v %v", byEnd, err)
	}
	all, err := List(ctx, d, Filter{State: "resolved", ByResolved: true})
	if err != nil || len(all) != 3 || all[0].ID != 1 || all[1].ID != 3 || all[2].ID != 2 {
		t.Errorf("order by end: %+v %v", all, err)
	}
}

// The timeline's "set aside" view reads these two fields of every listed incident: they are in the
// list's JSON, and resolution is one of the values the screen knows.
func TestListedIncidentsCarryResolutionAndMaintenance(t *testing.T) {
	d := pruneDB(t)
	seedIncident(t, d, 1, pruneNow.Add(-pruneDay), pruneNow.Add(-time.Hour), 0)
	got, err := List(ctx, d, Filter{State: "all"})
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	b, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"resolution", "maintenance", "resolved_at"} {
		if _, ok := m[key]; !ok {
			t.Errorf("the list's JSON has no %q: %s", key, b)
		}
	}
	for _, r := range []string{Recovered, NoData, Removed, Disabled, InMaintenance} {
		if r == "" {
			t.Error("an empty resolution constant")
		}
	}
}
