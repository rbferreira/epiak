// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// The temperature chart and thresholds are evaluated over real series (spec 013): chips named by
// their own name, a sensor reading 0 or 255 ignored, a host with no sensors left out.
func TestTemperatureQueriesIgnoreBogusReadings(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Now().Truncate(time.Minute)
	app := s.Appender(ctx)
	add := func(name string, v float64, kv ...string) {
		t.Helper()
		l := labels.FromStrings(append([]string{"__name__", name}, kv...)...)
		if _, err := app.Append(0, l, now.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	sensor := func(host, chip, name, sensor string, v float64) {
		add("node_hwmon_temp_celsius", v, "host", host, "chip", chip, "sensor", sensor)
		add("node_hwmon_chip_names", 1, "host", host, "chip", chip, "chip_name", name)
	}
	sensor("hot", "platform_coretemp_0", "coretemp", "temp1", 91)
	sensor("hot", "platform_coretemp_0", "coretemp", "temp2", 70)
	sensor("hot", "nvme_nvme0", "nvme", "temp1", 40)
	// A chip with no sensor behind it reads 0, and garbage reads 255.
	sensor("hot", "wmi_bus_x", "dell_smm", "temp3", 0)
	sensor("hot", "wmi_bus_y", "dell_smm", "temp4", 255)
	sensor("bogus", "wmi_bus_x", "dell_smm", "temp3", 0)
	sensor("bogus", "wmi_bus_y", "dell_smm", "temp4", 200)
	sensor("cool", "platform_coretemp_0", "coretemp", "temp1", 50)
	add("node_load1", 1, "host", "nosensors")
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)

	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get(Linux)
	vector := func(expr string) map[string]float64 {
		t.Helper()
		got, err := e.Vector(ctx, expr, now)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		out := map[string]float64{}
		for _, sm := range got {
			out[sm.Labels["host"]+"/"+sm.Labels["chip_name"]] = sm.Value
		}
		return out
	}

	for _, name := range []string{"temperature_high", "temperature_critical"} {
		var th *Threshold
		for i := range p.Thresholds {
			if p.Thresholds[i].Name == name {
				th = &p.Thresholds[i]
			}
		}
		if th == nil {
			t.Fatalf("no threshold %s", name)
		}
		got := vector(th.Expr)
		if len(got) != 2 || got["hot/"] != 91 || got["cool/"] != 50 {
			t.Errorf("%s: %v (one value per host, bogus and sensorless hosts absent)", name, got)
		}
		if th.Op != ">" || th.Unit != "°C" {
			t.Errorf("%s: %s %s", name, th.Op, th.Unit)
		}
	}
	defaults := map[string][3]any{"temperature_high": {85.0, int64(300), "high"}, "temperature_critical": {95.0, int64(60), "critical"}}
	for _, th := range p.Thresholds {
		if d, ok := defaults[th.Name]; ok && (th.Value != d[0] || th.ForS != d[1] || th.Severity != d[2]) {
			t.Errorf("%s defaults: %v %v %v", th.Name, th.Value, th.ForS, th.Severity)
		}
	}

	var chart *Chart
	for i := range p.Charts {
		if p.Charts[i].ID == "temperature" {
			chart = &p.Charts[i]
		}
	}
	if chart == nil || chart.Unit != "celsius" {
		t.Fatalf("chart: %+v", chart)
	}
	got := vector(strings.ReplaceAll(chart.Series[0].Expr, "$host", "hot"))
	if len(got) != 2 || got["/coretemp"] != 91 || got["/nvme"] != 40 {
		t.Errorf("chart for a hot host: %v", got)
	}
	if got := vector(strings.ReplaceAll(chart.Series[0].Expr, "$host", "bogus")); len(got) != 0 {
		t.Errorf("chart for a host with only bogus readings: %v", got)
	}
}
