// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/rbferreira/epiak/internal/netscan"
)

// pinger sends one ICMP echo with netscan.Echo, the same packet a discovery scan sends: it prefers
// unprivileged ICMP sockets (Linux net.ipv4.ping_group_range) and falls back to a raw socket when
// the process may open one (CAP_NET_RAW); Epiak never needs to run as root for it.
type pinger struct {
	address string
	guard   Guard // nil: any address the system resolves
}

func (p *pinger) Run(ctx context.Context) Result {
	start := time.Now()
	var ip net.IP
	var err error
	if p.guard != nil {
		ip, err = p.guard.Addr(ctx, p.address)
	} else {
		ip, err = resolveOne(ctx, p.address)
	}
	if err != nil {
		return fail(start, reason(err))
	}
	rtt, err := netscan.Echo(ctx, ip)
	var send *netscan.SendError
	switch {
	case err == nil:
		return Result{Up: true, Latency: rtt}
	case errors.Is(err, netscan.ErrNotAllowed):
		return fail(start, coded("ping_not_allowed"))
	case errors.As(err, &send):
		return fail(start, coded("ping_unsent", send.Error()))
	case errors.Is(err, netscan.ErrNoReply):
		return fail(start, coded("ping_no_reply"))
	default:
		return fail(start, reason(err))
	}
}

// resolveOne returns the first address of a name, or the address itself.
func resolveOne(ctx context.Context, address string) (net.IP, error) {
	if ip := net.ParseIP(address); ip != nil {
		return ip, nil
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", address)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips { // prefer IPv4, which every network routes
		if ip.To4() != nil {
			return ip, nil
		}
	}
	return ips[0], nil
}
