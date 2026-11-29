// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package identity collects what the agent says its machine is (spec 069): the machine-id, the
// hostname and the hardware addresses of its network interfaces. The server compares them with what
// plugins and people say about hosts, to find one machine known from several places.
package identity

import (
	"net"
	"os"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// machineIDFiles are where Linux keeps the machine-id, in the order tried.
var machineIDFiles = []string{"/etc/machine-id", "/var/lib/dbus/machine-id"}

// virtualPrefixes name interfaces that exist only inside the machine (containers, bridges, tunnels):
// their addresses are made up per machine and say nothing about which machine it is.
var virtualPrefixes = []string{"lo", "veth", "docker", "br-", "virbr", "cni", "flannel", "cali", "cilium", "lxc", "tap", "tun", "wg", "vnet", "podman", "kube"}

// Collect reads the identity of this machine. A part that cannot be read is left out.
func Collect() *agentproto.Identity {
	id := &agentproto.Identity{}
	for _, f := range machineIDFiles {
		if raw, err := os.ReadFile(f); err == nil {
			if v := strings.TrimSpace(string(raw)); v != "" {
				id.MachineID = v
				break
			}
		}
	}
	id.Hostname, _ = os.Hostname()
	if ifs, err := net.Interfaces(); err == nil {
		id.MACs = MACs(ifs)
	}
	return id
}

// MACs lists the hardware addresses of the interfaces that belong to the machine: sorted, without
// duplicates, without the all-zero address, loopback or virtual interfaces, at most
// agentproto.MaxIdentityMACs.
func MACs(ifs []net.Interface) []string {
	var out []string
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || len(i.HardwareAddr) != 6 || virtual(i.Name) {
			continue
		}
		m := i.HardwareAddr.String()
		if m == "00:00:00:00:00:00" || slices.Contains(out, m) {
			continue
		}
		out = append(out, m)
	}
	slices.Sort(out)
	if len(out) > agentproto.MaxIdentityMACs {
		out = out[:agentproto.MaxIdentityMACs]
	}
	return out
}

func virtual(name string) bool {
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
