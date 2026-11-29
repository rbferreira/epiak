// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package discovery finds devices by unprivileged scans of the ranges an administrator registers
// and lists them for review before they become hosts (ADR-0018, spec 065). Nothing here scans on
// its own: a range is scanned when someone asks, or on a schedule that is off by default.
package discovery

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/netscan"
)

// MinPrefixBits is the shortest prefix a range may have: nothing larger than a /16 is scanned.
const MinPrefixBits = 16

// FieldError names the field a value was refused for; the API turns it into a translated message.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("discovery: %s: %s", e.Field, e.Code) }

// Errors the API maps to statuses.
var (
	ErrNotFound        = errors.New("discovery: not found")
	ErrNameTaken       = errors.New("discovery: name taken")
	ErrVersionConflict = errors.New("discovery: version conflict")
)

// ParseCIDR reads an IPv4 range in CIDR form and refuses one larger than a /16. A bare address is
// a /32. The prefix is returned masked (192.0.2.7/24 is 192.0.2.0/24).
func ParseCIDR(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		if a, err := netip.ParseAddr(s); err == nil {
			s = a.String() + "/" + fmt.Sprint(a.BitLen())
		}
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, &FieldError{Field: "cidr", Code: "discovery_invalid_cidr"}
	}
	if !p.Addr().Is4() {
		return netip.Prefix{}, &FieldError{Field: "cidr", Code: "discovery_ipv4_only"}
	}
	if p.Bits() < MinPrefixBits {
		return netip.Prefix{}, &FieldError{Field: "cidr", Code: "discovery_range_too_large", Params: map[string]any{"max": fmt.Sprintf("/%d", MinPrefixBits)}}
	}
	return p.Masked(), nil
}

// Count is how many addresses a scan of the prefix probes (see netscan.Count).
func Count(p netip.Prefix) int { return netscan.Count(p) }

// Addresses lists what a scan of the prefix probes, in order.
func Addresses(p netip.Prefix) []netip.Addr { return netscan.Addresses(p) }

// Estimate is how long a scan of addresses takes with ports probed on each: one echo and one
// connect per port, one probe per slot of the pace.
func Estimate(addresses, ports int, p Pace) time.Duration {
	probes := addresses * (1 + ports)
	return time.Duration(math.Ceil(float64(probes)/float64(p.Rate))) * time.Second
}
