// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"

	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// A scrape of windows_exporter 0.32 on a four-core server, in the shapes a real machine sends
// (checked against one), with invented values: testdata/windows-exporter.prom.
type winSeries struct {
	lbls  labels.Labels
	name  string
	value float64
}

func windowsBody(t *testing.T) []winSeries {
	t.Helper()
	body, err := os.ReadFile("testdata/windows-exporter.prom")
	if err != nil {
		t.Fatal(err)
	}
	p, err := textparse.New(body, "text/plain", labels.NewSymbolTable(), textparse.ParserOptions{})
	if p == nil {
		t.Fatal(err)
	}
	var out []winSeries
	for {
		entry, err := p.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if entry != textparse.EntrySeries {
			continue
		}
		_, _, v := p.Series()
		var l labels.Labels
		p.Labels(&l)
		out = append(out, winSeries{lbls: l, name: l.Get(model.MetricNameLabel), value: v})
	}
	return out
}

func TestWindowsPackageKeepsOnlyWhatItNeeds(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get(Windows)
	if p == nil || p.Source != SourceHost || len(p.Collectors) != 0 {
		t.Fatalf("windows package: %+v", p)
	}
	all := windowsBody(t)
	kept := map[string]int{}
	n := 0
	for _, s := range all {
		if !p.Keeps(s.name, s.lbls.Get) {
			continue
		}
		n++
		kept[s.name]++
		for label, bad := range map[string][]string{
			"volume": {"HarddiskVolume1", "HarddiskVolume4"},
			"mode":   {"dpc", "interrupt"},
			"nic": {"Loopback Pseudo-Interface 1", "vEthernet [Default Switch]", "Bluetooth Device [Personal Area Network]",
				"Intel[R] Ethernet Connection [7] I219-V-WFP Native MAC Layer LightWeight Filter-0000",
				"Intel[R] Ethernet Connection [7] I219-V-QoS Packet Scheduler-0000", "isatap.{5C1A2B3D-4E5F-6071-8293-A4B5C6D7E8F9}"},
			// Updaters and on-demand services that are stopped most of the time.
			"service": {"wuauserv", "GoogleUpdaterService140.0.7260.0", "GoogleUpdaterInternalService140.0.7260.0", "edgeupdate", "sppsvc",
				"BITS", "MapsBroker", "RemoteRegistry", "CDPUserSvc_4f2a1", "BluetoothUserService_4f2a1"},
		} {
			if slices.Contains(bad, s.lbls.Get(label)) {
				t.Errorf("kept %s", s.lbls)
			}
		}
		if s.name == "windows_service_state" && s.lbls.Get("state") != "stopped" {
			t.Errorf("kept a service state other than stopped: %s", s.lbls)
		}
		if s.name == "windows_service_start_mode" && s.lbls.Get("start_mode") != "auto" {
			t.Errorf("kept a start mode other than auto: %s", s.lbls)
		}
	}
	t.Logf("windows keeps %d of the exporter's %d series", n, len(all))
	if n < 50 || n > 100 || n*3 > len(all) {
		t.Errorf("windows keeps %d of %d series, want 50 to 100 and under a third", n, len(all))
	}
	for _, name := range []string{
		"windows_cpu_time_seconds_total", "windows_memory_available_bytes", "windows_memory_physical_total_bytes",
		"windows_logical_disk_size_bytes", "windows_logical_disk_free_bytes", "windows_logical_disk_read_bytes_total",
		"windows_logical_disk_write_bytes_total", "windows_net_bytes_received_total", "windows_net_bytes_sent_total",
		"windows_service_state", "windows_service_start_mode", "windows_system_boot_time_timestamp",
		"windows_exporter_collector_success", "windows_os_info",
	} {
		if kept[name] == 0 {
			t.Errorf("%s is not kept", name)
		}
	}
	for _, name := range []string{"windows_cpu_time_seconds_total"} {
		if kept[name] != 12 { // four cores, idle, user and privileged
			t.Errorf("%s: %d series", name, kept[name])
		}
	}
	for _, name := range []string{"windows_service_info", "windows_cs_hostname", "windows_memory_cache_bytes", "windows_net_bytes_total"} {
		if kept[name] != 0 {
			t.Errorf("%s is kept", name)
		}
	}
	// What decides that a host is a Windows one stays through the filter, or the choice would
	// flip back and forth (cmd/epiak/packages.go).
	if kept["windows_system_boot_time_timestamp"] != 1 {
		t.Error("the series that marks a Windows host is not kept")
	}
	// A package is a different one from Linux's, with the same chart ids for the same meaning.
	linux := set.Get(Linux)
	for _, c := range []string{"cpu", "memory", "filesystems", "disk", "network"} {
		if !slices.ContainsFunc(p.Charts, func(x Chart) bool { return x.ID == c }) || !slices.ContainsFunc(linux.Charts, func(x Chart) bool { return x.ID == c }) {
			t.Errorf("chart %s is not in both packages", c)
		}
		if i, j := slices.IndexFunc(p.Charts, func(x Chart) bool { return x.ID == c }), slices.IndexFunc(linux.Charts, func(x Chart) bool { return x.ID == c }); i >= 0 && j >= 0 && p.Charts[i].Unit != linux.Charts[j].Unit {
			t.Errorf("chart %s: unit %s against %s", c, p.Charts[i].Unit, linux.Charts[j].Unit)
		}
	}
}

// The Windows charts and thresholds are evaluated over the kept series of two hosts: a healthy
// server, and one with every threshold crossed.
func TestWindowsQueriesAndThresholds(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	s, err := store.Open(store.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get(Windows)
	body := windowsBody(t)

	now := time.Now().Truncate(time.Second)
	const (
		step   = 30 // seconds between scrapes
		scrape = 11 // five minutes of them
	)
	// A counter grows this much per second, by series; the CPU's idle time is what each host
	// differs in.
	idle := map[string]float64{"win-ok": 0.8, "win-bad": 0.01}
	rate := func(host string, sr winSeries) float64 {
		switch sr.name {
		case "windows_cpu_time_seconds_total":
			if sr.lbls.Get("mode") == "idle" {
				return idle[host]
			}
			return 0.05
		case "windows_logical_disk_read_bytes_total":
			return 1000
		case "windows_logical_disk_write_bytes_total":
			return 2000
		case "windows_net_bytes_received_total":
			return 5000
		case "windows_net_bytes_sent_total":
			return 3000
		}
		return 0
	}
	// What the unhealthy host differs in: C: almost full, memory nearly all used, a service that
	// starts by itself and is stopped.
	override := func(host string, sr winSeries) float64 {
		v := sr.value
		switch sr.name {
		case "windows_system_boot_time_timestamp":
			return float64(now.Add(-72 * time.Hour).Unix())
		}
		if host != "win-bad" {
			return v
		}
		switch {
		case sr.name == "windows_logical_disk_free_bytes" && sr.lbls.Get("volume") == "C:":
			return 0.05 * 254749986816
		case sr.name == "windows_memory_available_bytes":
			return 0.02 * 17050542080
		case sr.name == "windows_service_state" && sr.lbls.Get("service") == "Spooler":
			return map[string]float64{"stopped": 1}[sr.lbls.Get("state")]
		}
		return v
	}
	app := s.Appender(ctx)
	for k := scrape - 1; k >= 0; k-- {
		ts := now.Add(-time.Duration(k*step) * time.Second)
		for _, host := range []string{"win-ok", "win-bad"} {
			for _, sr := range body {
				if !p.Keeps(sr.name, sr.lbls.Get) {
					continue
				}
				v := override(host, sr)
				if r := rate(host, sr); r > 0 {
					v -= r * float64(k*step)
				}
				l := labels.NewBuilder(sr.lbls).Set("host", host).Set("job", "win").Set("instance", host+":9182").Labels()
				if _, err := app.Append(0, l, ts.UnixMilli(), v); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	e := query.New(s.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)
	vector := func(expr string) []query.Sample {
		t.Helper()
		got, err := e.Vector(ctx, expr, now)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		return got
	}
	near := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > math.Abs(want)*0.01+1e-9 {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}

	chart := func(id, host string) []query.Sample {
		t.Helper()
		for _, c := range p.HostCharts(host, "") {
			if c.ID != id {
				continue
			}
			var out []query.Sample
			for _, sr := range c.Series {
				out = append(out, vector(strings.ReplaceAll(sr.Expr, "$window", "2m"))...)
			}
			return out
		}
		t.Fatalf("no chart %s", id)
		return nil
	}
	one := func(id string, i int) float64 {
		t.Helper()
		got := chart(id, "win-ok")
		if i >= len(got) {
			t.Fatalf("chart %s has %d series", id, len(got))
		}
		return got[i].Value
	}
	for _, c := range p.Charts {
		if len(chart(c.ID, "win-ok")) == 0 {
			t.Errorf("chart %s has no data", c.ID)
		}
		if len(chart(c.ID, "no-such-host")) != 0 {
			t.Errorf("chart %s answers for a host that is not there", c.ID)
		}
	}
	near("cpu", one("cpu", 0), 0.2)
	near("memory used", one("memory", 0), 17050542080-9122512896)
	near("memory total", one("memory", 1), 17050542080)
	fs := chart("filesystems", "win-ok")
	if len(fs) != 2 {
		t.Fatalf("filesystems: %v", fs)
	}
	for _, sm := range fs {
		switch sm.Labels["volume"] {
		case "C:":
			near("C: used", sm.Value, 1-41234567168.0/254749986816)
		case "D:":
			near("D: used", sm.Value, 1-612345678336.0/1000186310656)
		default:
			t.Errorf("filesystem %v", sm.Labels)
		}
	}
	// Two volumes, 1000 and 2000 bytes a second each; one adapter left of seven.
	near("disk read", one("disk", 0), 2000)
	near("disk written", one("disk", 1), 4000)
	near("network in", one("network", 0), 5000)
	near("network out", one("network", 1), 3000)
	near("uptime", one("uptime", 0), (72 * time.Hour).Seconds())

	// Thresholds: nothing opens on the healthy server; the unhealthy one trips each, with the
	// label that names the incident.
	want := map[string]string{ // threshold: what names the series that fires on win-bad
		"filesystem_used":  "C:",
		"memory_available": "",
		"cpu_busy":         "",
		"service_stopped":  "Spooler",
	}
	if len(p.Thresholds) != len(want) {
		t.Errorf("%d thresholds, want %d", len(p.Thresholds), len(want))
	}
	for _, th := range p.Thresholds {
		naming, ok := want[th.Name]
		if !ok {
			t.Errorf("unexpected threshold %s", th.Name)
			continue
		}
		var firing = map[string][]string{}
		for _, sm := range vector(th.Expr) {
			if (th.Op == ">" && sm.Value > th.Value) || (th.Op == "<" && sm.Value < th.Value) {
				name := ""
				if len(th.Labels) > 0 {
					name = sm.Labels[th.Labels[0]]
				}
				firing[sm.Labels["host"]] = append(firing[sm.Labels["host"]], name)
			}
		}
		if len(firing["win-ok"]) != 0 {
			t.Errorf("%s fires on the healthy server: %v", th.Name, firing["win-ok"])
		}
		if len(firing["win-bad"]) != 1 || firing["win-bad"][0] != naming {
			t.Errorf("%s on the unhealthy server: %v, want %q", th.Name, firing["win-bad"], naming)
		}
		if len(th.Labels) > 0 && naming == "" {
			t.Errorf("%s names its incidents by %v", th.Name, th.Labels)
		}
	}
}
