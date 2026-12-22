// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/query"
)

// TestReportSaysTimeNotMeasured (spec 111, User Story 5): the time Epiak itself was away in the
// period is said once beside the availability, so "all hosts at 100%" never stands over it alone.
func TestReportSaysTimeNotMeasured(t *testing.T) {
	e := newEnv(t)
	e.week(t)
	for _, a := range []absence.Absence{
		{Start: utc("2026-11-16 07:00"), End: utc("2026-11-16 08:30"), How: absence.Clean}, // half in the period
		{Start: utc("2026-11-18 00:00"), End: utc("2026-11-18 02:00"), How: absence.Unclean},
	} {
		if err := absence.Record(ctx, e.db, a); err != nil {
			t.Fatal(err)
		}
	}
	allUp := fakeQuery{answers: map[string][]query.Sample{"sum_over_time": {sample(3600, "host", "web", "check", "ping", "state", "up", "maintenance", "false")}}}
	svc, _ := newService(t, e, allUp)
	c, err := svc.Builder.Build(ctx, KindReport, Default(), utc("2026-11-16 08:00"), utc("2026-11-23 08:00"), utc("2026-11-23 08:00"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if c.Report.AwayS != 2.5*3600 {
		t.Fatalf("away: %v", c.Report.AwayS)
	}
	en := svc.Writer.Text(c, "en", 0, "", time.UTC)
	if !strings.Contains(en, "100% on all hosts (1).\nEpiak was away for") || !strings.Contains(en, "that time is not measured.") {
		t.Errorf("en:\n%s", en)
	}
	if pt := svc.Writer.Text(c, "pt-BR", 0, "", time.UTC); !strings.Contains(pt, "O Epiak ficou fora por") {
		t.Errorf("pt-BR:\n%s", pt)
	}
	if md := Markdown(c, time.UTC); !strings.Contains(md, "Epiak itself was not running for") {
		t.Errorf("markdown:\n%s", md)
	}
	// A period with no absence says nothing of it.
	c, _ = svc.Builder.Build(ctx, KindReport, Default(), utc("2026-11-19 08:00"), utc("2026-11-23 08:00"), utc("2026-11-23 08:00"), time.UTC)
	if c.Report.AwayS != 0 || strings.Contains(svc.Writer.Text(c, "en", 0, "", time.UTC), "Epiak was away") {
		t.Errorf("a period without absences: %v", c.Report.AwayS)
	}
}

// TestReportCountsTheOwnHostsUncleanAbsenceAsDown: the machine Epiak runs on was off for 3 hours,
// and the report says so as the availability screen does (spec 111, User Story 3).
func TestReportCountsTheOwnHostsUncleanAbsenceAsDown(t *testing.T) {
	e := newEnv(t)
	if err := absence.Record(ctx, e.db, absence.Absence{Start: utc("2026-11-18 00:00"), End: utc("2026-11-18 03:00"), How: absence.Unclean}); err != nil {
		t.Fatal(err)
	}
	allUp := fakeQuery{answers: map[string][]query.Sample{"sum_over_time": {sample(3600, "host", "web", "check", "ping", "state", "up", "maintenance", "false")}}}
	svc, _ := newService(t, e, allUp)
	svc.Builder.OwnHost = func(context.Context) (string, error) { return "web", nil }
	c, err := svc.Builder.Build(ctx, KindReport, Default(), utc("2026-11-16 08:00"), utc("2026-11-23 08:00"), utc("2026-11-23 08:00"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Report.Availability) != 1 || c.Report.Availability[0].Host != "web" || c.Report.Availability[0].Percent >= 100 {
		t.Errorf("the own host was off for 3 h: %+v", c.Report.Availability)
	}
}
