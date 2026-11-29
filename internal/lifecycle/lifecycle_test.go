// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"testing"
	"time"
)

func TestCleanAndUncleanStops(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 10, 17, 20, 0, 0, 0, time.UTC)
	steps := []struct {
		start, alive, stop time.Time // stop zero: this run "crashes"
		want               Previous
	}{
		{start: t0, stop: t0.Add(time.Hour), want: Previous{Clean: true}}, // first start ever
		{start: t0.Add(time.Hour + 9*time.Second), alive: t0.Add(2 * time.Hour), // a quick restart; then a crash
			want: Previous{Clean: true, Since: t0.Add(time.Hour)}},
		{start: t0.Add(3 * time.Hour), stop: t0.Add(4 * time.Hour), // sees the crash, last alive at 2 h
			want: Previous{Clean: false, Since: t0.Add(2 * time.Hour)}},
		{start: t0.Add(5 * time.Hour), stop: t0.Add(6 * time.Hour), want: Previous{Clean: true, Since: t0.Add(4 * time.Hour)}},
	}
	for i, s := range steps {
		prev, err := Start(dir, s.start)
		if err != nil {
			t.Fatal(err)
		}
		if prev.Clean != s.want.Clean || !prev.Since.Equal(s.want.Since) {
			t.Fatalf("start %d: %+v, want %+v", i, prev, s.want)
		}
		if !s.alive.IsZero() {
			if err := Alive(dir, s.alive); err != nil {
				t.Fatal(err)
			}
		}
		if !s.stop.IsZero() {
			if err := Stop(dir, s.stop); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := Stop(dir, t0); err != nil {
		t.Fatalf("stop without a marker: %v", err)
	}
}
