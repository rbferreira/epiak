// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"bufio"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/query"
)

// labVM reads testdata/lab-vm.prom: one "name{k="v",…}" per line.
func labVM(t *testing.T) []struct {
	name   string
	labels map[string]string
} {
	t.Helper()
	f, err := os.Open("testdata/lab-vm.prom")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	pair := regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="([^"]*)"`)
	var out []struct {
		name   string
		labels map[string]string
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, rest, _ := strings.Cut(line, "{")
		labels := map[string]string{}
		for _, m := range pair.FindAllStringSubmatch(rest, -1) {
			labels[m[1]] = m[2]
		}
		out = append(out, struct {
			name   string
			labels map[string]string
		}{name, labels})
	}
	return out
}

func TestLinuxKeepsAboutNinetySeries(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	linux := set.Get("linux")
	if linux == nil {
		t.Fatal("no linux package")
	}
	all := labVM(t)
	kept := 0
	for _, s := range all {
		if !linux.Keeps(s.name, func(k string) string { return s.labels[k] }) {
			continue
		}
		kept++
		// What research R3 drops must not be kept.
		for _, bad := range []string{"lo", "docker0", "sda1", "sda15", "sr0"} {
			if s.labels["device"] == bad {
				t.Errorf("kept %s{device=%q}", s.name, bad)
			}
		}
		if strings.HasPrefix(s.labels["device"], "veth") || s.labels["fstype"] == "tmpfs" || s.labels["mode"] == "nice" {
			t.Errorf("kept %s %v", s.name, s.labels)
		}
	}
	t.Logf("linux keeps %d of the lab VM's %d series", kept, len(all))
	if kept < 85 || kept > 100 {
		t.Errorf("linux keeps %d series, want 85 to 100 (research R3: 92 on the lab VM)", kept)
	}
	// The benchmark's agents send these same series (research R12).
	if lines := linux.LabSeries(); len(lines) != kept || !strings.HasPrefix(lines[0], "node_") && !strings.HasPrefix(lines[0], "epiak_") {
		t.Errorf("LabSeries: %d series, want %d: %v", len(lines), kept, lines[:min(3, len(lines))])
	}
}

func TestHostChartsFillTheHost(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	charts := set.Get("linux").HostCharts(`we"b\1`, "")
	// The host's charts are all the package's but the container's (spec 081).
	own := 0
	for _, c := range set.Get("linux").Charts {
		if c.For != ForContainer {
			own++
		}
	}
	if len(charts) != own || own == len(set.Get("linux").Charts) || charts[0].ID != "cpu" {
		t.Fatalf("charts: %d of %d", len(charts), len(set.Get("linux").Charts))
	}
	if want := `host="we\"b\\1"`; !strings.Contains(charts[0].Series[0].Expr, want) || !strings.Contains(charts[0].Series[0].Expr, "$window") {
		t.Errorf("expr: %s", charts[0].Series[0].Expr)
	}
	if set.Get("linux").Charts[0].Series[0].Expr == charts[0].Series[0].Expr {
		t.Error("the package's own charts were changed")
	}
}

func TestBrokenPackagesAreRefused(t *testing.T) {
	good := "id: x\nversion: 1\nsource: host\ncollectors: [cpu]\nkeep: [{name: node_.*}]\ncharts: []\nthresholds: []\n"
	for name, body := range map[string]string{
		"unknown field":     good + "extra: 1\n",
		"bad id":            strings.Replace(good, "id: x", "id: X-1", 1),
		"no version":        strings.Replace(good, "version: 1", "version: 0", 1),
		"bad source":        strings.Replace(good, "source: host", "source: cloud", 1),
		"bad collector":     strings.Replace(good, "[cpu]", "[gpu]", 1),
		"bad rule":          strings.Replace(good, "node_.*", "node_(", 1),
		"bad chart unit":    strings.Replace(good, "charts: []", "charts: [{id: c, unit: furlongs, series: [{expr: up}]}]", 1),
		"bad chart promql":  strings.Replace(good, "charts: []", "charts: [{id: c, unit: none, series: [{expr: 'rate(up['}]}]", 1),
		"bad threshold op":  strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>=', value: 1, severity: high}]", 1),
		"proxmox with keep": strings.Replace(good, "source: host", "source: proxmox", 1),
		"bad missing":       strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>', value: 1, severity: high, missing: forever}]", 1),
		"bad held_while":    strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>', value: 1, severity: high, held_while: 'up =='}]", 1),
		"bad ended_when":    strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>', value: 1, severity: high, ended_when: 'up ==', ended_proof: up}]", 1),
		"ended_when alone":  strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>', value: 1, severity: high, ended_when: up}]", 1),
		"ended occurrence":  strings.Replace(good, "thresholds: []", "thresholds: [{name: t, expr: up, op: '>', value: 1, severity: high, ended_when: up, ended_proof: up, occurrence: true}]", 1),
	} {
		fsys := fstest.MapFS{"defs/x.yaml": {Data: []byte(body)}}
		if _, err := load(fsys, "defs", query.Parse); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	if _, err := load(fstest.MapFS{"defs/x.yaml": {Data: []byte(good)}}, "defs", query.Parse); err != nil {
		t.Errorf("good package: %v", err)
	}
}

func TestAutoAndForAgent(t *testing.T) {
	if p := Auto(true, false, false); p == nil || *p != Linux {
		t.Errorf("agent: %v", p)
	}
	if p := Auto(false, true, false); p == nil || *p != Linux {
		t.Errorf("node_exporter: %v", p)
	}
	if p := Auto(false, false, false); p != nil {
		t.Errorf("ping only: %v", *p)
	}
	if p := Auto(false, false, true); p == nil || *p != Windows {
		t.Errorf("windows_exporter: %v", p)
	}
	if p := Auto(false, true, true); p == nil || *p != Linux {
		t.Errorf("both: %v", p)
	}
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	a := set.Get(Linux).ForAgent()
	if a.ID != Linux || a.Version != set.Get(Linux).Version || len(a.Collectors) != 18 || len(a.Keep) != len(set.Get(Linux).Keep) {
		t.Errorf("for agent: %+v", a)
	}
	var none *Package
	if e := none.ForAgent(); e.ID != "" || len(e.Collectors) != 0 || e.Keep == nil {
		t.Errorf("no package: %+v", e)
	}
}

// A network filesystem is watched where it is served: the space thresholds leave NFS, SMB and the
// like out, so one full volume mounted by three machines is one incident, not three.
func TestSpaceThresholdsSkipNetworkFilesystems(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range set.Get("linux").Thresholds {
		if th.Name != "filesystem_used" && th.Name != "inodes_used" {
			continue
		}
		if strings.Count(th.Expr, `fstype!~"nfs.*|cifs|smb3?|9p|ceph|glusterfs"`) != 2 {
			t.Errorf("%s does not leave network filesystems out: %s", th.Name, th.Expr)
		}
	}
}

// The Proxmox package's charts follow the kind of member: a node's pools, a guest's disk and
// traffic (spec 005, research R8).
func TestProxmoxCharts(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get("proxmox")
	if p == nil || p.Source != SourceProxmox || len(p.Thresholds) != 4 {
		t.Fatalf("proxmox package: %+v", p)
	}
	ids := func(cs []Chart) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(p.HostCharts("pve2", ForNode)); !slices.Equal(got, []string{"pve_cpu", "pve_memory", "pve_uptime", "pve_state", "pve_storage"}) {
		t.Errorf("node charts %v", got)
	}
	if got := ids(p.HostCharts("web", ForGuest)); !slices.Equal(got, []string{"pve_cpu", "pve_memory", "pve_uptime", "pve_state", "pve_disk", "pve_io", "pve_backup_age", "pve_network"}) {
		t.Errorf("guest charts %v", got)
	}
}

// The linux package names the collectors of spec 087, and an agent that does not announce them is
// sent the collectors it knows; the keep rules and thresholds stay (an absent series is quiet).
func TestLinuxPackageForAnAgentBeforeTheSystemSignals(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	linux := set.Get(Linux).ForAgent()
	for _, c := range []string{"vmstat", "timex", "system", "updates"} {
		if !slices.Contains(linux.Collectors, c) {
			t.Errorf("the linux package lacks %s", c)
		}
	}
	old := linux.For(nil)
	if !slices.Equal(old.Collectors, agentproto.LegacyCollectors) {
		t.Errorf("an old agent is sent %v", old.Collectors)
	}
	if len(old.Keep) != len(linux.Keep) {
		t.Error("the keep rules of an old agent were cut")
	}
	// The rules of spec 087 exist, are enabled by default values, and none waits longer than the
	// evaluator lets a person adjust.
	for _, name := range []string{"oom_kill", "oom_kill_many", "reboot_unclean", "kernel_fault", "clock_unsynced", "reboot_required", "security_updates", "port_exposed", "firewall_reduced", "firewall_changed"} {
		found := false
		for _, th := range set.Get(Linux).Thresholds {
			if th.Name == name {
				found = true
				if th.ForS > 86400 {
					t.Errorf("%s waits %d s", name, th.ForS)
				}
			}
		}
		if !found {
			t.Errorf("no threshold %s", name)
		}
	}
}

// Spec 081: the container rules name the container, and hold while Docker is down; the system
// signals whose series end with their condition close as recovered.
func TestLinuxContainerRules(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get(Linux)
	if p.Version != 8 { // 7 added these rules, 8 the ports and firewall collectors (spec 087, part 2)
		t.Errorf("linux version %d, want 8", p.Version)
	}
	got := map[string]Threshold{}
	for _, th := range p.Thresholds {
		got[th.Name] = th
	}
	for _, name := range []string{"container_restart_loop", "container_exited", "container_oom_killed", "container_unhealthy", "container_image_changed"} {
		th, ok := got[name]
		if !ok || len(th.Labels) != 1 || th.Labels[0] != "container" || th.HeldWhile != "epiak_docker_up == 0" {
			t.Errorf("%s: %+v", name, th)
		}
	}
	// A series that exists only while its condition holds says when it ended (issue 326); a value
	// that is 0 when fine, or an occurrence, does not.
	for name, th := range got {
		want := slices.Contains([]string{"unit_failed", "task_failed", "kernel_fault", "reboot_required", "security_updates"}, name)
		if (th.EndedWhen != "") != want || (th.EndedProof != "") != want {
			t.Errorf("%s: ended_when %q, want one: %v", name, th.EndedWhen, want)
		}
		if th.EndedWhen != "" && th.Occurrence {
			t.Errorf("%s: an occurrence ends by its window, not by ended_when", name)
		}
	}
	for _, name := range []string{"kernel_fault", "reboot_required", "security_updates"} {
		if got[name].Missing != MissingRecovered {
			t.Errorf("%s: missing %q", name, got[name].Missing)
		}
	}
}

func TestContainerChartsFillHostAndContainer(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	pkg := "linux"
	charts := set.ContainerCharts(`we"b`, `a"b\c`, &pkg)
	if len(charts) < 4 {
		t.Fatalf("container charts: %d", len(charts))
	}
	for _, c := range charts {
		if c.For != ForContainer {
			t.Errorf("%s: not a container's chart", c.ID)
		}
		for _, sr := range c.Series {
			if !strings.Contains(sr.Expr, `host="we\"b"`) || !strings.Contains(sr.Expr, `container="a\"b\\c"`) || strings.Contains(sr.Expr, "$host") || strings.Contains(sr.Expr, "$container") {
				t.Errorf("%s: %s", c.ID, sr.Expr)
			}
		}
	}
	if got := set.ContainerCharts("web", "x", nil); len(got) != 0 {
		t.Errorf("no package: %v", got)
	}
	if got := set.ContainerCharts("web", "x", new(string)); len(got) != 0 {
		t.Errorf("unknown package: %v", got)
	}
	// A package that is not a host's may not have container charts.
	yml := `id: p
version: 1
source: proxmox
charts:
  - id: c
    for: container
    unit: none
    series:
      - expr: 'up{host="$host"}'
`
	if _, err := parse([]byte(yml), func(string) error { return nil }); err == nil {
		t.Errorf("a proxmox chart for a container was accepted")
	}
}
