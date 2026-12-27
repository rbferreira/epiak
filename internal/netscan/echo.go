// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// ErrNotAllowed explains how to allow ping when neither socket kind may be opened.
var ErrNotAllowed = errors.New("ping is not allowed for this user: allow its group in the sysctl net.ipv4.ping_group_range (in a container: sysctls net.ipv4.ping_group_range=\"0 65534\"), or grant the capability NET_RAW (in a container: cap_add NET_RAW)")

// ErrNoReply means no echo reply came before the deadline.
var ErrNoReply = errors.New("no reply")

// SendError is an echo the kernel refused to send: a route that drops, a firewall, no interface up.
type SendError struct{ Err error }

func (e *SendError) Error() string { return e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// Echo sends one ICMP echo to ip and waits for the reply until ctx's deadline or its end. It prefers
// unprivileged ICMP sockets (Linux net.ipv4.ping_group_range) and falls back to a raw socket when
// the process may open one (CAP_NET_RAW): Epiak never needs to run as root for it. It is the single
// place that sends the ping check's packet and a scan's, in the server and in the agent. It returns
// the round trip; ErrNotAllowed, *SendError, ErrNoReply or the socket's own error otherwise.
func Echo(ctx context.Context, ip net.IP) (time.Duration, error) {
	v6 := ip.To4() == nil
	conn, raw, err := openICMP(v6)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })() // canceled: stop waiting

	var typ, replyTyp icmp.Type = ipv4.ICMPTypeEcho, ipv4.ICMPTypeEchoReply
	proto := 1
	if v6 {
		typ, replyTyp, proto = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply, 58
	}
	id, seq := rand.IntN(0xffff), rand.IntN(0xffff)
	msg := icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("epiak")}}
	b, err := msg.Marshal(nil)
	if err != nil {
		return 0, &SendError{err}
	}
	var dst net.Addr = &net.UDPAddr{IP: ip}
	if raw {
		dst = &net.IPAddr{IP: ip}
	}
	start := time.Now()
	if _, err := conn.WriteTo(b, dst); err != nil {
		var op *net.OpError
		if errors.As(err, &op) && op.Err != nil {
			err = op.Err
		}
		return 0, &SendError{err}
	}
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return 0, ErrNoReply
			}
			return 0, err
		}
		reply, err := icmp.ParseMessage(proto, buf[:n])
		if err != nil || reply.Type != replyTyp {
			continue
		}
		echo, ok := reply.Body.(*icmp.Echo)
		// An unprivileged socket gets its id rewritten by the kernel, so only the sequence and the
		// sender are compared there.
		if !ok || echo.Seq != seq || (raw && echo.ID != id) || !sameIP(from, ip) {
			continue
		}
		return time.Since(start), nil
	}
}

func openICMP(v6 bool) (*icmp.PacketConn, bool, error) {
	network, rawNetwork, wildcard := "udp4", "ip4:icmp", "0.0.0.0"
	if v6 {
		network, rawNetwork, wildcard = "udp6", "ip6:ipv6-icmp", "::"
	}
	conn, err := icmp.ListenPacket(network, wildcard)
	if err == nil {
		return conn, false, nil
	}
	if !errors.Is(err, syscall.EACCES) && !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EPROTONOSUPPORT) {
		return nil, false, err
	}
	raiseNetRaw()
	if conn, err := icmp.ListenPacket(rawNetwork, wildcard); err == nil {
		return conn, true, nil
	}
	return nil, false, ErrNotAllowed
}

func sameIP(a net.Addr, ip net.IP) bool {
	switch x := a.(type) {
	case *net.UDPAddr:
		return x.IP.Equal(ip)
	case *net.IPAddr:
		return x.IP.Equal(ip)
	}
	return false
}
