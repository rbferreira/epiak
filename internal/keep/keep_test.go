// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package keep

import "testing"

func TestKeep(t *testing.T) {
	s, err := Compile([]Rule{
		{Name: "node_cpu_seconds_total", Match: map[string]string{"mode": "idle|user"}},
		{Name: "node_network_receive_bytes_total", Drop: map[string]string{"device": "lo|veth.*"}},
		{Name: "epiak_.*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	labels := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, tc := range []struct {
		name   string
		labels map[string]string
		want   bool
	}{
		{"node_cpu_seconds_total", map[string]string{"mode": "idle"}, true},
		{"node_cpu_seconds_total", map[string]string{"mode": "nice"}, false},
		{"node_cpu_seconds_total", map[string]string{}, false}, // no mode: the match fails
		{"node_network_receive_bytes_total", map[string]string{"device": "eth0"}, true},
		{"node_network_receive_bytes_total", map[string]string{"device": "veth12ab"}, false},
		{"node_network_receive_bytes_total", map[string]string{"device": "lo0"}, true}, // whole value: "lo" is not "lo0"
		{"epiak_version", nil, true},
		{"node_cpu_seconds_total_extra", map[string]string{"mode": "idle"}, false}, // whole name
		{"go_goroutines", nil, false},
	} {
		if got := s.Keep(tc.name, labels(tc.labels)); got != tc.want {
			t.Errorf("%s %v: %v, want %v", tc.name, tc.labels, got, tc.want)
		}
	}
}

func TestCompileErrors(t *testing.T) {
	for _, rules := range [][]Rule{
		{{Name: ""}},
		{{Name: "node_("}},
		{{Name: "x", Match: map[string]string{"mode": "["}}},
		{{Name: "x", Drop: map[string]string{"device": ""}}},
	} {
		if _, err := Compile(rules); err == nil {
			t.Errorf("%+v: no error", rules)
		}
	}
	if s, err := Compile(nil); err != nil || !s.Empty() || s.Keep("x", func(string) string { return "" }) {
		t.Errorf("empty set: %v", err)
	}
}
