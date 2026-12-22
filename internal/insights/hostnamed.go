// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import "strings"

// HostNamed is the host an object names itself, with no engine and no inventory (#424): the host in
// a key that carries one ("container:web1/db", "agent:web1"), else the host between the first two
// bars of a coded name ("@linux_port_exposed|web1|tcp|22"). A name's host is a guess until it is
// checked against the hosts that exist: coded says so. host is "" when the object names none.
func HostNamed(key, name string) (host string, coded bool) {
	for _, prefix := range []string{"container:", "agent:", "docker:"} {
		if rest, ok := strings.CutPrefix(key, prefix); ok {
			host, _, _ = strings.Cut(rest, "/")
			return host, false
		}
	}
	if parts := strings.Split(name, "|"); strings.HasPrefix(name, "@") && len(parts) > 1 {
		return parts[1], true
	}
	return "", false
}
