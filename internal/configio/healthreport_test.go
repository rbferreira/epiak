// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/notify"
)

// TestHealthReportRoundTrip (spec 044): the settings are exported only once they differ from the
// defaults, name their channels, import into a fresh installation together with the channel they
// name, and a file without the section puts them back to off.
func TestHealthReportRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	s.HealthReport = &healthreport.Store{DB: s.DB, Clock: clk}

	raw, err := s.Export(ctx)
	if err != nil || strings.Contains(string(raw), "health_report") {
		t.Fatalf("defaults are not exported: %v\n%s", err, raw)
	}
	if _, _, err := s.Channels.Create(ctx, notify.Channel{Name: "ops", Kind: notify.Webhook, URL: "https://hooks.example.com/x", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.HealthReport.Get(ctx)
	cur.Report = healthreport.ReportSettings{Enabled: true, Period: healthreport.Monthly, Time: "06:30", Weekday: 1, MonthDay: 5, Channel: "ops",
		ExcludeHosts: []string{"lab"}, ExcludeLabels: []string{"env=test"}, IncludeCheckup: false}
	cur.Checkup = healthreport.CheckupSettings{Enabled: true, Time: "09:00", Channel: "ops"}
	if _, err := s.HealthReport.Put(ctx, cur, cur.Version); err != nil {
		t.Fatal(err)
	}
	raw, err = s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"health_report:", "period: monthly", "time: \"06:30\"", "month_day: 5", "channel: ops", "- lab", "- env=test", "include_checkup: false", "time: \"09:00\""} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	// Another installation: the file brings the channel the settings name.
	fresh := newMonitoringService(t)
	fresh.HealthReport = &healthreport.Store{DB: fresh.DB, Clock: clk}
	filled := strings.Replace(out, "secret: channels/ops/token", "secret: webhook-secret-sentinel", 1)
	d, err := fresh.Preview(ctx, []byte(filled), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, []byte(filled), false, d.Hash); err != nil {
		t.Fatalf("apply: %v (missing %v)", err, d.MissingSecrets)
	}
	got, _ := fresh.HealthReport.Get(ctx)
	if !got.Report.Enabled || got.Report.Period != healthreport.Monthly || got.Report.MonthDay != 5 || got.Report.Channel != "ops" ||
		got.Checkup.Time != "09:00" || got.Report.IncludeCheckup {
		t.Errorf("imported: %+v", got)
	}

	// A file that leaves the section out removes nothing unless asked; then it is back to off.
	bare := strings.Split(out, "health_report:")[0]
	if d, err := fresh.Preview(ctx, []byte(bare), false); err != nil {
		t.Fatal(err)
	} else {
		for _, c := range d.Changed {
			if c.Kind == "health_report" {
				t.Errorf("changed without removeMissing: %+v", c)
			}
		}
	}
	d, err = fresh.Preview(ctx, []byte(bare), true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range d.Changed {
		found = found || c.Kind == "health_report"
	}
	if !found {
		t.Errorf("removeMissing keeps the settings: %+v", d)
	}

	// A bad value is a validation error.
	bad := strings.Replace(out, "period: monthly", "period: hourly", 1)
	if _, err := fresh.Preview(ctx, []byte(bad), false); err == nil {
		t.Error("an unknown period was accepted")
	}
}
