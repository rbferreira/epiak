// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/study"
)

// The learning mode goes in the file once it differs from a new installation's; a file turns it off
// and never on (ADR-0024).
func TestLearningNeverTurnsOnFromAFile(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC))
	on := newMonitoringService(t)
	on.Learning = &study.LearningStore{DB: on.DB, Clock: clk}
	if raw, err := on.Export(ctx); err != nil || strings.Contains(string(raw), "agent_learning") {
		t.Fatalf("defaults are not exported: %v", err)
	}
	if _, err := on.Learning.Put(ctx, study.Learning{Enabled: true, Hour: 4, Weekday: 1, MaxTokens: 50_000, Guidance: "Look at the backups.", Version: 1}, "ana"); err != nil {
		t.Fatal(err)
	}
	raw, err := on.Export(ctx)
	if err != nil || !strings.Contains(string(raw), "weekday: monday") || !strings.Contains(string(raw), "enabled: true") {
		t.Fatalf("export: %v\n%s", err, raw)
	}
	if d, err := on.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}
	apply := func(s *Service, raw string, remove bool) study.Learning {
		t.Helper()
		d, err := s.Preview(ctx, []byte(raw), remove)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Apply(ctx, []byte(raw), remove, d.Hash); err != nil {
			t.Fatal(err)
		}
		l, err := s.Learning.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}

	fresh := newMonitoringService(t)
	fresh.Learning = &study.LearningStore{DB: fresh.DB, Clock: clk}
	if l := apply(fresh, string(raw), false); l.Enabled || l.Hour != 4 || l.Weekday != 1 || l.MaxTokens != 50_000 || l.Guidance != "Look at the backups." {
		t.Errorf("another installation: %+v", l)
	}
	before, section, _ := strings.Cut(string(raw), "agent_learning:")
	if l := apply(on, before+"agent_learning:"+strings.Replace(section, "enabled: true", "enabled: false", 1), false); l.Enabled {
		t.Errorf("turned off by the file: %+v", l)
	}
	bare := before
	if l := apply(fresh, bare, false); l.Hour != 4 {
		t.Errorf("left out, it stays: %+v", l)
	}
	if l := apply(fresh, bare, true); l.Hour != 3 || l.Guidance != "" {
		t.Errorf("left out of a whole file: %+v", l)
	}
}
