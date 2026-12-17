// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notebook

import (
	"testing"
	"time"
)

// The clock reads the nights of the schedule, newest first and without those studied now, and
// writes down one that did not run.
func TestRecentAndMiss(t *testing.T) {
	f := newFixture(t)
	due := time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)
	if _, err := f.s.Night(ctx, Night{Kind: "night", DueAt: due, StartedAt: due}, nil, Material{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Night(ctx, Night{Kind: "now"}, nil, Material{}); err != nil {
		t.Fatal(err)
	}
	id, err := f.s.Miss(ctx, "general", due.Add(24*time.Hour), "late")
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.Recent(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != id || got[0].State != Missed || got[0].Why != "late" || got[0].Kind != "general" ||
		!got[0].DueAt.Equal(due.Add(24*time.Hour)) || !got[0].EndedAt.Equal(f.clk.Now()) || got[1].State != Done || !got[1].DueAt.Equal(due) {
		t.Errorf("recent: %+v", got)
	}
}
