// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/query"
)

// readerNames are the metrics a reader (not an agent) writes: its source file names them.
func readerNames(t *testing.T, file string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?:add|family)\("([a-z_]+)"`).FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
	}
	if len(out) == 0 {
		t.Fatalf("%s: no series names found", file)
	}
	return out
}

// selectors lists the vector selectors of a chart's or threshold's expression.
func selectors(t *testing.T, expr string) []query.Selector {
	t.Helper()
	out, err := query.Selectors(strings.NewReplacer(`"$host"`, `"x"`, `"$container"`, `"x"`, "$window", "5m").Replace(expr))
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return out
}

// keptBy says whether some keep rule of p can keep the series the selector asks for: its name
// matches, and every label the selector pins to a value is one the rule lets through. A label the
// selector leaves free is not judged (a rule that keeps only some services still serves a chart of
// all of them).
func keptBy(p *Package, sel query.Selector) bool {
	whole := func(pattern string) *regexp.Regexp { return regexp.MustCompile(`\A(?:` + pattern + `)\z`) }
	for _, r := range p.Keep {
		if !whole(r.Name).MatchString(sel.Name) {
			continue
		}
		ok := true
		for k, pat := range r.Match {
			if v, pinned := sel.Equals[k]; pinned && !whole(pat).MatchString(v) {
				ok = false
			}
		}
		for k, pat := range r.Drop {
			if v, pinned := sel.Equals[k]; pinned && whole(pat).MatchString(v) {
				ok = false
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func loadSet(t *testing.T) *Set {
	t.Helper()
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// Every chart reads only what its package's source writes: the keep rules for a host package, the
// reader's own series for Proxmox VE and Coolify (spec 031), the plugin's for a plugin package
// (spec 074). A chart on a metric nobody sends is
// an empty card for ever; a chart on a metric the keep rules drop is empty on a host with a package.
func TestEveryChartReadsWhatIsKept(t *testing.T) {
	set := loadSet(t)
	readers := map[string]map[string]bool{
		SourceProxmox: readerNames(t, "../proxmox/series.go"),
		SourceCoolify: readerNames(t, "../coolify/series.go"),
	}
	for _, p := range set.All() {
		if p.Source == SourcePlugin && readers["plugin:"+p.Plugin] == nil {
			readers["plugin:"+p.Plugin] = readerNames(t, "../../plugins/"+p.Plugin+"/read.go")
		}
		source := p.Source
		if source == SourcePlugin {
			source = "plugin:" + p.Plugin
		}
		for _, c := range p.Charts {
			for _, sr := range c.Series {
				for _, sel := range selectors(t, sr.Expr) {
					if p.Source == SourceHost {
						if !keptBy(p, sel) {
							t.Errorf("%s chart %s reads %s%v, which the package does not keep", p.ID, c.ID, sel.Name, sel.Equals)
						}
					} else if !readers[source][sel.Name] {
						t.Errorf("%s chart %s reads %s, which the %s reader does not write", p.ID, c.ID, sel.Name, p.Source)
					}
				}
			}
		}
	}
}

// What a package keeps is charted or read by a threshold, or named here with the reason it is not
// (spec 031, assumptions): the maintainer's complaint was storing 60 names and showing 12.
func TestWhatIsKeptIsShown(t *testing.T) {
	set := loadSet(t)
	exempt := map[string]string{
		"node_scrape_collector_success":      "bookkeeping of the collectors",
		"node_textfile_scrape_error":         "bookkeeping of the textfile collector",
		"nic_watchdog_.*":                    "a host's own watchdog, listed in the all-metrics view",
		"windows_os_info":                    "a label carrier, decides the package",
		"windows_exporter_collector_success": "bookkeeping of the exporter",
	}
	for _, p := range set.All() {
		if p.Source != SourceHost {
			continue
		}
		read := map[string]bool{}
		for _, c := range p.Charts {
			for _, sr := range c.Series {
				for _, s := range selectors(t, sr.Expr) {
					read[s.Name] = true
				}
			}
		}
		for _, th := range p.Thresholds {
			for _, s := range selectors(t, th.Expr) {
				read[s.Name] = true
			}
		}
		for _, r := range p.Keep {
			if exempt[r.Name] != "" {
				continue
			}
			re := regexp.MustCompile(`\A(?:` + r.Name + `)\z`)
			ok := false
			for n := range read {
				ok = ok || re.MatchString(n)
			}
			if !ok {
				t.Errorf("%s keeps %q but no chart or threshold reads it", p.ID, r.Name)
			}
		}
	}
	// The names the issue listed, one by one: a keep rule with alternatives is satisfied by one
	// of them, which the loop above cannot tell.
	for pkg, names := range map[string][]string{
		Linux: {"node_memory_SwapFree_bytes", "node_memory_SwapTotal_bytes", "node_memory_Buffers_bytes", "node_memory_Cached_bytes", "node_memory_MemFree_bytes",
			"node_filesystem_files", "node_filesystem_files_free", "node_disk_io_time_seconds_total", "node_disk_reads_completed_total", "node_disk_writes_completed_total",
			"node_disk_temperature_celsius", "node_disk_reallocated_sectors", "node_disk_crc_errors_total",
			"node_network_receive_errs_total", "node_network_transmit_errs_total", "node_network_receive_drop_total", "node_network_transmit_drop_total",
			"node_pressure_cpu_waiting_seconds_total", "node_pressure_io_waiting_seconds_total", "node_pressure_io_stalled_seconds_total",
			"node_pressure_memory_waiting_seconds_total", "node_pressure_memory_stalled_seconds_total", "node_procs_running", "node_procs_blocked", "node_boot_time_seconds"},
		Windows: {"windows_logical_disk_idle_seconds_total", "windows_net_packets_received_errors_total", "windows_net_packets_outbound_errors_total",
			"windows_net_packets_received_discarded_total", "windows_net_packets_outbound_discarded_total", "windows_system_processor_queue_length", "windows_system_boot_time_timestamp"},
		"proxmox": {"pve_uptime_seconds", "pve_up", "pve_guest_last_backup_timestamp_seconds"},
	} {
		p := set.Get(pkg)
		read := map[string]bool{}
		for _, c := range p.Charts {
			for _, sr := range c.Series {
				for _, s := range selectors(t, sr.Expr) {
					read[s.Name] = true
				}
			}
		}
		for _, n := range names {
			if !read[n] {
				t.Errorf("%s: no chart reads %s", pkg, n)
			}
		}
	}
}

// The expressions are written the way the neighbours are: rates over $window (the client picks the
// window that suits the step), and a ratio built from a rate clamped, since the first scrape after
// a counter reset or an irregular interval can overshoot.
func TestChartExpressionsAreWellFormed(t *testing.T) {
	fixed := regexp.MustCompile(`\[[0-9]+[smhdwy]\]`)
	for _, p := range loadSet(t).All() {
		for _, c := range p.Charts {
			for _, sr := range c.Series {
				if fixed.MatchString(sr.Expr) {
					t.Errorf("%s chart %s has a fixed range: %s", p.ID, c.ID, sr.Expr)
				}
				if strings.Contains(sr.Expr, "rate(") && !strings.Contains(sr.Expr, "[$window]") {
					t.Errorf("%s chart %s: a rate without $window: %s", p.ID, c.ID, sr.Expr)
				}
				if c.Unit == "ratio" && strings.Contains(sr.Expr, "rate(") && !strings.Contains(sr.Expr, "clamp(") {
					t.Errorf("%s chart %s: a ratio from a rate is not clamped: %s", p.ID, c.ID, sr.Expr)
				}
				if !strings.Contains(sr.Expr, `"$host"`) {
					t.Errorf("%s chart %s: not limited to the host: %s", p.ID, c.ID, sr.Expr)
				}
				if (c.For == ForContainer) != strings.Contains(sr.Expr, `"$container"`) {
					t.Errorf("%s chart %s: a chart for a container, and only it, names $container: %s", p.ID, c.ID, sr.Expr)
				}
			}
		}
	}
}

// Every chart, series label and section is titled in both catalogs of the UI.
func TestChartsAreTitled(t *testing.T) {
	cats := map[string]map[string]any{}
	for _, lang := range []string{"en", "pt-BR"} {
		b, err := os.ReadFile("../../web/app/src/locales/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		cats[lang] = m
	}
	for lang, cat := range cats {
		for _, g := range Groups {
			if _, ok := cat["host.group."+g]; !ok {
				t.Errorf("%s: host.group.%s missing", lang, g)
			}
		}
		for _, p := range loadSet(t).All() {
			for _, c := range p.Charts {
				if c.Group != "" && !slices.Contains(Groups, c.Group) {
					t.Errorf("%s chart %s: group %q", p.ID, c.ID, c.Group)
				}
				if _, ok := cat["chart.host."+c.ID]; !ok {
					t.Errorf("%s: chart.host.%s missing", lang, c.ID)
				}
				for _, sr := range c.Series {
					if _, ok := cat["chart.series."+sr.Label]; sr.Label != "" && !ok {
						t.Errorf("%s: chart.series.%s missing", lang, sr.Label)
					}
				}
			}
		}
	}
}

// A Linux host's page has the four sections, and the host packages' groups make sense.
func TestLinuxChartsHaveAllSections(t *testing.T) {
	seen := map[string]int{}
	for _, c := range loadSet(t).Get(Linux).Charts {
		g := c.Group
		if g == "" {
			g = "overview"
		}
		seen[g]++
	}
	for _, g := range Groups {
		if seen[g] == 0 {
			t.Errorf("linux has no chart in %s", g)
		}
	}
}
