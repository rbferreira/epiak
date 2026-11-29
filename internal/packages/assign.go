// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import "github.com/rbferreira/epiak/internal/agentproto"

// Linux is the id of the package of a host's own Linux agent or node_exporter.
const Linux = "linux"

// Windows is the id of the package of a host with a windows_exporter target (spec 022).
const Windows = "windows"

// Auto is the package Epiak chooses for a host from its own sources (research R6): an agent, or
// node_exporter series from a target attached to it, mean Linux; windows_exporter series mean
// Windows; anything else, none. A Proxmox node is a Linux host too: its cluster brings the
// hypervisor's view on its own.
func Auto(hasAgent, hasNodeSeries, hasWindowsSeries bool) *string {
	id := ""
	switch {
	case hasAgent || hasNodeSeries:
		id = Linux
	case hasWindowsSeries:
		id = Windows
	default:
		return nil
	}
	return &id
}

// ForAgent is what an agent runs and keeps for a host package; nil is no package.
func (p *Package) ForAgent() agentproto.Package {
	if p == nil {
		return agentproto.Package{Collectors: []string{}, Keep: []agentproto.KeepRule{}}
	}
	out := agentproto.Package{ID: p.ID, Version: p.Version, Collectors: append([]string{}, p.Collectors...)}
	for _, r := range p.Keep {
		out.Keep = append(out.Keep, agentproto.KeepRule{Name: r.Name, Match: r.Match, Drop: r.Drop})
	}
	return out
}
