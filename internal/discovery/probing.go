// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"net/netip"

	"github.com/rbferreira/epiak/internal/netscan"
)

// The probing code is shared with the agent, which scans its own segment (spec 070), so it lives in
// internal/netscan. These names keep discovery's own API as it was.
type (
	// Pace is how fast a scan probes.
	Pace = netscan.Pace
	// Reply is how a TCP connection ended.
	Reply = netscan.Reply
	// Network is everything a scan asks of the network.
	Network = netscan.Network
	// Found is one device a scan answered from.
	Found = netscan.Found
	// Scanner probes addresses over a Network at a pace.
	Scanner = netscan.Scanner
)

// Replies and paces.
const (
	NoReply = netscan.NoReply
	Refused = netscan.Refused
	Open    = netscan.Open
)

// The three paces.
var (
	Quiet  = netscan.Quiet
	Normal = netscan.Normal
	Fast   = netscan.Fast
)

// PaceByName returns the pace called name.
func PaceByName(name string) (Pace, bool) { return netscan.PaceByName(name) }

// ParseARP reads the text of /proc/net/arp.
var ParseARP = netscan.ParseARP

// RealNetwork is the unprivileged network of ADR-0018: no raw sockets of its own. It is the shared
// probing network plus what only the server uses: the IPv6 neighbor table.
type RealNetwork struct {
	netscan.RealNetwork
}

// Identifier is what a Network may also offer: more names for a device that answered, and the IPv6
// addresses of the neighbor table.
type Identifier interface {
	netscan.Identifier
	// IPv6Neighbors reads the kernel's IPv6 neighbor table: the addresses by MAC address.
	IPv6Neighbors() map[string][]netip.Addr
}
