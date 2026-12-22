// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import "testing"

func TestHostNamed(t *testing.T) {
	for _, c := range []struct {
		key, name, host string
		coded           bool
	}{
		{"container:web1/db", "web1/db", "web1", false},
		{"agent:web1", "web1", "web1", false},
		{"threshold:3/x", "@linux_port_exposed|web1|tcp|22", "web1", true},
		{"threshold:3/x", "CPU · web1", "", false},
		{"check:1", "@", "", false},
	} {
		if host, coded := HostNamed(c.key, c.name); host != c.host || coded != c.coded {
			t.Errorf("%s %q: %q %v, want %q %v", c.key, c.name, host, coded, c.host, c.coded)
		}
	}
}
