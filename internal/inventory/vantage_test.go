// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"slices"
	"testing"
)

func probeNode(key string, parents ...string) Node {
	return Node{Key: key, Name: key, Parents: parents, Probe: true}
}

func parentsOf(nodes []Node, key string) []string {
	for _, n := range nodes {
		if n.Key == key {
			return n.Parents
		}
	}
	return nil
}

func vantageOf(nodes []Node, key string) []string {
	for _, n := range nodes {
		if n.Key == key {
			return n.Vantage
		}
	}
	return nil
}

// TestWithVantage: what the server probes depends on the hosts of Epiak's path to the network,
// except those hosts themselves, what already depends on them, what they depend on, and what the
// server does not probe (spec 019, FR-001).
func TestWithVantage(t *testing.T) {
	nodes := []Node{
		// The gateway hangs off the switch: the switch must not become its dependent.
		probeNode("host:gateway", "host:switch"),
		probeNode("host:internet"),
		probeNode("check:1", "host:web1"), // a service of web1, probed
		probeNode("host:web1"),            // a host pinged by the server
		{Key: "host:box", Name: "box"},    // a host reported by its agent
		probeNode("check:2", "host:gateway"),
		probeNode("host:behind", "host:gateway"),
		probeNode("host:switch"),
		{Key: "threshold:a", Parents: []string{"host:box"}},
		probeNode("check:3"), // a standalone check
	}
	got := WithVantage(nodes, []string{"gateway", "internet", "nobody"})
	both := []string{"host:gateway", "host:internet"}

	for _, key := range []string{"check:1", "host:web1", "check:3"} {
		if !slices.Equal(vantageOf(got, key), both) {
			t.Errorf("%s: vantage %v, want %v", key, vantageOf(got, key), both)
		}
	}
	if p := parentsOf(got, "check:1"); !slices.Equal(p, []string{"host:web1", "host:gateway", "host:internet"}) {
		t.Errorf("check:1 parents %v: its own host must stay first", p)
	}
	for _, key := range []string{"host:gateway", "host:internet", "host:box", "threshold:a", "check:2", "host:behind", "host:switch"} {
		if v := vantageOf(got, key); len(v) != 0 {
			t.Errorf("%s: vantage %v, want none", key, v)
		}
	}
	if p := parentsOf(got, "host:gateway"); !slices.Equal(p, []string{"host:switch"}) {
		t.Errorf("gateway parents %v changed", p)
	}
}

func TestWithVantageNothingNamed(t *testing.T) {
	nodes := []Node{probeNode("check:1")}
	for _, hosts := range [][]string{nil, {}, {"nobody"}} {
		got := WithVantage(slices.Clone(nodes), hosts)
		if len(got[0].Parents) != 0 || len(got[0].Vantage) != 0 {
			t.Errorf("hosts %v changed %+v", hosts, got[0])
		}
	}
}
