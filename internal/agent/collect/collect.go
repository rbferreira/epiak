// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package collect gathers the agent's metrics: node_exporter's Essential collectors, embedded as a
// library (ADR-0008, spec 003 research R7), and Epiak's own collector of failed systemd units
// (research R8). It is the only package allowed to import node_exporter.
package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"sync"

	"github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/node_exporter/collector"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/keep"
)

// Essential is the fixed collector set until the packages of spec 005 (clarified in spec 003).
var Essential = []string{"cpu", "meminfo", "filesystem", "diskstats", "netdev", "loadavg", "stat", "pressure"}

// Optional are node_exporter collectors a package may add: the hardware sensors, the .prom files
// a host's own scripts write (SMART, a watchdog), read from TextfileDir, and, since spec 087, the
// kernel's OOM kill counter (vmstat, limited to that one field) and its clock state (timex).
var Optional = []string{"hwmon", "textfile", "vmstat", "timex"}

// TextfileDir is where the textfile collector reads, node_exporter's usual directory on Debian, so
// scripts written for it keep working.
const TextfileDir = "/var/lib/node_exporter/textfile_collector"

// Paths are where the collectors read the system; empty fields keep node_exporter's defaults.
// Tests point them at fixture trees.
type Paths struct {
	Proc, Sys, Root string
	Textfile        string // empty means TextfileDir
}

// FailedUnits is the name of Epiak's own collector in a package's list.
const FailedUnits = "systemd_failed"

// Docker is the name of the container collector in a package's list (spec 081). It runs what
// SetDocker gave; without one it is skipped.
const Docker = "docker"

// System and Updates are the names of the collectors of internal/agent/system in a package's list
// (spec 087). They run what SetSystem gave; without one they are skipped.
const (
	System  = "system"
	Updates = "updates"
)

// Listeners and Firewall are the collectors of spec 087, part 2: the sockets the host listens on
// and its firewall's state and files. Their data goes to the server in Results; the collector
// says only whether it could read it. They run what SetPorts gave; without one they are skipped.
const (
	Listeners = agentproto.CollectorListeners
	Firewall  = agentproto.CollectorFirewall
)

// Known lists every collector this agent can run, the value of agentproto.HeaderCollectors: the
// server sends a package only these (spec 081).
func Known() []string {
	return slices.Concat(Essential, Optional, []string{FailedUnits, Docker, System, Updates, Listeners, Firewall})
}

// Collector gathers what the host's package names (spec 005, research R4): until the server sends
// one, the Essential set and the failed units, everything kept.
type Collector struct {
	log       *slog.Logger
	units     UnitLister
	container *containerCPU        // in a container, the CPU comes from its cgroup
	sealed    bool                 // in a container: the sensors are the host's, not ours (spec 013)
	docker    prometheus.Collector // the docker collector, whose state outlives every package applied
	system    prometheus.Collector // spec 087: kernel faults, reboot, shutdown
	updates   prometheus.Collector // spec 087: pending updates, counted in the background
	listeners prometheus.Collector // spec 087, part 2: listening sockets
	firewall  prometheus.Collector // spec 087, part 2: the firewall

	mu   sync.Mutex
	reg  *prometheus.Registry
	keep *keep.Set // nil keeps everything
}

// configured guards node_exporter's settings, which live in global flags: they are parsed once,
// and its collectors are created once per process.
var (
	configured  sync.Once
	configErr   error
	textfileDir string // the directory the textfile collector reads, set with the flags
)

// New returns a Collector. paths applies to the first Collector of the process only, because
// node_exporter keeps its settings and its collectors in package variables.
func New(log *slog.Logger, paths Paths, units UnitLister) (*Collector, error) {
	configured.Do(func() {
		var args []string
		if paths.Proc != "" {
			args = append(args, "--path.procfs="+paths.Proc)
			// netdev reads the interfaces over netlink by default, from the network namespace the
			// agent runs in, whatever procfs says. A procfs elsewhere (a host's /proc mounted into a
			// container, a fixture) must be read for the interfaces too, as every other collector does.
			if paths.Proc != "/proc" {
				args = append(args, "--no-collector.netdev.netlink")
			}
		}
		if paths.Sys != "" {
			args = append(args, "--path.sysfs="+paths.Sys)
		}
		if paths.Root != "" {
			args = append(args, "--path.rootfs="+paths.Root)
		}
		textfileDir = paths.Textfile
		if textfileDir == "" {
			textfileDir = TextfileDir
		}
		args = append(args, "--collector.textfile.directory="+textfileDir)
		// The kernel's OOM kill counter is all the package keeps of vmstat: the collector reads
		// no other field (spec 087, FR-001).
		args = append(args, "--collector.vmstat.fields=^oom_kill$")
		// Parsing applies the defaults to every flag the collectors read, the exclusions of
		// virtual filesystems and devices among them.
		_, configErr = kingpin.CommandLine.Parse(args)
	})
	if configErr != nil {
		return nil, fmt.Errorf("collect: node_exporter settings: %w", configErr)
	}
	c := &Collector{log: log, units: units, container: detectContainer(paths),
		sealed: inContainer(or(paths.Proc, "/proc"), or(paths.Root, "/"))}
	reg, err := c.registry(append(slices.Clone(Essential), FailedUnits))
	if err != nil {
		return nil, err
	}
	c.reg = reg
	return c, nil
}

// Sealed says whether the agent runs in a container, whose kernel is the node's.
func (c *Collector) Sealed() bool { return c.sealed }

// SetDocker gives the collector that runs when a package names Docker; call it before the first
// Apply.
func (c *Collector) SetDocker(d prometheus.Collector) { c.docker = d }

// SetSystem gives the collectors that run when a package names system and updates; call it
// before the first Apply.
func (c *Collector) SetSystem(system, updates prometheus.Collector) {
	c.system, c.updates = system, updates
}

// SetPorts gives the collectors that run when a package names listeners and firewall; call it
// before the first Apply.
func (c *Collector) SetPorts(listeners, firewall prometheus.Collector) {
	c.listeners, c.firewall = listeners, firewall
}

// registry builds the collectors named, node_exporter's and Epiak's own. A collector this agent
// does not know is skipped and logged, not refused (spec 081, FR-002): a server that does not
// strip it must not cost the host the rest of its package.
func (c *Collector) registry(names []string) (*prometheus.Registry, error) {
	reg := prometheus.NewRegistry()
	var node []string
	for _, n := range names {
		switch {
		case n == FailedUnits:
			if c.units != nil {
				if err := reg.Register(&failedUnits{list: c.units, log: c.log}); err != nil {
					return nil, fmt.Errorf("collect: %w", err)
				}
			}
		case n == "textfile":
			// A host with no textfile directory has nothing to read: the collector would log an
			// error every gather. The next package applied looks again.
			if _, err := os.Stat(textfileDir); err == nil {
				node = append(node, n)
			}
		case n == Docker, n == System, n == Updates, n == Listeners, n == Firewall:
			own := map[string]prometheus.Collector{Docker: c.docker, System: c.system, Updates: c.updates,
				Listeners: c.listeners, Firewall: c.firewall}[n]
			if own != nil {
				if err := reg.Register(own); err != nil {
					return nil, fmt.Errorf("collect: %w", err)
				}
			}
		case slices.Contains(Essential, n), slices.Contains(Optional, n):
			node = append(node, n)
		default:
			c.log.Warn("skipping a collector this agent does not know", "collector", n)
		}
	}
	if len(node) > 0 {
		// node_exporter keeps one instance per collector, so a new set reuses them.
		nc, err := collector.NewNodeCollector(c.log.With("component", "node_exporter"), node...)
		if err != nil {
			return nil, fmt.Errorf("collect: %w", err)
		}
		if err := reg.Register(nc); err != nil {
			return nil, fmt.Errorf("collect: %w", err)
		}
	}
	return reg, nil
}

// Apply makes the agent run the package's collectors and keep only its series, from the next
// gather on, without a restart (FR-007). On an error nothing changes.
func (c *Collector) Apply(p agentproto.Package) error {
	rules := make([]keep.Rule, len(p.Keep))
	for i, r := range p.Keep {
		rules[i] = keep.Rule{Name: r.Name, Match: r.Match, Drop: r.Drop}
	}
	set, err := keep.Compile(rules)
	if err != nil {
		return err
	}
	reg, err := c.registry(p.Collectors)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.reg, c.keep = reg, set
	c.mu.Unlock()
	return nil
}

// Gather runs every collector once. A collector that fails is reported by node_exporter's own
// node_scrape_collector_success series; Gather fails only when nothing could be gathered.
func (c *Collector) Gather() ([]*dto.MetricFamily, error) {
	c.mu.Lock()
	reg, set := c.reg, c.keep
	c.mu.Unlock()
	mfs, err := reg.Gather()
	if err != nil && len(mfs) == 0 {
		return nil, fmt.Errorf("collect: %w", err)
	}
	if c.container != nil {
		mfs = c.container.replace(mfs)
	}
	if c.sealed {
		mfs = withoutHostKernel(withoutSensors(mfs))
	}
	if set != nil {
		mfs = kept(mfs, set)
	}
	return mfs, nil
}

// kept drops, series by series, what the package does not keep (ADR-0008).
func kept(mfs []*dto.MetricFamily, set *keep.Set) []*dto.MetricFamily {
	out := mfs[:0]
	for _, mf := range mfs {
		ms := mf.Metric[:0]
		for _, m := range mf.GetMetric() {
			labels := m.GetLabel()
			label := func(name string) string {
				for _, l := range labels {
					if l.GetName() == name {
						return l.GetValue()
					}
				}
				return ""
			}
			if set.Keep(mf.GetName(), label) {
				ms = append(ms, m)
			}
		}
		if len(ms) > 0 {
			mf.Metric = ms
			out = append(out, mf)
		}
	}
	return out
}

// UnitLister lists the systemd units in state failed.
type UnitLister interface {
	FailedUnits(ctx context.Context) ([]string, error)
}

// TaskLister lists the failed units a timer starts, which a UnitLister that has it leaves out of
// FailedUnits.
type TaskLister interface {
	FailedTasks(ctx context.Context) ([]string, error)
}

var (
	unitFailedDesc = prometheus.NewDesc("epiak_systemd_unit_failed", "A systemd unit in state failed (1); absent when none fails.",
		[]string{"unit"}, nil)
	taskFailedDesc = prometheus.NewDesc("epiak_systemd_task_failed", "A systemd unit a timer starts, in state failed (1); absent when none fails.",
		[]string{"unit"}, nil)
	systemdUpDesc = prometheus.NewDesc("epiak_systemd_up", "Whether systemd could be asked for failed units.", nil, nil)
)

// failedUnits emits one series per failed unit and none in the normal case (research R8), so
// a host with hundreds of units costs nothing until one fails.
type failedUnits struct {
	list UnitLister
	log  *slog.Logger
}

func (f *failedUnits) Describe(ch chan<- *prometheus.Desc) {
	ch <- unitFailedDesc
	ch <- taskFailedDesc
	ch <- systemdUpDesc
}

func (f *failedUnits) Collect(ch chan<- prometheus.Metric) {
	units, err := f.list.FailedUnits(context.Background())
	if err != nil {
		if !errors.Is(err, ErrNoSystemd) {
			f.log.Warn("asking systemd for failed units failed", "err", err)
		}
		ch <- prometheus.MustNewConstMetric(systemdUpDesc, prometheus.GaugeValue, 0)
		return
	}
	ch <- prometheus.MustNewConstMetric(systemdUpDesc, prometheus.GaugeValue, 1)
	for _, u := range units {
		if healthcheckUnit.MatchString(u) {
			continue
		}
		ch <- prometheus.MustNewConstMetric(unitFailedDesc, prometheus.GaugeValue, 1, u)
	}
	if t, ok := f.list.(TaskLister); ok {
		tasks, _ := t.FailedTasks(context.Background()) // an error was said above, by the same listing
		for _, u := range tasks {
			ch <- prometheus.MustNewConstMetric(taskFailedDesc, prometheus.GaugeValue, 1, u)
		}
	}
}

// healthcheckUnit is the transient unit Podman runs a container's healthcheck in, named after the
// container's id and a run: "<64 hex>-<16 hex>.service". A healthcheck that fails leaves it in
// state failed, which says nothing the container's own "unhealthy" does not say better; it is not
// a service of the host.
var healthcheckUnit = regexp.MustCompile(`^[0-9a-f]{64}-[0-9a-f]+\.service$`)

// ErrNoSystemd means the host has no systemd to ask.
var ErrNoSystemd = errors.New("collect: systemd is not available")
