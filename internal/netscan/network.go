// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Reply is how a TCP connection ended.
type Reply int

// Replies. A refusal still proves a machine is there.
const (
	NoReply Reply = iota
	Refused
	Open
)

// Network is everything a scan asks of the network, so tests can answer for a fake one.
type Network interface {
	// Ping sends one ICMP echo the way the ping check does; any failure is false.
	Ping(ctx context.Context, ip netip.Addr, wait time.Duration) bool
	// Connect opens one TCP connection and closes it.
	Connect(ctx context.Context, ip netip.Addr, port int, wait time.Duration) Reply
	// Names are the reverse-DNS names of the address.
	Names(ctx context.Context, ip netip.Addr) []string
	// MAC is the address from the kernel's neighbor table, or "" (another segment, or none yet).
	MAC(ip netip.Addr) string
}

// RealNetwork is the unprivileged network of ADR-0018: no raw sockets of its own.
type RealNetwork struct {
	ARPFile string // /proc/net/arp; tests give another
}

// Ping sends one echo with Echo, the packet the ping check sends: an unprivileged ICMP socket, a raw
// one only when the process already holds CAP_NET_RAW.
func (RealNetwork) Ping(ctx context.Context, ip netip.Addr, wait time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	_, err := Echo(ctx, ip.AsSlice())
	return err == nil
}

// Connect is a plain TCP connect: nothing is sent.
func (RealNetwork) Connect(ctx context.Context, ip netip.Addr, port int, wait time.Duration) Reply {
	d := net.Dialer{Timeout: wait}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err == nil {
		_ = c.Close()
		return Open
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return Refused
	}
	return NoReply
}

// Names asks the system resolver for the address's names.
func (RealNetwork) Names(ctx context.Context, ip netip.Addr) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	names, err := net.DefaultResolver.LookupAddr(ctx, ip.String())
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSuffix(n, "."); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// MAC reads the neighbor table, which the probes just filled.
func (n RealNetwork) MAC(ip netip.Addr) string {
	path := n.ARPFile
	if path == "" {
		path = "/proc/net/arp"
	}
	f, err := os.Open(path)
	if err != nil {
		return "" // not Linux, or no table: no MAC, no error
	}
	defer func() { _ = f.Close() }()
	return ParseARP(f)[ip]
}

// ParseARP reads the text of /proc/net/arp: IP address, HW type, Flags, HW address, Mask, Device.
// Incomplete entries (flag 0x2 unset, or an all-zero address) are left out.
func ParseARP(r io.Reader) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	sc := bufio.NewScanner(r)
	sc.Scan() // header
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		ip, err := netip.ParseAddr(f[0])
		flags, ferr := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		mac, merr := net.ParseMAC(f[3])
		if err != nil || ferr != nil || merr != nil || flags&0x2 == 0 || strings.Trim(f[3], "0:") == "" {
			continue
		}
		out[ip] = mac.String()
	}
	return out
}
