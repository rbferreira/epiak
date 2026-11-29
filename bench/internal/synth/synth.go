// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package synth generates the metrics of one simulated host for the resource benchmark
// (ADR-0011): about 217 series shaped like the Essential package measured in the storage
// prototype. The load generator serves them for scraping. The agent simulator sends, by
// remote-write, the series a package keeps on the lab VM instead (Shape, spec 005 research R12).
// Every value is synthetic; no real environment is involved.
package synth

import (
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Series families of one host, by count: 32 CPU counters, 20 memory gauges, 20 filesystem gauges,
// 15 disk counters, 16 network counters, 6 load and time gauges, 6 pressure counters and 102
// systemd failed-unit flags: 217 series.
var (
	cpuModes   = []string{"idle", "user", "system", "iowait", "irq", "softirq", "steal", "nice"}
	memNames   = []string{"MemTotal", "MemFree", "MemAvailable", "Buffers", "Cached", "SwapTotal", "SwapFree", "Active", "Inactive", "Dirty", "Writeback", "Mapped", "Shmem", "Slab", "SReclaimable", "SUnreclaim", "KernelStack", "PageTables", "Committed_AS", "HugePages_Total"}
	mounts     = []string{"/", "/boot", "/var", "/home"}
	disks      = []string{"sda", "sdb", "nvme0n1"}
	diskStats  = []string{"reads_completed", "writes_completed", "read_bytes", "written_bytes", "io_time_seconds"}
	ifaces     = []string{"eth0", "eth1"}
	netStats   = []string{"receive_bytes", "transmit_bytes", "receive_packets", "transmit_packets", "receive_errs", "transmit_errs", "receive_drop", "transmit_drop"}
	pressures  = []string{"cpu_waiting", "io_waiting", "io_stalled", "memory_waiting", "memory_stalled", "irq_stalled"}
	systemdNum = 102
)

// Sample is one series of a host at one time.
type Sample struct {
	Name   string
	Labels [][2]string // name and value, sorted by name
	Value  float64
}

// seed gives each host and series its own, stable variation.
func seed(parts ...string) float64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
	}
	return float64(h.Sum64()%10000) / 10000
}

// counter grows at a host-specific rate since a fixed origin, like a real counter.
func counter(now float64, s float64) float64 { return math.Floor((now - 1.7e9) * (1 + 50*s)) }

// gauge moves slowly around a host-specific level.
func gauge(now, s, scale float64) float64 {
	return math.Round(scale * (0.5 + 0.3*math.Sin(now/600+s*6) + 0.1*s))
}

// Host returns the series of host n at now, in Unix seconds.
func Host(n int, now float64) []Sample {
	h := strconv.Itoa(n)
	out := make([]Sample, 0, 217)
	add := func(name string, v float64, labels ...[2]string) {
		out = append(out, Sample{Name: name, Labels: labels, Value: v})
	}
	for c := range 4 {
		for _, m := range cpuModes {
			add("node_cpu_seconds_total", counter(now, seed(h, "cpu", m))/100, [2]string{"cpu", strconv.Itoa(c)}, [2]string{"mode", m})
		}
	}
	for _, m := range memNames {
		add("node_memory_"+m+"_bytes", gauge(now, seed(h, m), 8e9))
	}
	for _, mp := range mounts {
		for _, f := range []string{"size_bytes", "free_bytes", "avail_bytes", "files", "files_free"} {
			add("node_filesystem_"+f, gauge(now, seed(h, mp, f), 1e11),
				[2]string{"device", "/dev/sda1"}, [2]string{"fstype", "ext4"}, [2]string{"mountpoint", mp})
		}
	}
	for _, d := range disks {
		for _, st := range diskStats {
			add("node_disk_"+st+"_total", counter(now, seed(h, d, st)), [2]string{"device", d})
		}
	}
	for _, i := range ifaces {
		for _, st := range netStats {
			add("node_network_"+st+"_total", counter(now, seed(h, i, st)), [2]string{"device", i})
		}
	}
	for _, g := range []string{"load1", "load5", "load15"} {
		add("node_"+g, gauge(now, seed(h, g), 4))
	}
	add("node_boot_time_seconds", 1.7e9+seed(h)*1e6)
	add("node_time_seconds", now)
	add("node_procs_running", gauge(now, seed(h, "procs"), 20))
	for _, p := range pressures {
		add("node_pressure_"+p+"_seconds_total", counter(now, seed(h, p))/1000)
	}
	for u := range systemdNum {
		add("node_systemd_unit_state", 0, [2]string{"name", fmt.Sprintf("unit-%d.service", u)}, [2]string{"state", "failed"})
	}
	return out
}

// Text writes samples in the Prometheus text exposition format.
func Text(w io.Writer, samples []Sample) {
	var b strings.Builder
	for _, s := range samples {
		b.WriteString(s.Name)
		if len(s.Labels) > 0 {
			b.WriteByte('{')
			for i, l := range s.Labels {
				if i > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, "%s=%q", l[0], l[1])
			}
			b.WriteByte('}')
		}
		fmt.Fprintf(&b, " %g\n", s.Value)
	}
	_, _ = io.WriteString(w, b.String())
}

// Shape is the series of a host as a package keeps them, from lines such as
// node_cpu_seconds_total{cpu="0",mode="idle"} (packages.Package.LabSeries).
type Shape struct {
	series []Sample
	// Counters is how many of the series are counters, for the disk projection.
	Counters int
}

var shapeLabel = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="([^"]*)"`)

// NewShape parses lines into a shape. A name ending in _total is a counter, anything else a gauge.
func NewShape(lines []string) Shape {
	var s Shape
	for _, line := range lines {
		name, rest, _ := strings.Cut(line, "{")
		smp := Sample{Name: name}
		for _, m := range shapeLabel.FindAllStringSubmatch(rest, -1) {
			smp.Labels = append(smp.Labels, [2]string{m[1], m[2]})
		}
		slices.SortFunc(smp.Labels, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
		if strings.HasSuffix(name, "_total") {
			s.Counters++
		}
		s.series = append(s.series, smp)
	}
	return s
}

// Len is the number of series per host.
func (s Shape) Len() int { return len(s.series) }

// Host returns the series of host n at now, in Unix seconds, with the shape's names and labels.
func (s Shape) Host(n int, now float64) []Sample {
	h := strconv.Itoa(n)
	out := make([]Sample, len(s.series))
	for i, smp := range s.series {
		sd := seed(h, strconv.Itoa(i))
		switch {
		case strings.HasSuffix(smp.Name, "_total"):
			smp.Value = counter(now, sd)
		case smp.Name == "node_boot_time_seconds":
			smp.Value = 1.7e9 + sd*1e6
		case smp.Name == "node_time_seconds":
			smp.Value = now
		default:
			smp.Value = gauge(now, sd, 1e9)
		}
		out[i] = smp
	}
	return out
}
