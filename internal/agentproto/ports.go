// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"path"
	"time"
)

// Collectors of spec 087, part 2. They are announced in HeaderCollectors, so an agent that does
// not know them keeps the rest of its package and a server never asks it for them.
const (
	CollectorListeners = "listeners"
	CollectorFirewall  = "firewall"
)

// PortReportVersion is the version of ListenerReport and FirewallReport this build writes. A
// server reads the versions it knows and ignores a later one; a server from before part 2 ignores
// Results.Listeners and Results.Firewall, as JSON decoding drops unknown fields.
const PortReportVersion = 1

// MaxListeners is how many listeners an agent puts in one report; the rest are counted in
// ListenerReport.Omitted.
const MaxListeners = 512

// Protocols of a Listener.
const (
	ProtoTCP = "tcp"
	ProtoUDP = "udp"
)

// ListenerReport is the complete list of the sockets a host listens on, as the agent last read
// them (spec 087, FR-020). It is sent when it changes and after every connection; a round in which
// the tables could not be read sends nothing, so the server keeps the last list and the agent
// says so with epiak_system_source{source="listeners",state="error"}: unknown, never "closed".
type ListenerReport struct {
	Version   int        `json:"v"`
	At        time.Time  `json:"at"`
	Listeners []Listener `json:"listeners"`
	Omitted   int        `json:"omitted,omitempty"` // listeners past MaxListeners, not listed
}

// Listener is one socket in LISTEN state (TCP) or bound and not connected (UDP). Process is the
// command name of the first process found holding it, looked up once when the listener appeared;
// it is untrusted text, cut and cleaned by the agent and again by the server.
type Listener struct {
	Proto   string `json:"proto"`
	Addr    string `json:"addr"` // the bound address; "0.0.0.0" or "::" for every interface
	Port    int    `json:"port"`
	Process string `json:"process,omitempty" i18n:"external"`
	// Ephemeral: the port is in the kernel's range for outgoing connections. The agent reports
	// such a listener only after it has stayed for a few rounds; the server never alerts on one.
	Ephemeral bool `json:"ephemeral,omitempty"`
}

// Services whose state the firewall report carries, and the values of FirewallService.State.
const (
	FirewallUFW       = "ufw"
	FirewallNFT       = "nftables"
	FirewallFirewalD  = "firewalld"
	FirewallPVE       = "pve-firewall"
	FirewallIPTables  = "iptables"  // iptables-services (RHEL family)
	FirewallIP6Tables = "ip6tables" // and its IPv6 half

	ServiceActive   = "active"
	ServiceInactive = "inactive" // loaded and stopped, failed or not started
	ServiceFailed   = "failed"
)

// MaxFirewallFiles bounds the files of one report.
const MaxFirewallFiles = 64

// FirewallReport is what the agent can say of the host's firewall without running anything: the
// state of the firewall services, and a hash and a rule count of each configuration file, never
// its contents. The live ruleset is not read (Docker and Proxmox rewrite it constantly). It is
// sent when it changes and after every connection.
type FirewallReport struct {
	Version  int               `json:"v"`
	At       time.Time         `json:"at"`
	Services []FirewallService `json:"services"`
	Files    []FirewallFile    `json:"files"`
	// Systemd: systemd answered for every service the agent asked about, so a service missing
	// from Services is one systemd no longer has (its package was removed). False from an agent
	// that does not say, or without systemd: a missing service is then not known to be gone.
	Systemd bool `json:"systemd,omitempty"`
	// Truncated are the directories whose files are not all in Files: there were more than
	// MaxFirewallFiles in all, or more entries than the agent looks at. A file of one of them
	// missing from a report is not known to be gone, nor its rules known to be fewer. Older
	// servers ignore it.
	Truncated []string `json:"truncated,omitempty"`
}

// FirewallService is a firewall service the host has. A service systemd does not have is not listed.
type FirewallService struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Enabled is ufw's own switch, read from its configuration (ENABLED=yes or no); nil for the
	// others and when it cannot be read. ufw's unit stays active after `ufw disable`.
	Enabled *bool `json:"enabled,omitempty"`
}

// FirewallFile is a configuration file: its path, the first 8 bytes of its SHA-256 in hexadecimal,
// and how many lines of it look like rules.
type FirewallFile struct {
	Path  string `json:"path"`
	Hash  string `json:"hash"`
	Rules int    `json:"rules"`
	// Truncated: the file is larger than the agent reads; the hash and the count are of its start.
	Truncated bool `json:"truncated,omitempty"`
}

// Cut says whether the report may not have listed the file p although it exists: p is in a
// directory the report says it cut, or an entry of Truncated names p or is a wildcard that matches
// it (an include a limit stopped the agent from following). An include's mark is the include's own
// path or wildcard, never its directory, so it exempts nothing else.
func (r *FirewallReport) Cut(p string) bool {
	for _, t := range r.Truncated {
		if t == p || t == path.Dir(p) {
			return true
		}
		if ok, _ := path.Match(t, p); ok {
			return true
		}
	}
	return false
}
