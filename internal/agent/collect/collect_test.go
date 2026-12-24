// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package collect

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"

	"github.com/rbferreira/epiak/internal/agentproto"
)

type fakeUnits struct {
	units []string
	err   error
}

func (f fakeUnits) FailedUnits(context.Context) ([]string, error) { return f.units, f.err }

// fakeTasks is fakeUnits on a host where a timer starts some of what failed.
type fakeTasks struct {
	fakeUnits
	tasks []string
}

func (f fakeTasks) FailedTasks(context.Context) ([]string, error) { return f.tasks, f.err }

// A failed unit a timer starts is a series of its own, so its limit can record it without an
// alarm (issue 831); through InitUnits, as the agent builds it.
func TestScheduledFailureIsItsOwnSeries(t *testing.T) {
	got := gather(t, InitUnits{Systemd: fakeTasks{fakeUnits{units: []string{"nginx.service"}}, []string{"backup.service"}}})
	for series, want := range map[string]bool{
		"epiak_systemd_unit_failed{unit=nginx.service}":  true,
		"epiak_systemd_task_failed{unit=backup.service}": true,
		"epiak_systemd_unit_failed{unit=backup.service}": false,
		"epiak_systemd_task_failed{unit=nginx.service}":  false,
	} {
		if _, ok := got[series]; ok != want {
			t.Errorf("%s present %v, want %v", series, ok, want)
		}
	}
}

// gather returns every series as "name{label=value,...}" -> value.
func gather(t *testing.T, units UnitLister) map[string]float64 {
	t.Helper()
	// testdata holds /proc files of the lab VM, with a recognizable load average.
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, units)
	if err != nil {
		t.Fatal(err)
	}
	mfs, err := c.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			var ls []string
			for _, l := range m.GetLabel() {
				ls = append(ls, l.GetName()+"="+l.GetValue())
			}
			sort.Strings(ls)
			out[mf.GetName()+"{"+strings.Join(ls, ",")+"}"] = value(mf.GetType(), m)
		}
	}
	return out
}

func value(t dto.MetricType, m *dto.Metric) float64 {
	switch t {
	case dto.MetricType_COUNTER:
		return m.GetCounter().GetValue()
	case dto.MetricType_GAUGE:
		return m.GetGauge().GetValue()
	}
	return m.GetUntyped().GetValue()
}

func TestEssentialFromTheLabFixture(t *testing.T) {
	got := gather(t, fakeUnits{units: []string{"backup.service", "nginx.service"}})
	for series, want := range map[string]float64{
		"node_load1{}":                                   0.42,
		"node_memory_MemAvailable_bytes{}":               1580736 * 1024,
		"node_boot_time_seconds{}":                       1792034349,
		"node_cpu_seconds_total{cpu=0,mode=idle}":        37069.68,
		"epiak_systemd_up{}":                             1,
		"epiak_systemd_unit_failed{unit=nginx.service}":  1,
		"epiak_systemd_unit_failed{unit=backup.service}": 1,
	} {
		if v, ok := got[series]; !ok || v != want {
			t.Errorf("%s = %v (present %v), want %v", series, v, ok, want)
		}
	}
	for _, prefix := range []string{
		"node_network_receive_bytes_total{device=eth0}",
		"node_disk_read_bytes_total{device=sda}",
		"node_pressure_cpu_waiting_seconds_total{}",
		"node_context_switches_total{}",
	} {
		if _, ok := got[prefix]; !ok {
			t.Errorf("%s missing", prefix)
		}
	}
	// Only the Essential collectors ran: node_exporter reports one success series per collector.
	var ran []string
	for series := range got {
		if name, ok := strings.CutPrefix(series, "node_scrape_collector_success{collector="); ok {
			ran = append(ran, strings.TrimSuffix(name, "}"))
		}
	}
	slices.Sort(ran)
	want := slices.Clone(Essential)
	slices.Sort(want)
	if !slices.Equal(ran, want) {
		t.Errorf("collectors %v, want %v", ran, want)
	}
}

// TestNoFailedUnitsNoSeries: the normal case costs one series, not one per unit (research R8).
func TestNoFailedUnitsNoSeries(t *testing.T) {
	got := gather(t, fakeUnits{})
	for series := range got {
		if strings.HasPrefix(series, "epiak_systemd_unit_failed") {
			t.Errorf("unexpected %s", series)
		}
	}
	if got["epiak_systemd_up{}"] != 1 {
		t.Error("epiak_systemd_up")
	}
	down := gather(t, fakeUnits{err: ErrNoSystemd})
	if v, ok := down["epiak_systemd_up{}"]; !ok || v != 0 {
		t.Errorf("without systemd: epiak_systemd_up = %v (present %v)", v, ok)
	}
}

// A package swaps the collectors and the kept series from the next gather, and a bad one changes
// nothing (spec 005, FR-007).
func TestApplyPackage(t *testing.T) {
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{units: []string{"nginx.service"}})
	if err != nil {
		t.Fatal(err)
	}
	names := func() map[string]int {
		mfs, err := c.Gather()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, mf := range mfs {
			out[mf.GetName()] = len(mf.GetMetric())
		}
		return out
	}
	if n := names(); n["node_memory_MemTotal_bytes"] == 0 || n["node_load5"] == 0 {
		t.Fatalf("before any package, the Essential set: %v", n)
	}
	linux := agentproto.Package{ID: "linux", Version: 1, Collectors: []string{"cpu", "loadavg", FailedUnits},
		Keep: []agentproto.KeepRule{{Name: "node_cpu_seconds_total", Match: map[string]string{"mode": "idle"}}, {Name: "node_load1"}, {Name: "epiak_.*"}}}
	if err := c.Apply(linux); err != nil {
		t.Fatal(err)
	}
	got := names()
	if got["node_memory_MemTotal_bytes"] != 0 || got["node_load5"] != 0 || got["node_load1"] != 1 || got["epiak_systemd_unit_failed"] != 1 {
		t.Errorf("after the package: %v", got)
	}
	mfs, _ := c.Gather()
	for _, mf := range mfs {
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "mode" && l.GetValue() != "idle" {
					t.Errorf("kept %s mode %s", mf.GetName(), l.GetValue())
				}
			}
		}
	}
	// The textfile collector reads what a host's scripts leave in its directory (SMART here).
	smart := agentproto.Package{ID: "linux", Version: 2, Collectors: []string{"textfile"},
		Keep: []agentproto.KeepRule{{Name: "node_disk_temperature_celsius"}}}
	if err := c.Apply(smart); err != nil {
		t.Fatal(err)
	}
	if got := names(); got["node_disk_temperature_celsius"] != 1 {
		t.Errorf("textfile: %v", got)
	}
	// Without the directory the collector stays off instead of failing every gather.
	saved := textfileDir
	textfileDir = filepath.Join(t.TempDir(), "absent")
	if err := c.Apply(smart); err != nil {
		t.Fatal(err)
	}
	if got := names(); got["node_textfile_scrape_error"] != 0 || got["node_disk_temperature_celsius"] != 0 {
		t.Errorf("textfile without its directory: %v", got)
	}
	textfileDir = saved
	if err := c.Apply(linux); err != nil {
		t.Fatal(err)
	}
	// A bad rule leaves the package in place.
	bad := agentproto.Package{ID: "x", Version: 2, Collectors: []string{"cpu"}, Keep: []agentproto.KeepRule{{Name: "node_("}}}
	if err := c.Apply(bad); err == nil {
		t.Errorf("%+v: applied", bad)
	}
	if after := names(); after["node_load1"] != 1 || after["node_memory_MemTotal_bytes"] != 0 {
		t.Errorf("a refused package changed the set: %v", after)
	}
	// A collector this agent does not know is skipped, the rest applies (spec 081, FR-002): a newer
	// server's package must not leave the host on its old one. docker without a Docker collector
	// given is skipped the same way.
	newer := linux
	newer.Version, newer.Collectors = 9, []string{"cpu", "loadavg", FailedUnits, "gpu", Docker}
	if err := c.Apply(newer); err != nil {
		t.Fatalf("a package with an unknown collector: %v", err)
	}
	if after := names(); after["node_load1"] != 1 || after["epiak_systemd_unit_failed"] != 1 {
		t.Errorf("with an unknown collector: %v", after)
	}
	// No package: nothing but what the agent sends outside the metrics.
	if err := c.Apply(agentproto.Package{}); err != nil {
		t.Fatal(err)
	}
	if n := names(); len(n) != 0 {
		t.Errorf("an empty package still sends %v", n)
	}
}

// The agent announces every collector it runs, docker among them, and nothing twice.
func TestKnown(t *testing.T) {
	k := Known()
	for _, want := range append(slices.Clone(agentproto.LegacyCollectors), Docker, System, Updates, Listeners, Firewall, "vmstat", "timex") {
		if !slices.Contains(k, want) {
			t.Errorf("Known() lacks %s: %v", want, k)
		}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(k)))) != len(k) {
		t.Errorf("Known() repeats: %v", k)
	}
}

// The hardware sensors reach storage as they are, a bogus reading too (it is filtered where it is
// read, by the package's queries), and an agent in a container sends none: the node's agent does
// (spec 013).
func TestSensorsAndTheContainer(t *testing.T) {
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{})
	if err != nil {
		t.Fatal(err)
	}
	pkg := agentproto.Package{ID: "linux", Version: 3, Collectors: []string{"hwmon"},
		Keep: []agentproto.KeepRule{{Name: "node_hwmon_(temp_celsius|chip_names)"}}}
	if err := c.Apply(pkg); err != nil {
		t.Fatal(err)
	}
	read := func() (temps map[string]float64, names []string) {
		temps = map[string]float64{}
		mfs, err := c.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, mf := range mfs {
			for _, m := range mf.GetMetric() {
				lv := map[string]string{}
				for _, l := range m.GetLabel() {
					lv[l.GetName()] = l.GetValue()
				}
				switch mf.GetName() {
				case "node_hwmon_temp_celsius":
					temps[lv["chip"]+"/"+lv["sensor"]] = value(mf.GetType(), m)
				case "node_hwmon_chip_names":
					names = append(names, lv["chip_name"])
				}
			}
		}
		return temps, names
	}
	temps, names := read()
	slices.Sort(names)
	if !slices.Equal(names, []string{"coretemp", "dell_smm"}) {
		t.Errorf("chip names %v", names)
	}
	want := map[string]float64{"coretemp/temp1": 54, "coretemp/temp2": 51, "dell_smm/temp1": 46, "dell_smm/temp3": 0, "dell_smm/temp4": 255}
	for k, v := range want {
		if got, ok := temps[k]; !ok || got != v {
			t.Errorf("%s = %v (present %v), want %v; all: %v", k, got, ok, v, temps)
		}
	}
	c.sealed = true
	if temps, names := read(); len(temps) != 0 || len(names) != 0 {
		t.Errorf("a container's agent sent the node's sensors: %v %v", temps, names)
	}
}

// vmstat is limited to the OOM kill counter, and the system and updates collectors named by a
// package run what was given them (spec 087, FR-001 and FR-002); an agent without them skips the
// names instead of refusing the package.
func TestVmstatIsLimitedToTheOOMCounter(t *testing.T) {
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(agentproto.Package{ID: "linux", Version: 6, Collectors: []string{"vmstat", "system", "updates", "not-a-collector"},
		Keep: []agentproto.KeepRule{{Name: "node_vmstat_.*"}}}); err != nil {
		t.Fatalf("a package naming collectors this agent does not run: %v", err)
	}
	mfs, err := c.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, mf := range mfs {
		if strings.HasPrefix(mf.GetName(), "node_vmstat_") {
			got = append(got, mf.GetName())
			if v := value(mf.GetType(), mf.GetMetric()[0]); v != 7 {
				t.Errorf("%s = %v", mf.GetName(), v)
			}
		}
	}
	if !slices.Equal(got, []string{"node_vmstat_oom_kill"}) {
		t.Errorf("vmstat series %v", got)
	}
}

// The kernel's counters in a container are the node's, so the agent there sends none.
func TestWithoutHostKernelKeepsTheRest(t *testing.T) {
	fam := func(name string) *dto.MetricFamily { return &dto.MetricFamily{Name: &name} }
	got := withoutHostKernel([]*dto.MetricFamily{fam("node_vmstat_oom_kill"), fam("node_timex_sync_status"), fam("node_load1"), fam("epiak_updates_pending")})
	if len(got) != 2 || got[0].GetName() != "node_load1" || got[1].GetName() != "epiak_updates_pending" {
		t.Errorf("%v", got)
	}
}

// A failing healthcheck leaves Podman's transient unit "<container id>-<run>.service" in state
// failed. It is the container's "unhealthy", said elsewhere, not a failed service of the host.
func TestPodmanHealthcheckUnitsAreNotFailedServices(t *testing.T) {
	id := strings.Repeat("ab12", 16)
	cases := []struct {
		unit string
		want bool
	}{
		{id + "-4daf5c02c688ca40.service", false},
		{id + "-1.service", false},
		{"nginx.service", true},
		{"httpd.service", true},
		{id + ".service", true},                        // no run: not a healthcheck's
		{id[:63] + "-4daf5c02c688ca40.service", true},  // not a container id
		{id + "-4daf5c02c688ca40.timer", true},         // another kind of unit
		{"x" + id + "-4daf5c02c688ca40.service", true}, // not at the start
		{strings.ToUpper(id) + "-4daf.service", true},  // ids are lower case
	}
	for _, c := range cases {
		got := gather(t, fakeUnits{units: []string{c.unit}})
		_, reported := got["epiak_systemd_unit_failed{unit="+c.unit+"}"]
		if reported != c.want {
			t.Errorf("%s: reported %v, want %v (%v)", c.unit, reported, c.want, got)
		}
	}
}
