// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// Identifier is what a Network may also offer: more names for a device that answered. The scanner
// uses it when the network has it, so a Network written for part 1 keeps working. Every lookup is
// plain UDP, with no privilege.
type Identifier interface {
	// MDNS asks the device itself, by unicast to port 5353, for the name of its address (PTR).
	MDNS(ctx context.Context, ip netip.Addr, wait time.Duration) []string
	// NetBIOS asks the device for its node status (UDP 137) and returns its workstation names.
	NetBIOS(ctx context.Context, ip netip.Addr, wait time.Duration) []string
}

// mergeNames adds the names in more to those in have, once each (any case), keeping the order.
func mergeNames(have []string, more ...string) []string {
	for _, n := range more {
		n = strings.TrimSuffix(strings.TrimSpace(n), ".")
		if n == "" {
			continue
		}
		dup := false
		for _, h := range have {
			if strings.EqualFold(h, n) {
				dup = true
				break
			}
		}
		if !dup {
			have = append(have, n)
		}
	}
	return have
}

// reverseName is the PTR name of an IPv4 address: 192.0.2.7 is 7.2.0.192.in-addr.arpa.
func reverseName(ip netip.Addr) string {
	b := ip.As4()
	return strings.Join([]string{strconv.Itoa(int(b[3])), strconv.Itoa(int(b[2])), strconv.Itoa(int(b[1])), strconv.Itoa(int(b[0])), "in-addr.arpa."}, ".")
}

// mdnsQuery is a DNS question for the PTR of the address, sent from an ordinary port (a "legacy
// unicast" query, which a responder answers directly to the sender).
func mdnsQuery(ip netip.Addr, id uint16) ([]byte, error) {
	name, err := dnsmessage.NewName(reverseName(ip))
	if err != nil {
		return nil, err
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id})
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	if err := b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}); err != nil {
		return nil, err
	}
	return b.Finish()
}

// parseMDNS returns the PTR names an answer carries, or nil when it is not an answer to id.
func parseMDNS(msg []byte, id uint16) []string {
	var p dnsmessage.Parser
	h, err := p.Start(msg)
	if err != nil || h.ID != id || !h.Response {
		return nil
	}
	if p.SkipAllQuestions() != nil {
		return nil
	}
	var out []string
	for {
		rh, err := p.AnswerHeader()
		if err != nil {
			break
		}
		if rh.Type != dnsmessage.TypePTR {
			if p.SkipAnswer() != nil {
				break
			}
			continue
		}
		r, err := p.PTRResource()
		if err != nil {
			break
		}
		out = mergeNames(out, r.PTR.String())
	}
	return out
}

// nbstatQuery is the NetBIOS node status request for the wildcard name "*".
func nbstatQuery(id uint16) []byte {
	b := make([]byte, 0, 50)
	b = binary.BigEndian.AppendUint16(b, id)
	b = append(b, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0) // flags, one question, no records
	b = append(b, 0x20)
	b = append(b, "CKAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"...) // "*" padded with NULs, half-ASCII encoded
	b = append(b, 0)
	return append(b, 0x00, 0x21, 0x00, 0x01) // type NBSTAT, class IN
}

// parseNBSTAT returns the workstation names (suffix 0x00, not group names) of a node status
// answer to id. A malformed answer gives nil.
func parseNBSTAT(msg []byte, id uint16) []string {
	if len(msg) < 12 || binary.BigEndian.Uint16(msg) != id || msg[2]&0x80 == 0 || binary.BigEndian.Uint16(msg[6:]) == 0 {
		return nil
	}
	i := 12
	for { // the answer's name: a pointer, or labels ending in a zero byte
		if i >= len(msg) {
			return nil
		}
		l := int(msg[i])
		if l&0xC0 == 0xC0 {
			i += 2
			break
		}
		i += l + 1
		if l == 0 {
			break
		}
	}
	i += 10 // type, class, ttl, rdlength
	if i >= len(msg) {
		return nil
	}
	n := int(msg[i])
	i++
	var out []string
	for range n {
		if i+18 > len(msg) {
			break
		}
		name := strings.TrimRight(string(msg[i:i+15]), " \x00")
		suffix, flags := msg[i+15], binary.BigEndian.Uint16(msg[i+16:])
		i += 18
		if suffix == 0x00 && flags&0x8000 == 0 && name != "" && printable(name) {
			out = mergeNames(out, name)
		}
	}
	return out
}

func printable(s string) bool {
	for _, c := range s {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

// ask sends one UDP datagram and returns the first answer the check accepts, within wait.
func ask(ctx context.Context, ip netip.Addr, port int, wait time.Duration, req []byte, accept func([]byte) []string) []string {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", netip.AddrPortFrom(ip, uint16(port)).String())
	if err != nil {
		return nil
	}
	defer func() { _ = c.Close() }()
	dl, _ := ctx.Deadline()
	_ = c.SetDeadline(dl)
	if _, err := c.Write(req); err != nil {
		return nil
	}
	buf := make([]byte, 2048)
	for {
		n, err := c.Read(buf)
		if err != nil { // a timeout, or the device's "port unreachable"
			return nil
		}
		if names := accept(buf[:n]); len(names) > 0 {
			return names
		}
	}
}

// MDNS asks the device on port 5353 for the PTR of its address.
func (RealNetwork) MDNS(ctx context.Context, ip netip.Addr, wait time.Duration) []string {
	const id = 0x4550 // "EP"
	q, err := mdnsQuery(ip, id)
	if err != nil {
		return nil
	}
	return ask(ctx, ip, 5353, wait, q, func(b []byte) []string { return parseMDNS(b, id) })
}

// NetBIOS asks the device on port 137 for its node status.
func (RealNetwork) NetBIOS(ctx context.Context, ip netip.Addr, wait time.Duration) []string {
	const id = 0x4e42 // "NB"
	return ask(ctx, ip, 137, wait, nbstatQuery(id), func(b []byte) []string { return parseNBSTAT(b, id) })
}
