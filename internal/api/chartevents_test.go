// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/url"
	"strconv"
	"testing"
	"time"
)

// Spec 043: the events drawn on a chart.
func TestChartEvents(t *testing.T) {
	e, a, ids := bulkFixture(t)
	now := e.clock.Now().UTC()
	f := func(d time.Duration) string { return now.Add(d).Format("2006-01-02T15:04:05.000Z") }

	sqlExec(e, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at, resolution) VALUES
		(1, 'host:web1', 'web1', 'high', 'resolved', ?, ?, 'recovered'),
		(2, 'agent:web1', 'web1', 'medium', 'open', ?, NULL, NULL),
		(3, 'host:db1', 'db1', 'high', 'open', ?, NULL, NULL),
		(4, 'host:web1', 'web1', 'high', 'resolved', ?, ?, 'recovered')`,
		f(-3*time.Hour), f(-2*time.Hour), f(-30*time.Minute), f(-30*time.Minute), f(-30*24*time.Hour), f(-29*24*time.Hour))
	sqlExec(e, `INSERT INTO action_runs (host, action, requested_by, requested_at, state) VALUES ('web1', 'restart-nginx', 'alex', ?, 'done'), ('db1', 'x', 'alex', ?, 'done')`,
		f(-90*time.Minute), f(-90*time.Minute))
	sqlExec(e, `INSERT INTO agent_updates (host, from_version, to_version, state, started_at) VALUES ('web1', '0.0.13', '0.0.14', 'done', ?)`, f(-100*time.Minute))
	sqlExec(e, `INSERT INTO maintenance (object, kind, starts_at, ends_at, created_by, created_at, updated_at) VALUES ('host:web1', 'once', ?, ?, 'admin', 'x', 'x')`,
		f(-4*time.Hour), f(-3*time.Hour-30*time.Minute))
	sqlExec(e, `INSERT INTO audit_log (at, actor_kind, actor_name, action, object, detail) VALUES
		(?, 'user', 'admin', 'host.update', 'host:web1', '{"fields":["address"]}'),
		(?, 'user', 'admin', 'login', NULL, '{}'),
		(?, 'user', 'admin', 'host.update', 'host:db1', '{}')`, f(-10*time.Minute), f(-9*time.Minute), f(-8*time.Minute))
	if err := e.api.Windows.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	q := func(object string, from, to time.Duration) string {
		return "/chart-events?" + url.Values{"object": {object}, "from": {f(from)}, "to": {f(to)}}.Encode()
	}
	kinds := func(r resp) []string {
		var out []string
		for _, x := range r.list {
			out = append(out, x.(map[string]any)["kind"].(string))
		}
		return out
	}
	r := a.do("GET", q("host:web1", -6*time.Hour, time.Minute), nil)
	e.expect(r, 200, "")
	want := []string{"maintenance", "incident_opened", "incident_resolved", "agent_update", "action_run", "incident_opened", "config_change", "config_change"} // the last is the host's own creation
	got := kinds(r)
	if len(got) != len(want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events %v, want %v", got, want)
		}
	}
	if m := r.list[0].(map[string]any); m["until"] == nil {
		t.Errorf("maintenance has no end: %v", m)
	}

	// The range is respected: the incident of a month ago is not in the last six hours, and it is in 40 days.
	if n := len(a.do("GET", q("host:web1", -40*24*time.Hour, -20*24*time.Hour), nil).list); n != 2 {
		t.Errorf("40 days ago: %d events, want the incident's 2", n)
	}
	// A check has its own incidents only.
	e.expect(a.do("GET", q("check:"+strconv.FormatInt(ids["site"], 10), -6*time.Hour, time.Minute), nil), 200, "")

	// A viewer sees no audit entries.
	e.expect(a.do("POST", "/users", map[string]any{"username": "eye", "password": newPassword, "role": "viewer"}), 201, "")
	v := e.client()
	e.expect(v.login("eye", newPassword), 200, "")
	for _, k := range kinds(v.do("GET", q("host:web1", -6*time.Hour, time.Minute), nil)) {
		if k == "config_change" {
			t.Errorf("a viewer was shown the audit log")
		}
	}

	// Bad input.
	e.expect(a.do("GET", q("router", -time.Hour, 0), nil), 400, "invalid_input")
	e.expect(a.do("GET", q("host:web1", 0, -time.Hour), nil), 400, "invalid_input")
	e.expect(a.do("GET", q("host:web1", -500*24*time.Hour, 0), nil), 400, "out_of_range")
	e.expect(a.do("GET", "/chart-events?object=host:web1", nil), 400, "invalid_input")
}

// Spec 087: a host's reboots and OOM kills are on its charts, and nobody else's.
func TestChartEventsHostEvents(t *testing.T) {
	e, a, _ := bulkFixture(t)
	now := e.clock.Now().UTC()
	f := func(d time.Duration) string { return now.Add(d).Format("2006-01-02T15:04:05.000Z") }
	for _, ev := range []struct{ host, kind, key, at, detail string }{
		{"web1", "reboot", "reboot:aa", f(-2 * time.Hour), `{"shutdown":"unclean"}`},
		{"web1", "oom_kill", "oom:aa:1", f(-30 * time.Minute), `{"process":"java","scope":"cgroup"}`},
		{"web1", "events_dropped", "dropped:x", f(-20 * time.Minute), `{"count":"4"}`},
		{"web1", "reboot", "reboot:old", f(-48 * time.Hour), `{}`},
		{"db1", "reboot", "reboot:bb", f(-1 * time.Hour), `{"shutdown":"clean"}`},
		{"web1", "container_image_changed", "c:image:web", f(-10 * time.Minute), `{"container":"web","image":"nginx:1"}`}, // spec 081
	} {
		sqlExec(e, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = ?`,
			ev.at, ev.kind, ev.key, ev.detail, ev.at, ev.host)
	}
	r := a.do("GET", "/chart-events?"+url.Values{"object": {"host:web1"}, "from": {f(-6 * time.Hour)}, "to": {f(time.Minute)}}.Encode(), nil)
	e.expect(r, 200, "")
	var kinds []string
	var oom map[string]any
	for _, x := range r.list {
		m := x.(map[string]any)
		switch m["kind"] {
		case "reboot", "oom_kill", "container_image_changed":
			kinds = append(kinds, m["kind"].(string))
			if m["kind"] == "oom_kill" {
				oom = m["detail"].(map[string]any)
			}
		case "events_dropped":
			t.Error("the count of dropped events is drawn")
		}
	}
	if len(kinds) != 3 || kinds[0] != "reboot" || kinds[1] != "oom_kill" || kinds[2] != "container_image_changed" || oom["process"] != "java" {
		t.Errorf("events %v, oom %v", kinds, oom)
	}
}

// A host whose containers churn does not push its reboot off the chart: the machine's events and
// its containers' are capped apart (review of spec 081, finding 6).
func TestChartEventsRebootBehindManyContainerEvents(t *testing.T) {
	e, a, _ := bulkFixture(t)
	now := e.clock.Now().UTC()
	f := func(d time.Duration) string { return now.Add(d).Format("2006-01-02T15:04:05.000Z") }
	for i := 0; i < 520; i++ {
		at := f(-3*time.Hour + time.Duration(i)*10*time.Second)
		sqlExec(e, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) SELECT id, ?, 'container_exited', ?, '{"container":"job"}', ? FROM hosts WHERE name = 'web1'`,
			at, "c:"+strconv.Itoa(i), at)
	}
	sqlExec(e, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at) SELECT id, ?, 'reboot', 'reboot:late', '{"shutdown":"unclean"}', ? FROM hosts WHERE name = 'web1'`,
		f(-5*time.Minute), f(-5*time.Minute))
	r := a.do("GET", "/chart-events?"+url.Values{"object": {"host:web1"}, "from": {f(-6 * time.Hour)}, "to": {f(time.Minute)}}.Encode(), nil)
	e.expect(r, 200, "")
	found := false
	for _, x := range r.list {
		found = found || x.(map[string]any)["kind"] == "reboot"
	}
	if !found {
		t.Errorf("the reboot is not on the chart behind %d events", len(r.list))
	}
}
