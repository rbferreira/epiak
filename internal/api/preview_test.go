// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

// fixedSeries answers every instant query with the same series.
type fixedSeries []query.Sample

func (f fixedSeries) Vector(context.Context, string, time.Time) ([]query.Sample, error) {
	return f, nil
}

// The cost of a package for a host (spec 005, FR-006): exact from no package, estimated back.
func TestPackagePreview(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	agent := func(name string, kv ...string) query.Sample {
		l := map[string]string{"__name__": name, "job": "node", "host": "web1"}
		for i := 0; i+1 < len(kv); i += 2 {
			l[kv[i]] = kv[i+1]
		}
		return query.Sample{Labels: l}
	}
	e.api.Query = fixedSeries{
		agent("node_load1"), agent("node_cpu_seconds_total", "mode", "idle"), agent("node_cpu_seconds_total", "mode", "nice"),
		agent("node_network_receive_bytes_total", "device", "veth1"), agent("go_goroutines"),
		{Labels: map[string]string{"__name__": "epiak_check_up", "host": "web1", "check": "ping"}},
	}
	// web1 has no package: the agent sends everything, and Linux keeps load and idle CPU.
	r := a.do("GET", "/hosts/web1/package-preview?package=linux", nil)
	e.expect(r, 200, "")
	if r.body["series_now"] != 6.0 || r.body["series_after"] != 3.0 || r.body["asks_confirmation"] != false {
		t.Fatalf("to linux: %v", r.body)
	}
	if r.body["disk_after_bytes"].(float64) >= r.body["disk_now_bytes"].(float64) {
		t.Fatalf("disk: %v", r.body)
	}
	if r = a.do("GET", "/hosts/web1/package-preview?package=none", nil); r.body["series_after"] != 6.0 {
		t.Fatalf("to none from none: %v", r.body)
	}
	e.expect(a.do("GET", "/hosts/web1/package-preview?package=proxmox", nil), 422, "invalid_choice")

	// With Linux, going back to none grows: estimated with the lab VM's ratio, and confirmed first.
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", "1"), 200, "")
	r = a.do("GET", "/hosts/web1/package-preview?package=none", nil)
	if r.body["series_after"].(float64) <= 6 || r.body["asks_confirmation"] != true {
		t.Fatalf("to none from linux: %v", r.body)
	}
}

// Spec 081, FR-032: the series of a host's containers are counted as they are, not scaled by the
// ratio of the lab VM, which runs no Docker; the answer says how many they are.
func TestPackagePreviewCountsContainers(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", "1"), 200, "")
	agent := func(name string, kv ...string) query.Sample {
		l := map[string]string{"__name__": name, "job": "node", "host": "web1"}
		for i := 0; i+1 < len(kv); i += 2 {
			l[kv[i]] = kv[i+1]
		}
		return query.Sample{Labels: l}
	}
	series := fixedSeries{agent("node_load1"), agent("epiak_docker_up")}
	for _, c := range []string{"a", "b", "c"} {
		series = append(series, agent("epiak_container_running", "container", c), agent("epiak_container_memory_working_set_bytes", "container", c))
	}
	e.api.Query = series
	r := a.do("GET", "/hosts/web1/package-preview?package=none", nil)
	e.expect(r, 200, "")
	if r.body["container_series"] != 7.0 || r.body["series_now"] != 8.0 {
		t.Fatalf("container series: %v", r.body)
	}
	// Only node_load1 is scaled to what the agent sends with no package: the 7 container series stay 7.
	if after := r.body["series_after"].(float64); after < 8 || after > 7+8 {
		t.Fatalf("to none: %v", r.body)
	}
	if r = a.do("GET", "/hosts/web1/package-preview?package=linux", nil); r.body["series_after"] != 8.0 || r.body["container_series"] != 7.0 {
		t.Fatalf("to linux from linux: %v", r.body)
	}
}
