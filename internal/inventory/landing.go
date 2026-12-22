// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"net/netip"
	"slices"
	"strings"
)

// HostAddress is a host's name and its configured address, as WithLandings reads them.
type HostAddress struct {
	Name    string
	Address string
}

// HostAddresses lists the hosts' configured addresses for WithLandings.
func HostAddresses(hosts []Host) []HostAddress {
	out := make([]HostAddress, len(hosts))
	for i, h := range hosts {
		out[i] = HostAddress{Name: h.Name, Address: h.Address}
	}
	return out
}

// WithLandings makes a check depend on the host whose address its runs connect to (spec 116,
// FR-030). landings maps a check's node key to the IP its last runs agreed on. A landing counts
// only when it is, as an IP, the configured address of exactly one host; is no loopback,
// link-local or unspecified address; is not the check's own host (its parent already); and does not
// make a cycle. The host is then added to the check's Parents (never to Vantage), and to the
// parents of its TLS expiry-notice object. A host's own check has no node here and is left alone.
// It returns the nodes and, by check key, the name of the host each check lands on.
func WithLandings(nodes []Node, landings map[string]string, hosts []HostAddress) ([]Node, map[string]string) {
	if len(landings) == 0 {
		return nodes, nil
	}
	owner := map[netip.Addr][]string{}
	for _, h := range hosts {
		if a, err := netip.ParseAddr(strings.TrimSpace(h.Address)); err == nil {
			a = a.Unmap()
			owner[a] = append(owner[a], h.Name)
		}
	}
	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		index[n.Key] = i
	}
	parents := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		parents[n.Key] = n.Parents
	}
	reach := reachFrom(parents)
	var out map[string]string
	keys := make([]string, 0, len(landings))
	for key := range landings {
		keys = append(keys, key)
	}
	slices.Sort(keys) // the same answer every time, whichever landings would together make a cycle
	for _, key := range keys {
		ip := landings[key]
		i, ok := index[key]
		if !ok || !strings.HasPrefix(key, CheckRefPrefix) {
			continue
		}
		a, err := netip.ParseAddr(ip)
		if err != nil {
			continue
		}
		a = a.Unmap()
		if a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() {
			continue
		}
		names := owner[a]
		if len(names) != 1 {
			continue
		}
		host, parent := names[0], "host:"+names[0]
		n := &nodes[i]
		if n.Host == host {
			continue
		}
		if !slices.Contains(n.Parents, parent) { // declared by hand already: nothing to add, still where it lands
			if reach(parent)[key] {
				continue
			}
			n.Parents = append(slices.Clone(n.Parents), parent)
			parents[key] = n.Parents
			if j, ok := index[NoticeKey(key)]; ok {
				nodes[j].Parents = append(slices.Clone(nodes[j].Parents), parent)
				parents[nodes[j].Key] = nodes[j].Parents
			}
		}
		if out == nil {
			out = map[string]string{}
		}
		out[key] = host
	}
	return nodes, out
}
