// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package discovery

import (
	"context"
	"errors"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// PassiveSupported says whether this build can listen to neighbor notifications.
const PassiveSupported = true

// WatchNeighbors calls fn for every neighbor the kernel announces (RTM_NEWNEIGH) until ctx ends. It
// needs no privilege and sends no traffic: it only listens to the neighbor multicast group of
// rtnetlink.
func WatchNeighbors(ctx context.Context, fn func(Neighbor)) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: 1 << (unix.RTNLGRP_NEIGH - 1)}); err != nil {
		return err
	}
	// A short receive timeout lets the loop notice that ctx ended.
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 1}); err != nil {
		return err
	}
	buf := make([]byte, 1<<16)
	for ctx.Err() == nil {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
				continue
			}
			if errors.Is(err, unix.ENOBUFS) { // the kernel dropped some: keep listening
				continue
			}
			return err
		}
		for _, nb := range parseNeighbors(buf[:n]) {
			fn(nb)
		}
	}
	return nil
}

// IPv6Neighbors reads the kernel's IPv6 neighbor table: the addresses that carry each MAC address.
func (RealNetwork) IPv6Neighbors() map[string][]netip.Addr {
	b, err := syscall.NetlinkRIB(syscall.RTM_GETNEIGH, syscall.AF_INET6)
	if err != nil {
		return nil
	}
	out := map[string][]netip.Addr{}
	for _, nb := range parseNeighbors(b) {
		if nb.IP.Is6() {
			out[nb.MAC] = append(out[nb.MAC], nb.IP)
		}
	}
	return out
}
