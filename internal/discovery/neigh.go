// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
)

// Neighbor is an entry of the kernel's neighbor table: an address and the MAC it was resolved to.
type Neighbor struct {
	IP  netip.Addr
	MAC string
}

// ErrPassiveUnsupported is returned where there are no neighbor notifications to listen to.
var ErrPassiveUnsupported = errors.New("discovery: neighbor notifications need Linux")

// Netlink constants of the neighbor messages (rtnetlink(7)); declared here so the parser is
// portable and tests on any system.
const (
	rtmNewNeigh = 28
	nlmsgHdrLen = 16
	ndmsgLen    = 12
	ndaDst      = 1
	ndaLLAddr   = 2

	// Neighbor states that carry a usable link-layer address.
	nudReachable = 0x02
	nudStale     = 0x04
	nudDelay     = 0x08
	nudProbe     = 0x10
	nudPermanent = 0x80
	nudUsable    = nudReachable | nudStale | nudDelay | nudProbe | nudPermanent
)

// parseNeighbors reads the netlink messages of a neighbor dump or notification and returns the
// new or refreshed entries that have a MAC address and a usable state: incomplete and failed
// entries, deletions and other messages are left out. The bytes are in the host's byte order, as
// netlink sends them.
func parseNeighbors(b []byte) []Neighbor {
	var out []Neighbor
	for len(b) >= nlmsgHdrLen {
		n := int(binary.NativeEndian.Uint32(b))
		typ := binary.NativeEndian.Uint16(b[4:])
		if n < nlmsgHdrLen || n > len(b) {
			break
		}
		payload := b[nlmsgHdrLen:n]
		if typ == rtmNewNeigh {
			if nb, ok := parseNeighbor(payload); ok {
				out = append(out, nb)
			}
		}
		adv := (n + 3) &^ 3
		if adv > len(b) {
			break
		}
		b = b[adv:]
	}
	return out
}

func parseNeighbor(p []byte) (Neighbor, bool) {
	if len(p) < ndmsgLen {
		return Neighbor{}, false
	}
	state := binary.NativeEndian.Uint16(p[8:])
	if state&nudUsable == 0 {
		return Neighbor{}, false
	}
	var nb Neighbor
	var mac []byte
	attrs := p[ndmsgLen:]
	for len(attrs) >= 4 {
		l := int(binary.NativeEndian.Uint16(attrs))
		t := binary.NativeEndian.Uint16(attrs[2:])
		if l < 4 || l > len(attrs) {
			break
		}
		data := attrs[4:l]
		switch t {
		case ndaDst:
			if ip, ok := netip.AddrFromSlice(data); ok {
				nb.IP = ip.Unmap()
			}
		case ndaLLAddr:
			mac = data
		}
		adv := (l + 3) &^ 3
		if adv > len(attrs) {
			break
		}
		attrs = attrs[adv:]
	}
	if !nb.IP.IsValid() || len(mac) != 6 {
		return Neighbor{}, false
	}
	nb.MAC = net.HardwareAddr(mac).String()
	if nb.MAC == "00:00:00:00:00:00" {
		return Neighbor{}, false
	}
	return nb, true
}
