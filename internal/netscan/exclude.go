// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"errors"
	"net/netip"
	"slices"
	"sort"
	"strings"
)

// Why an exclusion entry was refused. The callers word them (the API turns them into messages).
var (
	ErrEntryForm  = errors.New("netscan: not an address, a range of addresses or a network")
	ErrEntryOrder = errors.New("netscan: the range ends before it starts")
	ErrEntryIPv6  = errors.New("netscan: only IPv4 can be left out")
)

// Kinds of an exclusion entry.
const (
	KindAddress = "address" // 192.0.2.7
	KindRange   = "range"   // 192.0.2.10-192.0.2.20
	KindNetwork = "network" // 192.0.2.0/28
)

// Span is the IPv4 addresses from First to Last, both included, as numbers.
type Span struct{ First, Last uint32 }

// Number is the address as a number; it is false for anything that is not IPv4.
func Number(ip netip.Addr) (uint32, bool) {
	if !ip.Is4() {
		return 0, false
	}
	b := ip.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]), true
}

// ParseEntry reads one entry of the list of addresses that are never scanned: an address, a range
// of addresses (first-last) or a network in CIDR form. It returns the span, the kind and the entry
// as it is kept (spaces gone, a network masked).
func ParseEntry(s string) (Span, string, string, error) {
	s = strings.TrimSpace(s)
	addr := func(t string) (netip.Addr, error) {
		a, err := netip.ParseAddr(strings.TrimSpace(t))
		switch {
		case err != nil:
			return a, ErrEntryForm
		case !a.Is4():
			return a, ErrEntryIPv6
		}
		return a, nil
	}
	switch {
	case strings.Contains(s, "/"):
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return Span{}, "", "", ErrEntryForm
		}
		if !p.Addr().Is4() {
			return Span{}, "", "", ErrEntryIPv6
		}
		p = p.Masked()
		first, _ := Number(p.Addr())
		return Span{first, first | (^uint32(0) >> p.Bits())}, KindNetwork, p.String(), nil
	case strings.Contains(s, "-"):
		from, to, _ := strings.Cut(s, "-")
		a, err := addr(from)
		if err != nil {
			return Span{}, "", "", err
		}
		b, err := addr(to)
		if err != nil {
			return Span{}, "", "", err
		}
		first, _ := Number(a)
		last, _ := Number(b)
		if last < first {
			return Span{}, "", "", ErrEntryOrder
		}
		return Span{first, last}, KindRange, a.String() + "-" + b.String(), nil
	default:
		a, err := addr(s)
		if err != nil {
			return Span{}, "", "", err
		}
		n, _ := Number(a)
		return Span{n, n}, KindAddress, a.String(), nil
	}
}

// Exclusions are the addresses a scan never sends anything to: spans sorted and merged, so asking
// whether an address is in them is a binary search whatever the number of entries. The zero value
// excludes nothing.
type Exclusions struct {
	spans []Span
	live  func() Exclusions // the list as it is now, for a scan that runs while the list changes
}

// WithLive returns the same exclusions that also consult current each time an address is asked
// about: an entry added after a scan started holds for the addresses the scan has not reached.
func (e Exclusions) WithLive(current func() Exclusions) Exclusions {
	e.live = current
	return e
}

// NewExclusions merges the spans.
func NewExclusions(spans ...Span) Exclusions {
	s := slices.Clone(spans)
	sort.Slice(s, func(i, j int) bool { return s[i].First < s[j].First })
	var out []Span
	for _, sp := range s {
		if n := len(out); n > 0 && (sp.First <= out[n-1].Last || sp.First-1 == out[n-1].Last) {
			out[n-1].Last = max(out[n-1].Last, sp.Last)
			continue
		}
		out = append(out, sp)
	}
	return Exclusions{spans: out}
}

// ParseEntries reads entries as ParseEntry does; one that is refused refuses them all.
func ParseEntries(entries []string) (Exclusions, error) {
	spans := make([]Span, 0, len(entries))
	for _, e := range entries {
		sp, _, _, err := ParseEntry(e)
		if err != nil {
			return Exclusions{}, err
		}
		spans = append(spans, sp)
	}
	return NewExclusions(spans...), nil
}

// Empty is whether nothing is excluded.
func (e Exclusions) Empty() bool { return len(e.spans) == 0 && e.live == nil }

// Contains says whether the address is excluded. Only IPv4 is ever excluded.
func (e Exclusions) Contains(ip netip.Addr) bool {
	n, ok := Number(ip)
	if !ok {
		return false
	}
	i := sort.Search(len(e.spans), func(i int) bool { return e.spans[i].Last >= n })
	if i < len(e.spans) && e.spans[i].First <= n {
		return true
	}
	return e.live != nil && e.live().Contains(ip)
}

// Filter returns the addresses that are not excluded, in order, and how many were left out.
func (e Exclusions) Filter(addrs []netip.Addr) (kept []netip.Addr, skipped int) {
	if e.Empty() {
		return addrs, 0
	}
	kept = make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if e.Contains(a) {
			skipped++
			continue
		}
		kept = append(kept, a)
	}
	return kept, skipped
}

// Bounds are the first and last address a scan of the prefix probes (see Count and Addresses).
func Bounds(p netip.Prefix) (first, last uint32) {
	base, _ := Number(p.Masked().Addr())
	first, last = base, base|(^uint32(0)>>p.Bits())
	if p.Bits() < 31 {
		first, last = first+1, last-1
	}
	return first, last
}

// CountIn is how many of the addresses a scan of the prefix probes are excluded.
func (e Exclusions) CountIn(p netip.Prefix) int {
	first, last := Bounds(p)
	n := 0
	for _, sp := range e.spans {
		lo, hi := max(sp.First, first), min(sp.Last, last)
		if lo <= hi {
			n += int(hi-lo) + 1
		}
	}
	return n
}
