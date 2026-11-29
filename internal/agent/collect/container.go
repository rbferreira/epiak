// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	dto "github.com/prometheus/client_model/go"
)

// In a container, /proc/stat is the host's: LXCFS, which Proxmox and others mount over it, shows
// only the container's CPUs but not its use of them, so two idle containers on a busy node report
// the node's load (measured in the lab, spec 005 research notes). The container's own use is in its
// cgroup. containerCPU replaces node_cpu_seconds_total with series built from it, under the same
// name and labels, so every query and chart keeps working: one series per CPU the container has,
// each with its share of user, system and idle time.

const cpuFamily = "node_cpu_seconds_total"

// containerCPU reads a container's CPU use from its cgroup (v2).
type containerCPU struct {
	stat, max, uptime string // cpu.stat, cpu.max and /proc/uptime
	// lastIdle is the idle counter last sent. Idle is derived (uptime less the cgroup's use), so a
	// container busy for a whole scrape can see it step back by the rounding of /proc/uptime; a
	// counter that goes down reads as a reset to rate(), which then counts the whole uptime as
	// idle in one step and draws CPU use of minus thousands of percent. It never goes down.
	lastIdle float64
}

// detectContainer returns a containerCPU when the agent runs in a container with a cgroup v2 CPU
// controller, and nil on a host or a virtual machine.
func detectContainer(p Paths) *containerCPU {
	proc, sys, root := or(p.Proc, "/proc"), or(p.Sys, "/sys"), or(p.Root, "/")
	if !inContainer(proc, root) {
		return nil
	}
	c := &containerCPU{
		stat:   filepath.Join(sys, "fs/cgroup/cpu.stat"),
		max:    filepath.Join(sys, "fs/cgroup/cpu.max"),
		uptime: filepath.Join(proc, "uptime"),
	}
	if _, err := os.Stat(c.stat); err != nil {
		return nil
	}
	return c
}

// inContainer follows systemd's own test: the file it writes in a container, or the container
// variable that container managers give the first process.
func inContainer(proc, root string) bool {
	if b, err := os.ReadFile(filepath.Join(root, "run/systemd/container")); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return true
	}
	env, err := os.ReadFile(filepath.Join(proc, "1/environ"))
	if err != nil {
		return false
	}
	for _, kv := range bytes.Split(env, []byte{0}) {
		if bytes.HasPrefix(kv, []byte("container=")) && len(kv) > len("container=") {
			return true
		}
	}
	return false
}

// replace swaps the CPU family for the cgroup's. When the cgroup cannot be read, the family is
// left out rather than kept: a wrong number is worse than no number.
func (c *containerCPU) replace(mfs []*dto.MetricFamily) []*dto.MetricFamily {
	out := mfs[:0]
	var host *dto.MetricFamily
	for _, mf := range mfs {
		if mf.GetName() == cpuFamily {
			host = mf
			continue
		}
		out = append(out, mf)
	}
	if host == nil {
		return out
	}
	n := float64(cpusOf(host))
	if q := c.quota(); q > 0 && q < n {
		n = q
	}
	user, system, usage, ok := c.cgroup()
	up, okUp := c.uptimeS()
	if !ok || !okUp || n <= 0 {
		return out
	}
	idle := up - usage/n
	if idle < c.lastIdle {
		idle = c.lastIdle
	}
	c.lastIdle = idle
	fam := &dto.MetricFamily{Name: str(cpuFamily), Help: host.Help, Type: dto.MetricType_COUNTER.Enum()}
	for i := range int(n + 0.999) {
		cpu := strconv.Itoa(i)
		for _, m := range []struct {
			mode string
			v    float64
		}{{"user", user / n}, {"system", system / n}, {"idle", idle}} {
			fam.Metric = append(fam.Metric, &dto.Metric{
				Label:   []*dto.LabelPair{{Name: str("cpu"), Value: str(cpu)}, {Name: str("mode"), Value: str(m.mode)}},
				Counter: &dto.Counter{Value: &m.v},
			})
		}
	}
	return append(out, fam)
}

// cgroup reads the container's CPU time, in seconds.
func (c *containerCPU) cgroup() (user, system, usage float64, ok bool) {
	f, err := os.Open(c.stat)
	if err != nil {
		return 0, 0, 0, false
	}
	defer func() { _ = f.Close() }()
	seen := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, found := strings.Cut(sc.Text(), " ")
		if !found {
			continue
		}
		x, err := strconv.ParseFloat(v, 64)
		if err != nil {
			continue
		}
		switch k {
		case "usage_usec":
			usage, seen = x/1e6, seen+1
		case "user_usec":
			user, seen = x/1e6, seen+1
		case "system_usec":
			system, seen = x/1e6, seen+1
		}
	}
	return user, system, usage, seen == 3
}

// quota is the container's CPU limit in CPUs ("200000 100000" is 2), or 0 for none.
func (c *containerCPU) quota() float64 {
	b, err := os.ReadFile(c.max)
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) != 2 || f[0] == "max" {
		return 0
	}
	q, err1 := strconv.ParseFloat(f[0], 64)
	p, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil || p <= 0 {
		return 0
	}
	return q / p
}

// uptimeS is how long the container has run: LXCFS gives the container's own uptime, and without
// it the host's still makes the idle counter grow at the right rate.
func (c *containerCPU) uptimeS() (float64, bool) {
	b, err := os.ReadFile(c.uptime)
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[0], 64)
	return v, err == nil
}

// cpusOf counts the CPUs node_exporter saw: the ones the container may run on.
func cpusOf(mf *dto.MetricFamily) int {
	seen := map[string]bool{}
	for _, m := range mf.GetMetric() {
		for _, l := range m.GetLabel() {
			if l.GetName() == "cpu" {
				seen[l.GetValue()] = true
			}
		}
	}
	return len(seen)
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func str(s string) *string { return &s }

// A container sees its node's /sys/class/hwmon: every container on a hot node would report the
// node's temperatures as its own (measured in the lab, spec 013), so one hot node would be a dozen
// hosts with the same reading, and a threshold would open a dozen incidents. The agent in a
// container therefore leaves the hardware sensors out; the node's own agent reports them once,
// and the guests' pages show the node's reading.

const hwmonPrefix = "node_hwmon_"

// withoutSensors drops node_exporter's hwmon families.
func withoutSensors(mfs []*dto.MetricFamily) []*dto.MetricFamily {
	out := mfs[:0]
	for _, mf := range mfs {
		if !strings.HasPrefix(mf.GetName(), hwmonPrefix) {
			out = append(out, mf)
		}
	}
	return out
}

// The same goes for what the node's kernel says about itself: a container reads the node's
// /proc/vmstat (so its OOM kills would be the node's, whole) and asks the node's clock (spec 087,
// FR-008). The node's own agent reports them; the container's says so in epiak_system_source.

// withoutHostKernel drops node_exporter's vmstat and timex families.
func withoutHostKernel(mfs []*dto.MetricFamily) []*dto.MetricFamily {
	out := mfs[:0]
	for _, mf := range mfs {
		if n := mf.GetName(); !strings.HasPrefix(n, "node_vmstat_") && !strings.HasPrefix(n, "node_timex_") {
			out = append(out, mf)
		}
	}
	return out
}
