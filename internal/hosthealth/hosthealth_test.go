// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hosthealth

import (
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/oomwhere"
)

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func s(v float64, kv ...string) Sample {
	l := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		l[kv[i]] = kv[i+1]
	}
	return Sample{Labels: l, Value: v}
}

func src(pairs ...string) []Sample {
	var out []Sample
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, s(1, "source", pairs[i], "state", pairs[i+1]))
	}
	return out
}

// A healthy host with a current agent: every item ok, nothing to look at.
func healthy() Input {
	on := true
	return Input{Now: now, Linux: true, Agent: &AgentFact{Version: "0.1.0", Connected: true}, OOM24h: ptr(0),
		Listeners: &PortsFact{Listening: 3, Loopback: 2, Probe: true},
		Firewall:  &FirewallFact{Active: &on, ProtectedOnce: true, Files: 4},
		Series: map[string][]Sample{
			"node_boot_time_seconds":                {s(float64(now.Add(-41 * 24 * time.Hour).Unix()))},
			"epiak_last_shutdown_clean":             {s(1)},
			"node_vmstat_oom_kill":                  {s(3)},
			"node_timex_sync_status":                {s(1)},
			"epiak_updates_pending":                 {s(12, "kind", "all"), s(3, "kind", "security")},
			"epiak_updates_lists_timestamp_seconds": {s(float64(now.Add(-26 * time.Hour).Unix()))},
			"epiak_reboot_required":                 {s(0)},
			"node_memory_SwapTotal_bytes":           {s(2e9)},
			"node_memory_SwapFree_bytes":            {s(1.92e9)},
			"epiak_system_source":                   src("taint", "ok", "reboot_required", "ok", "shutdown", "ok", "updates", "ok", "listeners", "ok", "firewall", "ok"),
		}}
}

func ptr(f float64) *float64 { return &f }

func byID(h Health) map[string]Item {
	out := map[string]Item{}
	for _, it := range h.Items {
		out[it.ID] = it
	}
	return out
}

func ids(h Health) []string {
	var out []string
	for _, it := range h.Items {
		out = append(out, it.ID)
	}
	return out
}

func TestAHealthyHost(t *testing.T) {
	h := Build(healthy())
	if want := []string{"agent", "boot", "oom", "kernel", "clock", "updates", "reboot_required", "swap", "ports", "firewall"}; !slices.Equal(ids(h), want) {
		t.Fatalf("items %v, want %v", ids(h), want)
	}
	if h.Attention != 0 || h.Unknown != 0 {
		t.Errorf("verdict %d to look at, %d unknown", h.Attention, h.Unknown)
	}
	it := byID(h)
	if it["boot"].Value["shutdown"] != "clean" || it["boot"].Value["uptime_s"] != int64(41*24*3600) || it["boot"].Chart != "uptime" {
		t.Errorf("boot %+v", it["boot"])
	}
	// Twelve pending updates are a fact, not a problem.
	if it["updates"].State != Note || it["updates"].Value["pending"] != 12.0 || it["updates"].Value["security"] != 3.0 || it["updates"].Value["lists_age_s"] != int64(26*3600) {
		t.Errorf("updates %+v", it["updates"])
	}
	if used := it["swap"].Value["used_percent"].(float64); used < 3.9 || used > 4.1 || it["swap"].Chart != "swap" {
		t.Errorf("swap %+v", it["swap"])
	}
}

// An open incident of an item's rule makes it need someone, with its severity and a link; the worst
// of two rules wins.
func TestOpenIncidentsMakeAnItemNeedSomeone(t *testing.T) {
	in := healthy()
	in.OOM24h = ptr(4)
	in.Open = map[string]Open{"oom_kill": {ID: 7, Severity: "medium"}, "oom_kill_many": {ID: 9, Severity: "critical"}, "security_updates": {ID: 11, Severity: "info"}}
	h := Build(in)
	it := byID(h)
	if it["oom"].State != Attention || it["oom"].Severity != "critical" || it["oom"].Incident != 9 || it["oom"].Value["kills_24h"] != 4.0 {
		t.Errorf("oom %+v", it["oom"])
	}
	if it["updates"].State != Attention || it["updates"].Severity != "info" || it["updates"].Incident != 11 {
		t.Errorf("updates %+v", it["updates"])
	}
	if h.Attention != 2 {
		t.Errorf("%d to look at", h.Attention)
	}
}

// The out-of-memory item says where the latest kill happened (issue #329).
func TestOOMItemSaysWhereTheLastKillHappened(t *testing.T) {
	in := healthy()
	in.OOM24h = ptr(8)
	in.OOMLast = &oomwhere.Kill{Scope: oomwhere.ScopeCgroup, Process: "notes-server", Kind: oomwhere.KindLXC, Ref: "117", Name: "notes"}
	v := byID(Build(in))["oom"].Value
	if v["last_scope"] != "cgroup" || v["last_process"] != "notes-server" || v["last_place_kind"] != "lxc" || v["last_place"] != "notes" || v["last_place_named"] != true {
		t.Errorf("%v", v)
	}
	in.OOMLast = &oomwhere.Kill{Scope: oomwhere.ScopeHost, Process: "java"}
	v = byID(Build(in))["oom"].Value
	if v["last_scope"] != "host" || v["last_process"] != "java" || v["last_place"] != nil {
		t.Errorf("%v", v)
	}
	in.OOM24h = ptr(0)
	if v := byID(Build(in))["oom"].Value; v["last_scope"] != nil {
		t.Errorf("no kills, no last one: %v", v)
	}
}

// A bad fact with no incident open (the rule is off, or it is still inside its wait) is a note.
func TestABadFactWithNoIncidentIsANote(t *testing.T) {
	in := healthy()
	in.OOM24h = ptr(2)
	in.Series["node_timex_sync_status"] = []Sample{s(0)}
	in.Series["epiak_kernel_taint"] = []Sample{s(1, "flag", "warning"), s(1, "flag", "oops")}
	h := Build(in)
	it := byID(h)
	for _, id := range []string{"oom", "clock", "kernel"} {
		if it[id].State != Note {
			t.Errorf("%s is %s", id, it[id].State)
		}
	}
	if !slices.Equal(it["kernel"].Value["flags"].([]string), []string{"oops", "warning"}) {
		t.Errorf("flags %v", it["kernel"].Value["flags"])
	}
	if h.Attention != 0 {
		t.Errorf("%d to look at", h.Attention)
	}
}

// What cannot be read is unknown, with the reason: never ok.
func TestUnknownSaysWhy(t *testing.T) {
	in := healthy()
	in.Series["epiak_system_source"] = src("taint", "error", "reboot_required", "unsupported", "shutdown", "ok", "updates", "unsupported")
	delete(in.Series, "epiak_reboot_required")
	delete(in.Series, "epiak_updates_pending")
	h := Build(in)
	it := byID(h)
	for id, why := range map[string]string{"kernel": WhyUnreadable, "reboot_required": WhyNoMarker, "updates": WhyUnsupported} {
		if it[id].State != Unknown || it[id].Why != why {
			t.Errorf("%s: %+v, want unknown %s", id, it[id], why)
		}
	}
	if h.Unknown != 3 || h.Attention != 0 {
		t.Errorf("verdict %d unknown, %d to look at", h.Unknown, h.Attention)
	}
}

// An agent from before the signals sends no source series: its items are unknown, and the ones the
// node_exporter collectors would have given are unknown too, not ok.
func TestAnOldAgent(t *testing.T) {
	in := Input{Now: now, Linux: true, Agent: &AgentFact{Version: "0.0.30", Connected: true, Behind: true},
		Series: map[string][]Sample{"node_boot_time_seconds": {s(float64(now.Add(-time.Hour).Unix()))}}}
	h := Build(in)
	it := byID(h)
	for _, id := range []string{"oom", "kernel", "clock", "updates", "reboot_required", "ports", "firewall"} {
		if it[id].State != Unknown || it[id].Why != WhyAgentOld {
			t.Errorf("%s: %+v", id, it[id])
		}
	}
	if it["boot"].Value["shutdown"] != "unknown" || it["boot"].Value["shutdown_why"] != WhyAgentOld || it["agent"].State != Note {
		t.Errorf("boot %+v agent %+v", it["boot"], it["agent"])
	}
	// Another package: the agent is current, the package does not collect them.
	in.Linux = false
	if got := byID(Build(in))["oom"].Why; got != WhyNotCollected {
		t.Errorf("another package: %s", got)
	}
}

// A container's kernel is the node's: its items are left out, not unknown; the container's own
// reboot marker and updates stay.
func TestAContainerLeavesOutTheNodesKernel(t *testing.T) {
	in := healthy()
	in.Series["epiak_system_source"] = src("host_kernel", "container", "reboot_required", "ok", "updates", "ok", "listeners", "ok", "firewall", "container")
	delete(in.Series, "node_vmstat_oom_kill")
	delete(in.Series, "node_timex_sync_status")
	delete(in.Series, "epiak_last_shutdown_clean")
	in.OOM24h = nil
	h := Build(in)
	if want := []string{"agent", "boot", "updates", "reboot_required", "swap", "ports"}; !slices.Equal(ids(h), want) {
		t.Errorf("items %v, want %v", ids(h), want)
	}
}

// A host with no agent shows what its other sources give, or nothing.
func TestNoAgent(t *testing.T) {
	if h := Build(Input{Now: now}); len(h.Items) != 0 || h.Attention != 0 {
		t.Errorf("nothing known: %+v", h)
	}
	h := Build(Input{Now: now, Series: map[string][]Sample{
		"node_boot_time_seconds": {s(float64(now.Add(-2 * time.Hour).Unix()))},
		"node_timex_sync_status": {s(1)},
	}})
	if want := []string{"boot", "clock"}; !slices.Equal(ids(h), want) {
		t.Errorf("items %v, want %v", ids(h), want)
	}
	if byID(h)["boot"].Value["shutdown_why"] != "no_agent" {
		t.Errorf("boot %+v", byID(h)["boot"])
	}
}

func TestAnUnreachableAgentAndAnUnreadableBootTime(t *testing.T) {
	in := healthy()
	in.Agent.Connected = false
	in.Open = map[string]Open{"agent": {ID: 5, Severity: "high"}}
	if it := byID(Build(in))["agent"]; it.State != Attention || it.Incident != 5 || it.Severity != "high" {
		t.Errorf("%+v", it)
	}
	delete(in.Series, "node_boot_time_seconds")
	if it := byID(Build(in))["boot"]; it.State != Unknown || it.Why != WhyUnreadable {
		t.Errorf("%+v", it)
	}
}

func TestUncleanRebootIsTheBootItemsIncident(t *testing.T) {
	in := healthy()
	in.Series["epiak_last_shutdown_clean"] = []Sample{s(0)}
	in.Open = map[string]Open{"reboot_unclean": {ID: 3, Severity: "critical"}}
	it := byID(Build(in))["boot"]
	if it.State != Attention || it.Value["shutdown"] != "unclean" || it.Incident != 3 {
		t.Errorf("%+v", it)
	}
}

func TestRebootRequiredCarriesSince(t *testing.T) {
	in := healthy()
	since := now.Add(-9 * 24 * time.Hour)
	in.Series["epiak_reboot_required"] = []Sample{s(1)}
	in.Series["epiak_reboot_required_since_timestamp_seconds"] = []Sample{s(float64(since.Unix()))}
	in.Open = map[string]Open{"reboot_required": {ID: 8, Severity: "info"}}
	it := byID(Build(in))["reboot_required"]
	if it.State != Attention || it.Since == nil || !it.Since.Equal(since) || it.Value["required"] != true {
		t.Errorf("%+v", it)
	}
}

func TestNoSwapIsAFactNotAProblem(t *testing.T) {
	in := healthy()
	in.Series["node_memory_SwapTotal_bytes"] = []Sample{s(0)}
	it := byID(Build(in))["swap"]
	if it.State != OK || it.Value["total_bytes"] != 0.0 || it.Value["used_percent"] != nil {
		t.Errorf("%+v", it)
	}
}

// Right after a boot the counter has one sample, so its increase over 24 hours does not exist:
// that is unknown, never "none in the last 24 hours".
func TestAnUnknownKillCountIsNotZero(t *testing.T) {
	in := healthy()
	in.OOM24h = nil
	it := byID(Build(in))["oom"]
	if it.State != Unknown || it.Why != WhyBaseline || it.Value != nil {
		t.Errorf("oom with no count: %+v", it)
	}
	in.OOM24h = ptr(0)
	if it := byID(Build(in))["oom"]; it.State != OK || it.Value["kills_24h"] != 0.0 {
		t.Errorf("oom with a real zero: %+v", it)
	}
}

// Ports: a new port is a note; the rule's incident makes it need someone; no list yet is unknown
// with its reason; an unreadable table is unknown, not "nothing listens".
func TestPortsItem(t *testing.T) {
	in := healthy()
	in.Listeners = &PortsFact{Listening: 4, Loopback: 1, New: 2, Exposed: 1, UDP: 1, Probe: true}
	it := byID(Build(in))["ports"]
	if it.State != Note || it.Value["listening"] != 4 || it.Value["new"] != 2 || it.Value["exposed"] != 1 || it.Value["loopback"] != 1 || it.Value["udp"] != 1 {
		t.Errorf("new ports: %+v", it)
	}
	in.Open = map[string]Open{"port_exposed": {ID: 12, Severity: "medium"}}
	h := Build(in)
	if it := byID(h)["ports"]; it.State != Attention || it.Incident != 12 || it.Severity != "medium" || h.Attention != 1 {
		t.Errorf("with the incident: %+v (attention %d)", it, h.Attention)
	}
	in = healthy()
	in.Listeners = &PortsFact{Listening: 1, Probe: true}
	if it := byID(Build(in))["ports"]; it.State != OK {
		t.Errorf("a host with a port that was there before: %+v", it)
	}
	in = healthy()
	in.Listeners = nil
	in.Series["epiak_system_source"] = src("taint", "ok", "listeners", "ok", "firewall", "ok")
	if it := byID(Build(in))["ports"]; it.State != Unknown || it.Why != WhyBaseline {
		t.Errorf("no list yet: %+v", it)
	}
	in.Series["epiak_system_source"] = src("taint", "ok", "listeners", "error", "firewall", "ok")
	if it := byID(Build(in))["ports"]; it.State != Unknown || it.Why != WhyUnreadable {
		t.Errorf("unreadable: %+v", it)
	}
	in.Agent.Behind = true
	in.Series["epiak_system_source"] = src("taint", "ok")
	if it := byID(Build(in))["ports"]; it.Why != WhyAgentOld {
		t.Errorf("an agent behind that does not send the source: %+v", it)
	}
	in.Linux = false
	if it := byID(Build(in))["ports"]; it.Why != WhyNotCollected {
		t.Errorf("another package: %+v", it)
	}
}

func TestFirewallItem(t *testing.T) {
	off := false
	in := healthy()
	in.Firewall = &FirewallFact{Active: &off, ProtectedOnce: true, Files: 3, Reduced: []string{"service_stopped"}}
	in.Open = map[string]Open{"firewall_reduced": {ID: 20, Severity: "medium"}, "firewall_changed": {ID: 21, Severity: "info"}}
	it := byID(Build(in))["firewall"]
	if it.State != Attention || it.Severity != "medium" || it.Incident != 20 || it.Value["active"] != false || it.Value["reduced"].([]string)[0] != "service_stopped" {
		t.Errorf("reduced: %+v", it)
	}
	in.Open = nil
	if it := byID(Build(in))["firewall"]; it.State != Note {
		t.Errorf("stopped with no incident (the rule is off): %+v", it)
	}
	changed := now.Add(-time.Hour)
	on := true
	in.Firewall = &FirewallFact{Active: &on, ProtectedOnce: true, Files: 3, ChangedAt: &changed}
	if it := byID(Build(in))["firewall"]; it.State != OK || it.Since == nil || !it.Since.Equal(changed) || it.Value["active"] != true {
		t.Errorf("running, changed an hour ago: %+v", it)
	}
	// A report with no service to tell by and no file: nothing to say, and it says so.
	in.Firewall = &FirewallFact{}
	if it := byID(Build(in))["firewall"]; it.State != Unknown || it.Why != WhyNoService {
		t.Errorf("no service: %+v", it)
	}
	// Files and no service: the state is not known, but the files are a fact.
	in.Firewall = &FirewallFact{Files: 2}
	if it := byID(Build(in))["firewall"]; it.State != Note || it.Value["active"] != nil || it.Value["files"] != 2 {
		t.Errorf("files only: %+v", it)
	}
	// A container's firewall is its node's: left out.
	in.Series["epiak_system_source"] = src("taint", "ok", "listeners", "ok", "firewall", "container")
	if _, ok := byID(Build(in))["firewall"]; ok {
		t.Error("a container's firewall is listed")
	}
	in.Series["epiak_system_source"] = src("taint", "ok", "listeners", "ok", "firewall", "unsupported")
	if it := byID(Build(in))["firewall"]; it.Why != WhyUnsupported {
		t.Errorf("unsupported: %+v", it)
	}
}
