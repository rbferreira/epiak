// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"testing"
	"time"
)

func TestWindowRuns(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	ptr := func(s string) *time.Time { v := at(s); return &v }
	utc := time.UTC
	weekly := Window{Kind: MaintWeekly, Weekdays: []string{"sun"}, LocalStart: "02:00", DurationS: 7200}
	tests := []struct {
		name     string
		w        Window
		from, to string
		want     []string // starts
	}{
		{"once inside", Window{Kind: MaintOnce, StartsAt: ptr("2026-11-10T10:00:00Z"), EndsAt: ptr("2026-11-10T11:00:00Z")}, "2026-11-10T00:00:00Z", "2026-11-11T00:00:00Z", []string{"2026-11-10T10:00:00Z"}},
		{"once before", Window{Kind: MaintOnce, StartsAt: ptr("2026-11-01T10:00:00Z"), EndsAt: ptr("2026-11-01T11:00:00Z")}, "2026-11-10T00:00:00Z", "2026-11-11T00:00:00Z", nil},
		{"once after", Window{Kind: MaintOnce, StartsAt: ptr("2026-11-20T10:00:00Z"), EndsAt: ptr("2026-11-20T11:00:00Z")}, "2026-11-10T00:00:00Z", "2026-11-11T00:00:00Z", nil},
		{"switch still on", Window{Kind: MaintSwitch, StartsAt: ptr("2026-11-09T10:00:00Z")}, "2026-11-10T00:00:00Z", "2026-11-11T00:00:00Z", []string{"2026-11-09T10:00:00Z"}},
		{"weekly, two Sundays", weekly, "2026-11-01T00:00:00Z", "2026-11-16T00:00:00Z", []string{"2026-11-01T02:00:00Z", "2026-11-08T02:00:00Z", "2026-11-15T02:00:00Z"}},
		{"weekly, range starts inside a run", weekly, "2026-11-08T03:00:00Z", "2026-11-09T00:00:00Z", []string{"2026-11-08T02:00:00Z"}},
		{"weekly, range starts after a run", weekly, "2026-11-08T04:00:00Z", "2026-11-09T00:00:00Z", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.w.Runs(at(tc.from), at(tc.to), utc)
			if len(got) != len(tc.want) {
				t.Fatalf("%d runs, want %d: %+v", len(got), len(tc.want), got)
			}
			for i, r := range got {
				if !r.StartsAt.Equal(at(tc.want[i])) {
					t.Errorf("run %d starts %v, want %s", i, r.StartsAt, tc.want[i])
				}
			}
		})
	}
}
