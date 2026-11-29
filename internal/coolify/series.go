// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package coolify

import (
	"slices"
	"strings"
)

// Sample is one series of a read and its value. Labels are name, value pairs sorted by name,
// __name__ first, as store.Labels takes them.
type Sample struct {
	Labels []string
	Value  float64
}

// Get returns the value of a label, or "".
func (s Sample) Get(name string) string {
	for i := 0; i+1 < len(s.Labels); i += 2 {
		if s.Labels[i] == name {
			return s.Labels[i+1]
		}
	}
	return ""
}

// Key identifies the series among a read's.
func (s Sample) Key() string { return strings.Join(s.Labels, "\xff") }

// Series turns a read into series (spec 012, plan.md "Data model"). Every series carries the
// instance's name in the label coolify, and those of a server or a resource its id and the host
// they belong to, when hostOf knows it. Nothing but names, ids, states and counts is written: no
// field of an answer that is not read into the snapshot can reach storage.
func (s *Snapshot) Series(instance string, hostOf func(id string) string) []Sample {
	var out []Sample
	add := func(name string, v float64, host string, kv ...string) {
		pairs := append([]string{"__name__", name, "coolify", instance}, kv...)
		if host != "" {
			pairs = append(pairs, "host", host)
		}
		out = append(out, Sample{Labels: sortPairs(pairs), Value: v})
	}
	host := func(id string) string {
		if hostOf == nil {
			return ""
		}
		return hostOf(id)
	}

	add("coolify_version_info", 1, "", "version", s.Version)

	names := map[string]string{} // server uuid → name
	onServer := map[string]int{}
	for _, r := range s.Resources {
		onServer[r.ServerUUID]++
	}
	for _, sv := range s.Servers {
		names[sv.UUID] = sv.Name
		h := host(sv.ID())
		add("coolify_up", b2f(!sv.Down()), h, "id", sv.ID())
		add("coolify_server_info", 1, h, "id", sv.ID(), "ip", sv.IP, "name", sv.Name)
		add("coolify_server_resources", float64(onServer[sv.UUID]), h, "id", sv.ID())
	}
	type group struct{ kind, state string }
	counts := map[group]int{}
	for _, r := range s.Resources {
		h := host(r.ID())
		add("coolify_up", b2f(r.Up()), h, "id", r.ID())
		add("coolify_resource_info", 1, h, "health", r.Health, "id", r.ID(), "name", r.Name,
			"server", names[r.ServerUUID], "state", r.State, "type", r.TypeLabel())
		counts[group{r.TypeLabel(), r.State}]++
	}
	for g, n := range counts {
		add("coolify_resources", float64(n), "", "state", g.state, "type", g.kind)
	}
	return out
}

// TypeLabel is the resource's type as the series name it: application, service, or the
// database's engine ("postgresql").
func (r Resource) TypeLabel() string {
	if r.Kind == KindDatabase && r.Engine != "" {
		return r.Engine
	}
	return r.Kind
}

// sortPairs orders name, value pairs by name.
func sortPairs(p []string) []string {
	idx := make([]int, len(p)/2)
	for i := range idx {
		idx[i] = i * 2
	}
	slices.SortFunc(idx, func(a, b int) int { return strings.Compare(p[a], p[b]) })
	out := make([]string, 0, len(p))
	for _, i := range idx {
		out = append(out, p[i], p[i+1])
	}
	return out
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
