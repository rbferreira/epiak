// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/inventory"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// writeGauges writes one sample now of each series for host, as the agent's remote write would.
func writeGauges(e *env, host string, series map[string]float64, labelled map[string][2]string) {
	e.t.Helper()
	app := e.series.Appender(e.t.Context())
	ts := e.clock.Now().Add(-30 * time.Second).UnixMilli()
	for name, v := range series {
		l := tsstore.Labels("__name__", name, "job", "agent", "instance", host, "host", host)
		if _, err := app.Append(0, l, ts, v); err != nil {
			e.t.Fatal(err)
		}
	}
	for name, kv := range labelled {
		l := tsstore.Labels("__name__", name, "job", "agent", "instance", host, "host", host, kv[0], kv[1])
		if _, err := app.Append(0, l, ts, 1); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

// writeSources writes epiak_system_source for pairs of source and state.
func writeSources(e *env, host string, pairs ...string) {
	e.t.Helper()
	app := e.series.Appender(e.t.Context())
	ts := e.clock.Now().Add(-30 * time.Second).UnixMilli()
	for i := 0; i < len(pairs); i += 2 {
		l := tsstore.Labels("__name__", "epiak_system_source", "job", "agent", "instance", host, "host", host, "source", pairs[i], "state", pairs[i+1])
		if _, err := app.Append(0, l, ts, 1); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

// Spec 087: GET /hosts/{name}/health says what the host's series and incidents say, and links the
// incident of the item it concerns.
func TestHostHealth(t *testing.T) {
	e, admin, eng := liveEnv(t)
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	web := admin.do("GET", "/hosts/web1", nil)
	e.expect(admin.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", versionOf(web)), 200, "")

	// No agent, no series: nothing to say, and not an error.
	r := admin.do("GET", "/hosts/web1/health", nil)
	e.expect(r, 200, "")
	if items := r.body["items"].([]any); len(items) != 0 || r.body["attention"] != float64(0) {
		t.Fatalf("nothing known: %v", r.body)
	}
	e.expect(admin.do("GET", "/hosts/nobody/health", nil), 404, "")

	// An agent that sends the signals of spec 087, and an OOM kill that opened an incident.
	sqlExec(e, `INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at)
		SELECT id, 'abc', '2030-01-01T00:00:00Z', 'amd64', '2026-01-01T00:00:00Z' FROM hosts WHERE name = 'web1'`)
	now := e.clock.Now()
	sqlExec(e, `INSERT INTO thresholds (id, package, name, expr, op, unit, value, for_s, severity, default_value, default_for_s, default_severity)
		VALUES (4, 'linux', 'oom_kill', 'x', '>', '', 0, 0, 'medium', 0, 0, 'medium')`)
	key := "threshold:4/f3588e2e8f915d85"
	eng.Ensure(inventory.Node{Key: key, Name: "oom · web1", Parents: []string{"host:web1"}, Host: "web1", Severity: inventory.Medium, Quiet: true})
	eng.Report("host:web1", false, "", now)
	eng.Report(key, true, "1", now)
	e.clock.Advance(10 * time.Minute)
	eng.Report(key, true, "1", e.clock.Now())

	now = e.clock.Now()
	writeGauges(e, "web1", map[string]float64{
		"node_boot_time_seconds":      float64(now.Add(-3 * 24 * time.Hour).Unix()),
		"epiak_last_shutdown_clean":   1,
		"node_timex_sync_status":      1,
		"epiak_reboot_required":       0,
		"node_memory_SwapTotal_bytes": 0,
	}, nil)
	writeSources(e, "web1", "taint", "ok", "reboot_required", "ok", "shutdown", "ok", "updates", "unsupported")
	r = admin.do("GET", "/hosts/web1/health", nil)
	e.expect(r, 200, "")
	got := map[string]map[string]any{}
	var order []string
	for _, it := range r.body["items"].([]any) {
		m := it.(map[string]any)
		got[m["id"].(string)] = m
		order = append(order, m["id"].(string))
	}
	if got["boot"]["state"] != "ok" || got["boot"]["value"].(map[string]any)["shutdown"] != "clean" {
		t.Errorf("boot: %v", got["boot"])
	}
	if got["agent"]["state"] != "note" { // enrolled, not connected
		t.Errorf("agent: %v", got["agent"])
	}
	if got["kernel"] == nil || got["kernel"]["state"] != "ok" {
		t.Errorf("kernel: %v (order %v)", got["kernel"], order)
	}
	// The OOM series is absent: the agent said it can read the kernel, and did not: unknown.
	if got["oom"]["state"] != "unknown" {
		t.Errorf("oom: %v", got["oom"])
	}
	// The incident is there for an item the series cannot show: the reading is one of the engine.
	writeGauges(e, "web1", map[string]float64{"node_vmstat_oom_kill": 5}, nil)
	r = admin.do("GET", "/hosts/web1/health", nil)
	for _, it := range r.body["items"].([]any) {
		if m := it.(map[string]any); m["id"] == "oom" {
			if m["state"] != "attention" || m["severity"] != "medium" || m["incident"] == nil {
				t.Errorf("oom with an incident: %v", m)
			}
		}
	}
	if r.body["attention"] != float64(1) {
		t.Errorf("verdict: %v", r.body)
	}

	// A viewer reads it; nobody signed out does.
	e.expect(e.client().do("GET", "/hosts/web1/health", nil), 401, "")
}
