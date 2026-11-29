// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package probepolicy reads what a host allows the server's checks to do from it (spec 092,
// ADR-0021): the file /etc/epiak/vantage.yaml, written by root on the host. The agent parses it and
// holds every run to it; the server reads the agent's report of it back with FromReport, to say in
// the check editor what an agent allows and to refuse a vantage it would refuse. Nothing here reads
// a file or opens a connection: the agent checks the file's owner, and the guard connects.
package probepolicy

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Path is where the file lives on a host.
const Path = "/etc/epiak/vantage.yaml"

// Kinds a host may allow; a speed test is never one of them (ADR-0021).
var Kinds = []string{"ping", "tcp", "dns", "http", "tls"}

// Reason codes, without the "@", for what the agent refuses. The server words them.
const (
	CodeOff         = "probe_off"
	CodeKind        = "probe_kind_not_allowed"
	CodeSecret      = "probe_secret_not_allowed"
	CodeRequest     = "probe_request_not_allowed"
	CodeContent     = "probe_content_not_allowed"
	CodeOutside     = "probe_out_of_scope"
	CodeAddress     = "probe_refused_address"
	CodePort        = "probe_port_not_allowed"
	CodeRateLimited = "probe_rate_limited"
	CodeBusy        = "probe_busy"
	CodeInvalid     = "probe_invalid"
)

// Policy is a host file that parsed.
type Policy struct {
	Ranges        []netip.Prefix
	Names         []string // exact names, lower case, without a trailing dot
	Ports         []int    // empty: any port
	Kinds         []string
	Allow         agentproto.ProbeAllow
	RunsPerMinute int
}

type doc struct {
	Targets []string `yaml:"targets"`
	Ports   []int    `yaml:"ports"`
	Kinds   []string `yaml:"kinds"`
	Allow   struct {
		Secrets   bool `yaml:"secrets"`
		Requests  bool `yaml:"requests"`
		Content   bool `yaml:"content"`
		Loopback  bool `yaml:"loopback"`
		LinkLocal bool `yaml:"link_local"`
		Metadata  bool `yaml:"metadata"`
	} `yaml:"allow"`
	RunsPerMinute *int `yaml:"runs_per_minute"`
}

var namePattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

func coded(code string, params ...string) error {
	parts := append([]string{"@" + code}, params...)
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], "|", "/")
	}
	return errors.New(strings.Join(parts, "|"))
}

// Parse reads a host file. Anything it does not understand makes the whole file unusable, with a
// coded reason ("@vantage_…|…"): a typo must never widen what runs.
func Parse(raw []byte) (Policy, error) {
	var d doc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		if errors.Is(err, io.EOF) {
			return Policy{}, coded("vantage_no_targets")
		}
		line, _, _ := strings.Cut(err.Error(), "\n")
		return Policy{}, coded("syntax", line)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Policy{}, coded("syntax", "more than one document")
	}
	if len(d.Targets) == 0 {
		return Policy{}, coded("vantage_no_targets")
	}
	if len(d.Targets) > agentproto.ProbeMaxTargets || len(d.Ports) > agentproto.ProbeMaxTargets {
		return Policy{}, coded("vantage_too_many", strconv.Itoa(agentproto.ProbeMaxTargets))
	}
	var p Policy
	for _, t := range d.Targets {
		t = strings.TrimSpace(t)
		if pr, ok := parseRange(t); ok {
			if !slices.Contains(p.Ranges, pr) {
				p.Ranges = append(p.Ranges, pr)
			}
			continue
		}
		name := strings.TrimSuffix(strings.ToLower(t), ".")
		if !namePattern.MatchString(name) || len(name) > 253 {
			return Policy{}, coded("vantage_bad_target", t)
		}
		if !slices.Contains(p.Names, name) {
			p.Names = append(p.Names, name)
		}
	}
	for _, port := range d.Ports {
		if port < 1 || port > 65535 {
			return Policy{}, coded("vantage_bad_port", strconv.Itoa(port))
		}
		if !slices.Contains(p.Ports, port) {
			p.Ports = append(p.Ports, port)
		}
	}
	slices.Sort(p.Ports)
	if d.Kinds == nil {
		p.Kinds = slices.Clone(Kinds)
	}
	for _, k := range d.Kinds {
		k = strings.ToLower(strings.TrimSpace(k))
		switch {
		case k == "speed":
			return Policy{}, coded("vantage_speed_kind")
		case !slices.Contains(Kinds, k):
			return Policy{}, coded("vantage_bad_kind", k)
		case !slices.Contains(p.Kinds, k):
			p.Kinds = append(p.Kinds, k)
		}
	}
	if len(p.Kinds) == 0 {
		return Policy{}, coded("vantage_bad_kind", "")
	}
	p.RunsPerMinute = agentproto.ProbeDefaultRunsPerMinute
	if d.RunsPerMinute != nil {
		if n := *d.RunsPerMinute; n < 1 || n > agentproto.ProbeMaxRunsPerMinute {
			return Policy{}, coded("vantage_bad_rate", strconv.Itoa(n))
		}
		p.RunsPerMinute = *d.RunsPerMinute
	}
	p.Allow = agentproto.ProbeAllow{Secrets: d.Allow.Secrets, Requests: d.Allow.Requests, Content: d.Allow.Content,
		Loopback: d.Allow.Loopback, LinkLocal: d.Allow.LinkLocal, Metadata: d.Allow.Metadata}
	return p, nil
}

// parseRange reads a range, or a single address as a range of one.
func parseRange(s string) (netip.Prefix, bool) {
	if strings.Contains(s, "/") {
		pr, err := netip.ParsePrefix(s)
		if err != nil || pr.Addr().Zone() != "" || pr.Bits() < unmapBits(pr.Addr()) {
			return netip.Prefix{}, false
		}
		return netip.PrefixFrom(pr.Addr().Unmap(), pr.Bits()-unmapBits(pr.Addr())).Masked(), true
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), true
}

// unmapBits is what an IPv4-mapped IPv6 prefix loses when it is written as IPv4.
func unmapBits(a netip.Addr) int {
	if a.Is4In6() {
		return 96
	}
	return 0
}

// Report is what the agent tells the server about the policy.
func (p Policy) Report() agentproto.ProbePolicy {
	r := agentproto.ProbePolicy{State: agentproto.PolicyOn, Path: Path, Ports: slices.Clone(p.Ports), Kinds: slices.Clone(p.Kinds),
		Allow: p.Allow, RunsPerMinute: p.RunsPerMinute}
	for _, pr := range p.Ranges {
		r.Targets = append(r.Targets, pr.String())
	}
	r.Targets = append(r.Targets, p.Names...)
	return r
}

// FromReport is the policy an agent reported, for the server. ok is false when the report is not
// "on", or does not read back as a valid file would: the server then treats the agent as allowing
// nothing.
func FromReport(r agentproto.ProbePolicy) (Policy, bool) {
	if r.State != agentproto.PolicyOn || len(r.Targets) == 0 || len(r.Targets) > agentproto.ProbeMaxTargets {
		return Policy{}, false
	}
	var b strings.Builder
	b.WriteString("targets:\n")
	for _, t := range r.Targets {
		b.WriteString("  - " + strconv.Quote(t) + "\n")
	}
	p, err := Parse([]byte(b.String()))
	if err != nil {
		return Policy{}, false
	}
	for _, port := range r.Ports {
		if port < 1 || port > 65535 || len(p.Ports) >= agentproto.ProbeMaxTargets {
			return Policy{}, false
		}
		p.Ports = append(p.Ports, port)
	}
	p.Kinds = nil
	for _, k := range r.Kinds {
		if slices.Contains(Kinds, k) && !slices.Contains(p.Kinds, k) {
			p.Kinds = append(p.Kinds, k)
		}
	}
	p.Allow, p.RunsPerMinute = r.Allow, r.RunsPerMinute
	return p, len(p.Kinds) > 0
}

// AllowsKind says whether the policy lets checks of kind run.
func (p Policy) AllowsKind(kind string) bool { return slices.Contains(p.Kinds, kind) }

// AllowsPort says whether port may be connected to.
func (p Policy) AllowsPort(port int) bool { return len(p.Ports) == 0 || slices.Contains(p.Ports, port) }

// Listed says whether name is one of the exact names of the file.
func (p Policy) Listed(name string) bool {
	return slices.Contains(p.Names, strings.TrimSuffix(strings.ToLower(name), "."))
}

// Metadata are the addresses where clouds hand out an instance's credentials.
var metadata = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("169.254.170.2"), // AWS ECS task credentials
	netip.MustParseAddr("fd00:ec2::23"),  // AWS, beside the instance metadata address
	netip.MustParseAddr("192.0.0.192"),   // Oracle Cloud instance metadata
	netip.MustParseAddr("100.100.100.200"),
}

// CheckAddr says why an address may not be connected to, as a reason code, or "" when it may.
// byName is set when the address came from resolving a name the file lists exactly: the name is
// then allowed whatever its address, except for the classes that are refused unless allowed.
func (p Policy) CheckAddr(a netip.Addr, byName bool) string {
	a = a.Unmap().WithZone("")
	switch {
	case !a.IsValid(), a.IsUnspecified(), a.IsMulticast(), a == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return CodeAddress
	case slices.Contains(metadata, a):
		if !p.Allow.Metadata {
			return CodeAddress
		}
	case a.IsLoopback():
		if !p.Allow.Loopback {
			return CodeAddress
		}
	case a.IsLinkLocalUnicast():
		if !p.Allow.LinkLocal {
			return CodeAddress
		}
	}
	if byName || slices.ContainsFunc(p.Ranges, func(r netip.Prefix) bool { return r.Contains(a) }) {
		return ""
	}
	return CodeOutside
}

// Coverage is what the server can tell, before any run, about whether an agent's policy covers a
// target: certainly, certainly not, or only once the agent resolves the name.
type Coverage int

// Coverages.
const (
	Covered Coverage = iota
	NotCovered
	PortNotAllowed
	DependsOnName // a name not listed: allowed only if it resolves, on the agent, inside a range
)

// Covers says whether host (a name or an address) and port, 0 for none, are inside the policy, as
// far as the server can tell without resolving.
func (p Policy) Covers(host string, port int) Coverage {
	if port != 0 && !p.AllowsPort(port) {
		return PortNotAllowed
	}
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if p.CheckAddr(a, false) != "" {
			return NotCovered
		}
		return Covered
	}
	if p.Listed(host) {
		return Covered
	}
	if len(p.Ranges) == 0 {
		return NotCovered
	}
	return DependsOnName
}
