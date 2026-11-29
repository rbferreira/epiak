// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"os"
	"path/filepath"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

// tree writes files under a temporary root and returns it.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// hostCPU is node_exporter's family as LXCFS shows it: the container's CPUs, the host's load.
func hostCPU(cpus ...string) *dto.MetricFamily {
	fam := &dto.MetricFamily{Name: str(cpuFamily), Type: dto.MetricType_COUNTER.Enum()}
	for _, c := range cpus {
		for _, mode := range []string{"user", "system", "idle", "iowait"} {
			v := 1000.0
			fam.Metric = append(fam.Metric, &dto.Metric{
				Label:   []*dto.LabelPair{{Name: str("cpu"), Value: str(c)}, {Name: str("mode"), Value: str(mode)}},
				Counter: &dto.Counter{Value: &v},
			})
		}
	}
	return fam
}

func values(mf *dto.MetricFamily) map[string]float64 {
	out := map[string]float64{}
	for _, m := range mf.GetMetric() {
		key := ""
		for _, l := range m.GetLabel() {
			key += l.GetValue() + "/"
		}
		out[key] = m.GetCounter().GetValue()
	}
	return out
}

func TestContainerCPUComesFromTheCgroup(t *testing.T) {
	root := tree(t, map[string]string{
		"proc/1/environ":         "container=lxc\x00PATH=/usr/bin\x00",
		"proc/uptime":            "1000.50 1900.00\n",
		"sys/fs/cgroup/cpu.stat": "usage_usec 300000000\nuser_usec 200000000\nsystem_usec 100000000\nnr_periods 0\n",
		"sys/fs/cgroup/cpu.max":  "max 100000\n",
	})
	c := detectContainer(Paths{Proc: filepath.Join(root, "proc"), Sys: filepath.Join(root, "sys"), Root: root})
	if c == nil {
		t.Fatal("not detected as a container")
	}
	other := &dto.MetricFamily{Name: str("node_load1")}
	mfs := c.replace([]*dto.MetricFamily{other, hostCPU("0", "1")})
	if len(mfs) != 2 || mfs[0] != other || mfs[1].GetName() != cpuFamily {
		t.Fatalf("families: %v", mfs)
	}
	// Two CPUs: 300 s of use is 150 s each; each CPU has run 1000.5 s, so 850.5 s idle.
	got := values(mfs[1])
	want := map[string]float64{"0/user/": 100, "0/system/": 50, "0/idle/": 850.5, "1/user/": 100, "1/system/": 50, "1/idle/": 850.5}
	if len(got) != len(want) {
		t.Fatalf("series: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func TestContainerCPUFollowsTheQuota(t *testing.T) {
	root := tree(t, map[string]string{
		"run/systemd/container":  "docker\n",
		"proc/uptime":            "100 0\n",
		"sys/fs/cgroup/cpu.stat": "usage_usec 10000000\nuser_usec 6000000\nsystem_usec 4000000\n",
		"sys/fs/cgroup/cpu.max":  "50000 100000\n",
	})
	c := detectContainer(Paths{Proc: filepath.Join(root, "proc"), Sys: filepath.Join(root, "sys"), Root: root})
	if c == nil {
		t.Fatal("not detected as a container")
	}
	// Half a CPU allowed out of four seen: the share is of the half CPU, on one series.
	got := values(c.replace([]*dto.MetricFamily{hostCPU("0", "1", "2", "3")})[0])
	if len(got) != 3 || got["0/user/"] != 12 || got["0/idle/"] != 80 {
		t.Errorf("series: %v", got)
	}
}

// A container busy for a whole scrape can see uptime less its use step back by the rounding of
// /proc/uptime; the idle counter holds instead, or rate() reads a reset and draws CPU use of
// minus thousands of percent (seen in production, 2026-11-13).
func TestContainerIdleNeverGoesDown(t *testing.T) {
	root := tree(t, map[string]string{
		"run/systemd/container":  "lxc\n",
		"proc/uptime":            "1000.00 0\n",
		"sys/fs/cgroup/cpu.stat": "usage_usec 400000000\nuser_usec 300000000\nsystem_usec 100000000\n",
		"sys/fs/cgroup/cpu.max":  "max 100000\n",
	})
	c := detectContainer(Paths{Proc: filepath.Join(root, "proc"), Sys: filepath.Join(root, "sys"), Root: root})
	if c == nil {
		t.Fatal("not detected as a container")
	}
	first := values(c.replace([]*dto.MetricFamily{hostCPU("0")})[0])["0/idle/"]
	// 15 s later by the clock, 15.01 s of use: idle would be 0.01 s lower.
	if err := os.WriteFile(filepath.Join(root, "proc/uptime"), []byte("1015.00 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sys/fs/cgroup/cpu.stat"), []byte("usage_usec 415010000\nuser_usec 310000000\nsystem_usec 105010000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := values(c.replace([]*dto.MetricFamily{hostCPU("0")})[0])["0/idle/"]
	if first != 600 || second != first {
		t.Errorf("idle went %v then %v, want 600 then 600", first, second)
	}
}

func TestHostsAndUnreadableCgroups(t *testing.T) {
	host := tree(t, map[string]string{
		"proc/1/environ":         "PATH=/usr/bin\x00",
		"sys/fs/cgroup/cpu.stat": "usage_usec 1\nuser_usec 1\nsystem_usec 0\n",
	})
	if detectContainer(Paths{Proc: filepath.Join(host, "proc"), Sys: filepath.Join(host, "sys"), Root: host}) != nil {
		t.Error("a host was taken for a container")
	}
	// A container whose cgroup cannot be read loses its CPU series rather than keep the host's.
	broken := &containerCPU{stat: filepath.Join(host, "missing"), uptime: filepath.Join(host, "missing")}
	if mfs := broken.replace([]*dto.MetricFamily{hostCPU("0")}); len(mfs) != 0 {
		t.Errorf("kept: %v", mfs)
	}
}

func TestWithoutSensorsKeepsTheRest(t *testing.T) {
	mfs := []*dto.MetricFamily{{Name: str("node_hwmon_temp_celsius")}, {Name: str("node_load1")}, {Name: str("node_hwmon_chip_names")}}
	got := withoutSensors(mfs)
	if len(got) != 1 || got[0].GetName() != "node_load1" {
		t.Errorf("kept %v", got)
	}
}

func TestInContainerFollowsSystemdAndTheEnvironment(t *testing.T) {
	lxc := tree(t, map[string]string{"proc/1/environ": "container=lxc\x00"})
	host := tree(t, map[string]string{"proc/1/environ": "PATH=/usr/bin\x00"})
	docker := tree(t, map[string]string{"run/systemd/container": "docker\n"})
	for name, c := range map[string]struct {
		root string
		want bool
	}{"lxc": {lxc, true}, "host": {host, false}, "docker": {docker, true}} {
		if got := inContainer(filepath.Join(c.root, "proc"), c.root); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
