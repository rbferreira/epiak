// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"slices"
	"strings"
)

// HeaderCollectors lists, comma separated, the collectors an agent can run (spec 081). The server
// sends a package's collectors only when the agent names them, so a collector added to a package
// never reaches an agent that does not know it. An agent without the header is one from before
// it, and knows exactly LegacyCollectors.
const HeaderCollectors = "Epiak-Agent-Collectors"

// LegacyCollectors are the collectors every agent knew before agents announced theirs: the agents
// already deployed refuse a package that names anything else, so the server never sends them more.
var LegacyCollectors = []string{"cpu", "meminfo", "filesystem", "diskstats", "netdev", "loadavg", "stat", "pressure",
	"hwmon", "textfile", "systemd_failed"}

// MaxCollectors bounds what ParseCollectors takes of a header: an agent knows a few dozen, and
// the header is the agent's to write.
const MaxCollectors = 64

// ParseCollectors reads HeaderCollectors; nil means the agent did not send it. It reads at most
// MaxCollectors distinct names and stops there, however long the header.
func ParseCollectors(header string) []string {
	var out []string
	seen := map[string]bool{}
	for rest := header; rest != "" && len(out) < MaxCollectors; {
		var c string
		c, rest, _ = strings.Cut(rest, ",")
		if c = strings.TrimSpace(c); c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// For returns the package with only the collectors an agent that knows known can run; nil known
// is an agent from before HeaderCollectors. The keep rules stay: a rule for series that never
// come costs nothing.
func (p Package) For(known []string) Package {
	if known == nil {
		known = LegacyCollectors
	}
	out := p
	out.Collectors = make([]string, 0, len(p.Collectors))
	for _, c := range p.Collectors {
		if slices.Contains(known, c) {
			out.Collectors = append(out.Collectors, c)
		}
	}
	return out
}
