// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"slices"
	"testing"
)

func landingNodes() []Node {
	return []Node{
		{Key: "host:web1", Name: "web1", Host: "web1"},
		{Key: "host:web2", Name: "web2", Host: "web2"},
		{Key: "host:nas2", Name: "nas2", Host: "nas2"},
		{Key: "check:1", Name: "web1/health", Host: "web1", Parents: []string{"host:web1"}},
		{Key: "check:2", Name: "web1/cert", Host: "web1", Parents: []string{"host:web1"}},
		{Key: "check:2/notice", Name: "web1/cert", Host: "web1", Parents: []string{"host:web1"}},
		{Key: "check:3", Name: "ping", Parents: nil},
	}
}

func landingHosts() []HostAddress {
	return []HostAddress{{"web1", "192.0.2.10"}, {"web2", "192.0.2.20"}, {"nas2", "nas2.example.com"}}
}

func landParents(nodes []Node, key string) []string {
	for _, n := range nodes {
		if n.Key == key {
			return n.Parents
		}
	}
	return nil
}

func TestWithLandings(t *testing.T) {
	tests := []struct {
		name     string
		landings map[string]string
		hosts    []HostAddress
		mutate   func([]Node)
		want     map[string][]string // check key -> parents after
		lands    map[string]string
	}{
		{name: "one host: it becomes a parent", landings: map[string]string{"check:1": "192.0.2.20"}, hosts: landingHosts(),
			want: map[string][]string{"check:1": {"host:web1", "host:web2"}}, lands: map[string]string{"check:1": "web2"}},
		{name: "the notice object follows its check", landings: map[string]string{"check:2": "192.0.2.20"}, hosts: landingHosts(),
			want: map[string][]string{"check:2": {"host:web1", "host:web2"}, "check:2/notice": {"host:web1", "host:web2"}}, lands: map[string]string{"check:2": "web2"}},
		{name: "a standalone check gets it too", landings: map[string]string{"check:3": "192.0.2.20"}, hosts: landingHosts(),
			want: map[string][]string{"check:3": {"host:web2"}}, lands: map[string]string{"check:3": "web2"}},
		{name: "the address is compared as an IP", landings: map[string]string{"check:1": "::ffff:192.0.2.20"},
			hosts: []HostAddress{{"web2", " 192.0.2.20 "}}, want: map[string][]string{"check:1": {"host:web1", "host:web2"}}, lands: map[string]string{"check:1": "web2"}},
		{name: "its own host is its parent already", landings: map[string]string{"check:1": "192.0.2.10"}, hosts: landingHosts(),
			want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "a host whose address is a name is not matched", landings: map[string]string{"check:1": "192.0.2.99"}, hosts: landingHosts(),
			want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "two hosts with that address: no match", landings: map[string]string{"check:1": "192.0.2.20"},
			hosts: append(landingHosts(), HostAddress{"web3", "192.0.2.20"}), want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "loopback", landings: map[string]string{"check:1": "127.0.0.1"}, hosts: []HostAddress{{"web2", "127.0.0.1"}},
			want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "link-local", landings: map[string]string{"check:1": "169.254.1.1"}, hosts: []HostAddress{{"web2", "169.254.1.1"}},
			want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "unspecified", landings: map[string]string{"check:1": "0.0.0.0"}, hosts: []HostAddress{{"web2", "0.0.0.0"}},
			want: map[string][]string{"check:1": {"host:web1"}}},
		{name: "a host's own check has no node: nothing is added", landings: map[string]string{"check:9": "192.0.2.20"}, hosts: landingHosts(),
			want: map[string][]string{"host:web1": nil, "host:web2": nil}},
		{name: "a cycle is not made", landings: map[string]string{"check:1": "192.0.2.20"}, hosts: landingHosts(),
			mutate: func(ns []Node) { ns[1].Parents = []string{"check:1"} }, // web2 depends on the check
			want:   map[string][]string{"check:1": {"host:web1"}}},
		{name: "already declared by hand: nothing added, still said", landings: map[string]string{"check:1": "192.0.2.20"}, hosts: landingHosts(),
			mutate: func(ns []Node) { ns[3].Parents = []string{"host:web1", "host:web2"} },
			want:   map[string][]string{"check:1": {"host:web1", "host:web2"}}, lands: map[string]string{"check:1": "web2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := landingNodes()
			if tt.mutate != nil {
				tt.mutate(nodes)
			}
			got, lands := WithLandings(nodes, tt.landings, tt.hosts)
			for key, want := range tt.want {
				if p := landParents(got, key); !slices.Equal(p, want) {
					t.Errorf("parents of %s = %v, want %v", key, p, want)
				}
			}
			for _, n := range got {
				if len(n.Vantage) != 0 {
					t.Errorf("%s has a vantage %v: a landing is not one", n.Key, n.Vantage)
				}
			}
			if len(lands) != len(tt.lands) {
				t.Fatalf("lands = %v, want %v", lands, tt.lands)
			}
			for k, v := range tt.lands {
				if lands[k] != v {
					t.Errorf("lands[%s] = %q, want %q", k, lands[k], v)
				}
			}
		})
	}
}

func TestWithLandingsNothing(t *testing.T) {
	nodes := landingNodes()
	got, lands := WithLandings(nodes, nil, landingHosts())
	if len(lands) != 0 || len(got) != len(nodes) {
		t.Fatalf("got %v, %v", got, lands)
	}
}
