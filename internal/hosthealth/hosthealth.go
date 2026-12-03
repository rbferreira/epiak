// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hosthealth builds the health checks list of a host's page (spec 087, part 3): facts about
// the machine in the order a person reads them, each with its state. It is built on the server
// from the series and the open incidents the rest of Epiak uses, so the list can never disagree
// with them. It says facts, never sentences: the screen words them.
package hosthealth

import (
	"slices"
	"time"

	"github.com/rbferreira/epiak/internal/oomwhere"
)

// States of an item.
const (
	OK        = "ok"
	Note      = "note"      // a fact worth reading; nobody is needed
	Attention = "attention" // an incident of the item is open
	Unknown   = "unknown"   // the source could not be read; Why says why
)

// Why an item is unknown.
const (
	WhyNoMarker    = "no_marker"   // this system has no reboot marker and no kernel files to compare
	WhyUnsupported = "unsupported" // this system's package manager is not read
	WhyUnreadable  = "unreadable"  // the source exists and could not be read
	WhyAgentOld    = "agent_old"   // the agent is from before the signal
	WhyBaseline    = "baseline"    // not seen yet: the agent has just started
	WhyNoService   = "no_service"  // the host has no firewall service this version reads
	// WhyNotCollected: the host's package does not collect it (none, or not the Linux one).
	WhyNotCollected = "not_collected"
)

// The ids of the items, in the order they are listed.
const (
	Agent          = "agent"
	Boot           = "boot"
	OOM            = "oom"
	Kernel         = "kernel"
	Clock          = "clock"
	Updates        = "updates"
	RebootRequired = "reboot_required"
	Swap           = "swap"
	Ports          = "ports"    // spec 087, part 2
	Firewall       = "firewall" // spec 087, part 2
)

// Sample is one series of an instant query.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Open is an open incident of an item's rule.
type Open struct {
	ID       int64
	Severity string
}

// AgentFact is what is known of the host's agent.
type AgentFact struct {
	Version   string
	Connected bool
	Behind    bool
}

// Input is everything the list is built from.
type Input struct {
	Now time.Time
	// Agent is nil for a host with no agent.
	Agent *AgentFact
	// Linux is whether the host's package is the Linux one, the package that collects the signals.
	Linux bool
	// Series are the instant values of the host's series by metric name.
	Series map[string][]Sample
	// OOM24h is the OOM kills of the last 24 hours; nil when the series has none.
	OOM24h *float64
	// OOMLast is the latest of those kills, with where it happened; nil when none was read.
	OOMLast *oomwhere.Kill
	// Listeners is what the host's agent last reported it listens on, and Firewall what it said of
	// its firewall (spec 087, part 2); nil until the agent has sent one.
	Listeners *PortsFact
	Firewall  *FirewallFact
	// Open maps a rule's name (oom_kill, kernel_fault…, and "agent" for the agent's own incident)
	// to its open incident, if any.
	Open map[string]Open
}

// PortsFact counts a host's listening sockets: the ones other machines may connect to
// (Listening, by protocol and port), the ones only this machine can (Loopback), the ones new since
// the host's baseline that nobody accepted (New), and those among them a connect from the server
// reached (Exposed). Probe says whether the server is allowed to connect at all.
type PortsFact struct {
	Listening int
	Loopback  int
	New       int
	Exposed   int
	UDP       int
	Probe     bool
}

// FirewallFact is what the server keeps of a host's firewall: whether a service is running
// (nil: the report has none to tell by), whether one ever was, how many configuration files it
// fingerprints, when they last changed, and why the protection is reduced, if it is.
type FirewallFact struct {
	Active        *bool
	ProtectedOnce bool
	Files         int
	ChangedAt     *time.Time
	Reduced       []string
}

// Item is one fact. Value holds its figures; Why is set only when it is Unknown.
type Item struct {
	ID       string         `json:"id"`
	State    string         `json:"state"`
	Severity string         `json:"severity,omitempty"`
	Incident int64          `json:"incident,omitempty"`
	Chart    string         `json:"chart,omitempty"`
	Why      string         `json:"why,omitempty"`
	Since    *time.Time     `json:"since,omitempty"`
	Value    map[string]any `json:"value,omitempty"`
}

// Health is the verdict and the items.
type Health struct {
	Attention int       `json:"attention"`
	Unknown   int       `json:"unknown"`
	At        time.Time `json:"at"`
	Items     []Item    `json:"items"`
}

// severityRank orders severities, the worst first.
var severityRank = map[string]int{"critical": 0, "high": 1, "medium": 2, "info": 3}

// Build returns the list for a host.
func Build(in Input) Health {
	b := &builder{in: in, sources: map[string]string{}}
	for _, s := range in.Series["epiak_system_source"] {
		b.sources[s.Labels["source"]] = s.Labels["state"]
	}
	b.container = b.sources["host_kernel"] == "container"
	// An agent that sends none of the source series is one from before the system signals (or one
	// whose package does not name the collector).
	b.agentOld = in.Agent != nil && len(b.sources) == 0
	h := Health{At: in.Now, Items: []Item{}}
	for _, f := range []func() *Item{b.agent, b.boot, b.oom, b.kernel, b.clock, b.updates, b.rebootRequired, b.swap, b.ports, b.firewall} {
		if it := f(); it != nil {
			switch it.State {
			case Attention:
				h.Attention++
			case Unknown:
				h.Unknown++
			}
			h.Items = append(h.Items, *it)
		}
	}
	return h
}

type builder struct {
	in        Input
	sources   map[string]string // epiak_system_source: source to state
	container bool
	agentOld  bool
}

func (b *builder) first(name string) (float64, bool) {
	if s := b.in.Series[name]; len(s) > 0 {
		return s[0].Value, true
	}
	return 0, false
}

// worst returns the open incident with the highest severity among the rules.
func (b *builder) worst(rules ...string) (Open, bool) {
	var best Open
	found := false
	for _, r := range rules {
		o, ok := b.in.Open[r]
		if ok && (!found || severityRank[o.Severity] < severityRank[best.Severity]) {
			best, found = o, true
		}
	}
	return best, found
}

// withIncident marks an item as needing someone when one of its rules has an open incident.
func (b *builder) withIncident(it *Item, rules ...string) {
	if o, ok := b.worst(rules...); ok {
		it.State, it.Severity, it.Incident = Attention, o.Severity, o.ID
	}
}

func unknown(id, why string) *Item { return &Item{ID: id, State: Unknown, Why: why} }

// missing is why a signal an agent should send is not there: its package does not collect it, or
// the agent is from before it.
func (b *builder) missing() string {
	if !b.in.Linux {
		return WhyNotCollected
	}
	return WhyAgentOld
}

func (b *builder) agent() *Item {
	a := b.in.Agent
	if a == nil {
		return nil
	}
	it := &Item{ID: Agent, State: OK, Value: map[string]any{"version": a.Version, "connected": a.Connected, "behind": a.Behind}}
	switch {
	case !a.Connected:
		it.State = Note
		b.withIncident(it, "agent")
	case a.Behind:
		it.State = Note
	}
	return it
}

func (b *builder) boot() *Item {
	t, ok := b.first("node_boot_time_seconds")
	if !ok {
		if b.in.Agent == nil {
			return nil
		}
		return unknown(Boot, WhyUnreadable)
	}
	at := time.Unix(int64(t), 0).UTC()
	up := int64(b.in.Now.Sub(at).Seconds())
	if up < 0 {
		up = 0
	}
	shutdown, why := "unknown", ""
	switch v, has := b.first("epiak_last_shutdown_clean"); {
	case has && v == 1:
		shutdown = "clean"
	case has:
		shutdown = "unclean"
	case b.container:
		why = "container"
	case b.sources["shutdown"] == "error":
		why = WhyUnreadable
	case b.agentOld:
		why = b.missing()
	case b.in.Agent == nil:
		why = "no_agent"
	default:
		why = WhyBaseline
	}
	it := &Item{ID: Boot, State: OK, Chart: "uptime", Since: &at, Value: map[string]any{"booted_at": at, "uptime_s": up, "shutdown": shutdown}}
	if why != "" {
		it.Value["shutdown_why"] = why
	}
	b.withIncident(it, "reboot_unclean")
	return it
}

// kernelSignal handles what comes from the host's kernel: it is left out where the host has none of
// its own (a container), and unknown where the agent should have said and did not.
func (b *builder) kernelSignal(id string, present bool) (*Item, bool) {
	if b.container {
		return nil, false
	}
	if present {
		return nil, true
	}
	switch {
	case b.in.Agent == nil:
		return nil, false // no agent and no series: not a thing this host tells
	case b.agentOld:
		return unknown(id, b.missing()), false
	}
	return unknown(id, WhyUnreadable), false
}

func (b *builder) oom() *Item {
	_, has := b.first("node_vmstat_oom_kill")
	if it, ok := b.kernelSignal(OOM, has || b.in.OOM24h != nil); !ok {
		return it
	}
	kills := 0.0
	if b.in.OOM24h != nil {
		kills = *b.in.OOM24h
	} else if _, open := b.worst("oom_kill", "oom_kill_many"); !open {
		// The counter exists but its increase over 24 hours does not (one sample, right after a
		// boot, or the query failed): not "none", not known. An open incident still speaks.
		return unknown(OOM, WhyBaseline)
	}
	it := &Item{ID: OOM, State: OK, Value: map[string]any{"kills_24h": kills}}
	if kills > 0 {
		it.State = Note
	}
	if k := b.in.OOMLast; k != nil && kills > 0 {
		// What the kernel log said of the latest one: the machine ran out, or one cgroup reached its
		// own limit. The screens word it.
		it.Value["last_scope"], it.Value["last_process"] = k.Scope, k.Process
		if k.Scope == oomwhere.ScopeCgroup {
			it.Value["last_place_kind"], it.Value["last_place"], it.Value["last_place_named"] = k.Kind, k.Ref, false
			if k.Name != "" {
				it.Value["last_place"], it.Value["last_place_named"] = k.Name, true
			}
		}
	}
	b.withIncident(it, "oom_kill", "oom_kill_many")
	return it
}

func (b *builder) kernel() *Item {
	if b.in.Agent == nil || b.container {
		return nil
	}
	switch b.sources["taint"] {
	case "":
		if b.agentOld {
			return unknown(Kernel, b.missing())
		}
		return unknown(Kernel, WhyBaseline)
	case "error":
		return unknown(Kernel, WhyUnreadable)
	}
	flags := []string{}
	for _, s := range b.in.Series["epiak_kernel_taint"] {
		flags = append(flags, s.Labels["flag"])
	}
	slices.Sort(flags)
	it := &Item{ID: Kernel, State: OK, Value: map[string]any{"flags": flags}}
	if len(flags) > 0 {
		it.State = Note
	}
	b.withIncident(it, "kernel_fault")
	return it
}

func (b *builder) clock() *Item {
	v, has := b.first("node_timex_sync_status")
	if it, ok := b.kernelSignal(Clock, has); !ok {
		return it
	}
	it := &Item{ID: Clock, State: OK, Value: map[string]any{"synchronised": v == 1}}
	if v != 1 {
		it.State = Note
	}
	b.withIncident(it, "clock_unsynced")
	return it
}

func (b *builder) updates() *Item {
	if b.in.Agent == nil {
		return nil
	}
	switch b.sources["updates"] {
	case "unsupported":
		return unknown(Updates, WhyUnsupported)
	case "error":
		return unknown(Updates, WhyUnreadable)
	case "":
		if b.agentOld {
			return unknown(Updates, b.missing())
		}
		return unknown(Updates, WhyBaseline)
	}
	val := map[string]any{}
	pending := 0.0
	for _, s := range b.in.Series["epiak_updates_pending"] {
		switch s.Labels["kind"] {
		case "all":
			pending = s.Value
			val["pending"] = s.Value
		case "security":
			val["security"] = s.Value
		}
	}
	if _, ok := val["pending"]; !ok {
		return unknown(Updates, WhyBaseline)
	}
	if t, ok := b.first("epiak_updates_lists_timestamp_seconds"); ok {
		age := int64(b.in.Now.Sub(time.Unix(int64(t), 0)).Seconds())
		val["lists_age_s"] = max(age, 0)
	}
	it := &Item{ID: Updates, State: OK, Value: val}
	if pending > 0 {
		it.State = Note
	}
	b.withIncident(it, "security_updates")
	return it
}

func (b *builder) rebootRequired() *Item {
	if b.in.Agent == nil {
		return nil
	}
	switch b.sources["reboot_required"] {
	case "unsupported":
		return unknown(RebootRequired, WhyNoMarker)
	case "error":
		return unknown(RebootRequired, WhyUnreadable)
	case "":
		if b.agentOld {
			return unknown(RebootRequired, b.missing())
		}
		return unknown(RebootRequired, WhyBaseline)
	}
	v, ok := b.first("epiak_reboot_required")
	if !ok {
		return unknown(RebootRequired, WhyUnreadable)
	}
	it := &Item{ID: RebootRequired, State: OK, Value: map[string]any{"required": v == 1}}
	if v == 1 {
		it.State = Note
		if t, has := b.first("epiak_reboot_required_since_timestamp_seconds"); has {
			at := time.Unix(int64(t), 0).UTC()
			it.Since = &at
			it.Value["since"] = at
		}
	}
	b.withIncident(it, "reboot_required")
	return it
}

func (b *builder) swap() *Item {
	total, ok := b.first("node_memory_SwapTotal_bytes")
	if !ok {
		return nil
	}
	free, _ := b.first("node_memory_SwapFree_bytes")
	val := map[string]any{"total_bytes": total}
	if total > 0 {
		val["used_percent"] = max(0, min(100, 100*(1-free/total)))
	}
	it := &Item{ID: Swap, State: OK, Chart: "swap", Value: val}
	b.withIncident(it, "swap_used")
	return it
}

// portsSource is why the list of listening sockets is missing or cannot be trusted now: unknown
// with the reason, or nil when there is a list and the agent can still read it.
func (b *builder) portsSource(id, source string, have bool) (item *Item, leftOut bool) {
	if b.in.Agent == nil {
		return nil, true
	}
	switch b.sources[source] {
	case "error":
		return unknown(id, WhyUnreadable), false
	case "unsupported":
		return unknown(id, WhyUnsupported), false
	case "container":
		return nil, true // a container's firewall is its node's: nothing to say here
	}
	if have {
		return nil, false
	}
	switch {
	case !b.in.Linux:
		return unknown(id, WhyNotCollected), false
	case b.agentOld || b.in.Agent.Behind:
		return unknown(id, WhyAgentOld), false
	}
	return unknown(id, WhyBaseline), false
}

func (b *builder) ports() *Item {
	l := b.in.Listeners
	if it, out := b.portsSource(Ports, "listeners", l != nil); it != nil || out {
		return it
	}
	val := map[string]any{"listening": l.Listening, "loopback": l.Loopback, "new": l.New, "exposed": l.Exposed, "udp": l.UDP, "probe": l.Probe}
	it := &Item{ID: Ports, State: OK, Value: val}
	if l.New > 0 {
		it.State = Note
	}
	b.withIncident(it, "port_exposed")
	return it
}

func (b *builder) firewall() *Item {
	f := b.in.Firewall
	if it, out := b.portsSource(Firewall, "firewall", f != nil); it != nil || out {
		return it
	}
	if f.Active == nil && f.Files == 0 {
		return unknown(Firewall, WhyNoService)
	}
	val := map[string]any{"files": f.Files, "ever_active": f.ProtectedOnce}
	if f.Active != nil {
		val["active"] = *f.Active
	}
	if len(f.Reduced) > 0 {
		val["reduced"] = f.Reduced
	}
	it := &Item{ID: Firewall, State: OK, Value: val}
	if f.ChangedAt != nil {
		it.Since = f.ChangedAt
	}
	if f.Active == nil || !*f.Active || len(f.Reduced) > 0 {
		it.State = Note
	}
	b.withIncident(it, "firewall_reduced", "firewall_changed")
	return it
}
