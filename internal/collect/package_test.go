// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/value"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/keep"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/targets"
)

// A host's package filters the series of the targets attached to it, whatever the exporter
// (spec 005, research R5; spec 022): these tests run a Manager against an httptest exporter.

// packageRig is a Manager with one target, a fake clock and a recording sink.
type packageRig struct {
	t    *testing.T
	m    *Manager
	clk  *clock.Fake
	sink *recSink
	src  *fakeTargets
	pkg  *keep.Set // what keepFor answers; nil is no package
	ver  string
}

func newPackageRig(t *testing.T, body, host string) *packageRig {
	t.Helper()
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(exporter.Close)
	r := &packageRig{t: t, clk: clock.NewFake(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)), sink: &recSink{}}
	r.src = &fakeTargets{list: []targets.Resolved{{Target: targets.Target{
		Name: "exp", URL: exporter.URL + "/metrics", IntervalS: 15, TimeoutS: 5, Host: host, Enabled: true}}}}
	r.m = New(r.sink, r.src, r.clk, slog.New(slog.NewTextHandler(io.Discard, nil)), func(context.Context) int { return 100000 })
	r.m.SetKeepFor(func(string) (*keep.Set, string) { return r.pkg, r.ver })
	return r
}

// scrape reloads the targets (a changed package restarts the loop) and returns once one more
// collection has been stored.
func (r *packageRig) scrape() {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.t.Cleanup(cancel)
	if err := r.m.Reload(ctx); err != nil {
		r.t.Fatal(err)
	}
	before := len(r.sink.find("up"))
	waitFor(r.t, "the loop to wait", func() bool { return r.clk.Waiters() > 0 })
	r.clk.Advance(15 * time.Second)
	waitFor(r.t, "a collection", func() bool { return len(r.sink.find("up")) > before })
}

// stored returns the series (not the synthetic ones) whose last sample is not a stale marker,
// counted by metric name.
func (r *packageRig) stored() (live map[string]int, total int) {
	r.sink.mu.Lock()
	defer r.sink.mu.Unlock()
	last := map[string]sample{}
	for _, s := range r.sink.samples {
		switch s.l.Get(model.MetricNameLabel) {
		case "up", "scrape_duration_seconds", "scrape_samples_scraped", "scrape_samples_post_metric_relabeling":
			continue
		}
		last[s.l.String()] = s
	}
	live = map[string]int{}
	for _, s := range last {
		if !value.IsStaleNaN(s.v) {
			live[s.l.Get(model.MetricNameLabel)]++
			total++
		}
	}
	return live, total
}

// ended counts the series of a metric whose last sample is a stale marker.
func (r *packageRig) ended(name string) int {
	r.sink.mu.Lock()
	defer r.sink.mu.Unlock()
	last := map[string]sample{}
	for _, s := range r.sink.samples {
		if s.l.Get(model.MetricNameLabel) == name {
			last[s.l.String()] = s
		}
	}
	n := 0
	for _, s := range last {
		if value.IsStaleNaN(s.v) {
			n++
		}
	}
	return n
}

func shippedPackages(t *testing.T) *packages.Set {
	t.Helper()
	set, err := packages.Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const windowsFixture = "../packages/testdata/windows-exporter.prom"

func TestWindowsHostTargetStoresOnlyWhatThePackageKeeps(t *testing.T) {
	body := readFixture(t, windowsFixture)

	// Without a package a target stores everything the exporter offers.
	r := newPackageRig(t, body, "win11")
	r.scrape()
	_, all := r.stored()
	t.Logf("without a package: %d series stored", all)

	r = newPackageRig(t, body, "win11")
	r.pkg, r.ver = shippedPackages(t).Get(packages.Windows).KeepSet(), "windows/1"
	r.scrape()
	live, kept := r.stored()
	t.Logf("with the windows package: %d series stored", kept)
	if kept == 0 || kept >= all/3 {
		t.Fatalf("the package kept %d of %d series", kept, all)
	}
	// Services: only the allowlisted roles, in the stopped state.
	for _, s := range r.sink.find("windows_service_state") {
		if s.l.Get("state") != "stopped" {
			t.Errorf("service state %s kept", s.l)
		}
		if name := strings.ToLower(s.l.Get("service")); name == "wuauserv" || name == "sysmain" || strings.HasPrefix(name, "cdpusersvc") {
			t.Errorf("noise service %s kept", name)
		}
	}
	if n := live["windows_service_state"]; n == 0 || n > 60 {
		t.Errorf("windows_service_state: %d series", n)
	}
	// What the automatic assignment reads must survive the filter, or the host would lose its
	// package and flap.
	if live["windows_system_boot_time_timestamp"] != 1 {
		t.Errorf("windows_system_boot_time_timestamp: %d", live["windows_system_boot_time_timestamp"])
	}
	if got := packages.Auto(false, live["node_boot_time_seconds"] > 0, live["windows_system_boot_time_timestamp"] > 0); got == nil || *got != packages.Windows {
		t.Errorf("assignment after filtering: %v", got)
	}
	// The synthetic series describe the collection, not the package.
	if len(r.sink.find("up")) == 0 || len(r.sink.find("scrape_samples_scraped")) == 0 {
		t.Error("synthetic series missing")
	}
	if st, _ := r.m.Status("exp"); st.SeriesOffered <= st.SeriesKept {
		t.Errorf("status: offered %d, kept %d", st.SeriesOffered, st.SeriesKept)
	}
}

const nodeBody = `# TYPE node_boot_time_seconds gauge
node_boot_time_seconds 1.7e+09
node_load1 0.5
node_load5 0.4
node_memory_MemTotal_bytes 8e9
node_memory_Active_bytes 1e9
node_memory_Inactive_bytes 1e9
node_cpu_seconds_total{cpu="0",mode="idle"} 10
node_cpu_seconds_total{cpu="0",mode="guest"} 1
node_cpu_seconds_total{cpu="0",mode="user"} 1
node_filesystem_size_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 1e10
node_filesystem_size_bytes{device="tmpfs",fstype="tmpfs",mountpoint="/run"} 1e8
node_network_receive_bytes_total{device="eth0"} 5
node_network_receive_bytes_total{device="veth123"} 5
node_network_receive_packets_total{device="eth0"} 5
node_vmstat_pgfault 3
go_goroutines 12
`

func TestLinuxHostTargetStoresOnlyWhatThePackageKeeps(t *testing.T) {
	r := newPackageRig(t, nodeBody, "web1")
	r.pkg, r.ver = shippedPackages(t).Get(packages.Linux).KeepSet(), "linux/1"
	r.scrape()
	live, total := r.stored()
	want := map[string]int{
		"node_boot_time_seconds": 1, "node_load1": 1, "node_load5": 1, "node_memory_MemTotal_bytes": 1,
		"node_cpu_seconds_total": 2, "node_filesystem_size_bytes": 1, "node_network_receive_bytes_total": 1,
		"go_goroutines": 1, // not a family the package names: the target's filter alone
	}
	if total != 9 {
		t.Errorf("stored %d series, want 9: %v", total, live)
	}
	for name, n := range want {
		if live[name] != n {
			t.Errorf("%s: %d series, want %d", name, live[name], n)
		}
	}
	if got := packages.Auto(false, live["node_boot_time_seconds"] > 0, false); got == nil || *got != packages.Linux {
		t.Errorf("assignment after filtering: %v", got)
	}
}

func TestPackageAppliesAfterTheTargetFilter(t *testing.T) {
	r := newPackageRig(t, nodeBody, "web1")
	r.pkg, r.ver = shippedPackages(t).Get(packages.Linux).KeepSet(), "linux/1"
	r.src.list[0].Filter = targets.Filter{Mode: "drop", Patterns: []string{"node_load*"}}
	r.scrape()
	live, _ := r.stored()
	if live["node_load1"] != 0 || live["node_load5"] != 0 || live["node_boot_time_seconds"] != 1 {
		t.Errorf("the target's filter first, then the package: %v", live)
	}
}

func TestPackageChangeTakesEffectOnTheNextScrape(t *testing.T) {
	body := readFixture(t, windowsFixture)
	r := newPackageRig(t, body, "win11")
	r.scrape() // no package yet: everything
	_, all := r.stored()

	r.pkg, r.ver = shippedPackages(t).Get(packages.Windows).KeepSet(), "windows/1"
	r.scrape()
	_, kept := r.stored()
	if kept == 0 || kept >= all/3 {
		t.Fatalf("after the package arrived: %d series live of %d", kept, all)
	}
	// A series the package does not keep ended cleanly.
	if r.ended("windows_cs_logical_processors") == 0 {
		t.Error("a series the package dropped did not end with a stale marker")
	}

	// A smaller package: what it keeps stays, the rest ends.
	small, err := keep.Compile([]keep.Rule{{Name: "windows_os_info"}})
	if err != nil {
		t.Fatal(err)
	}
	r.pkg, r.ver = small, "windows/2"
	r.scrape()
	live, total := r.stored()
	if total != 1 || live["windows_os_info"] != 1 {
		t.Errorf("after the second change: %v", live)
	}

	// No package again: the series come back.
	r.pkg, r.ver = nil, ""
	r.scrape()
	if _, back := r.stored(); back != all {
		t.Errorf("without a package: %d series live, want %d", back, all)
	}
}

func TestTargetWithoutHostIgnoresPackages(t *testing.T) {
	r := newPackageRig(t, nodeBody, "")
	r.pkg, r.ver = shippedPackages(t).Get(packages.Linux).KeepSet(), "linux/1"
	r.scrape()
	if _, total := r.stored(); total != 16 {
		t.Errorf("a target with no host stores every series: %d, want 16", total)
	}
}

func TestBuiltinTargetIgnoresPackages(t *testing.T) {
	reg := prometheus.NewRegistry()
	g := prometheus.NewGauge(prometheus.GaugeOpts{Name: "node_pretend_gauge", Help: "test"})
	g.Set(1)
	reg.MustRegister(g)
	r := newPackageRig(t, "", "")
	r.src.list = nil
	empty, err := keep.Compile([]keep.Rule{{Name: "nothing"}})
	if err != nil {
		t.Fatal(err)
	}
	r.pkg, r.ver = empty, "x/1"
	r.m.AddBuiltin(reg, 15*time.Second)
	r.scrape()
	if live, _ := r.stored(); live["node_pretend_gauge"] != 1 {
		t.Errorf("the built-in target is filtered by a package: %v", live)
	}
}
