// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import "net/netip"

// Count is how many addresses a scan of the prefix probes: all but the network and broadcast
// addresses, except in a /31 and a /32, which have none to leave out.
func Count(p netip.Prefix) int {
	n := 1 << (32 - p.Bits())
	if p.Bits() >= 31 {
		return n
	}
	return n - 2
}

// Addresses lists what a scan of the prefix probes, in order.
func Addresses(p netip.Prefix) []netip.Addr {
	b := p.Addr().As4()
	base := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	size := uint32(1) << (32 - p.Bits())
	lo, hi := base, base+size-1
	if p.Bits() < 31 {
		lo, hi = lo+1, hi-1
	}
	out := make([]netip.Addr, 0, hi-lo+1)
	for v := lo; v <= hi; v++ {
		out = append(out, netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}))
		if v == hi { // a range ending at 255.255.255.255 must not wrap
			break
		}
	}
	return out
}
