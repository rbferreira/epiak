// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/db"
)

func adminClient(e *env) *client {
	c := e.client()
	e.expect(c.login(auth.DefaultAdminName, newPassword), 200, "")
	return c
}

func versionOf(r resp) string { return fmt.Sprint(int64(r.body["version"].(float64))) }

func TestHostsAndChecks(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/hosts", map[string]any{"name": "router", "address": "192.0.2.1"})
	e.expect(r, 201, "")
	if r.body["host_check"] != "ping" || r.body["state"] != "unknown" {
		t.Fatalf("host: %v", r.body)
	}
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "depends_on": []string{"router"}}), 201, "")
	r = a.do("POST", "/checks", map[string]any{"host": "web1", "name": "site", "type": "http",
		"params": map[string]any{"url": "https://web1.example.com/", "auth_kind": "bearer"}, "secret": "tok"})
	e.expect(r, 201, "")
	if r.body["has_secret"] != true || r.body["confirm_s"] != float64(60) || r.body["secret"] != nil || r.body["state"] != "unknown" {
		t.Errorf("check: %v", r.body)
	}
	if r.body["recover_s"] != float64(0) {
		t.Errorf("recover_s defaults to off: %v", r.body["recover_s"])
	}
	site := int64(r.body["id"].(float64))
	e.expect(a.do("POST", "/checks", map[string]any{"host": "web1", "name": "slow", "type": "tcp",
		"params": map[string]any{"address": "192.0.2.10", "port": 80}, "recover_s": 4000}), 400, "out_of_range")
	r = a.do("POST", "/checks", map[string]any{"host": "web1", "name": "steady", "type": "tcp",
		"params": map[string]any{"address": "192.0.2.10", "port": 80}, "recover_s": 90})
	e.expect(r, 201, "")
	if r.body["recover_s"] != float64(90) {
		t.Errorf("recover_s: %v", r.body["recover_s"])
	}
	r = a.do("GET", "/checks?host=web1", nil)
	if r.status != 200 || len(r.list) != 3 {
		t.Fatalf("checks of web1: %d %v", r.status, r.list)
	}

	// A cycle is refused, and the message names it.
	r = a.do("GET", "/hosts/router", nil)
	r = a.do("PATCH", "/hosts/router", map[string]any{"depends_on": []string{"web1"}}, "If-Match", versionOf(r))
	e.expect(r, 400, "dependency_cycle")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "router → web1 → router") {
		t.Errorf("cycle message: %q", msg)
	}
	e.expect(a.do("POST", "/checks", map[string]any{"host": "web1", "name": "bad", "type": "tcp"}), 400, "out_of_range")

	// Deleting a host removes the dependencies on it, each one audited.
	r = a.do("GET", "/hosts/router", nil)
	e.expect(a.do("DELETE", "/hosts/router", nil, "If-Match", versionOf(r)), 204, "")
	r = a.do("GET", "/hosts/web1", nil)
	if deps := r.body["depends_on"].([]any); len(deps) != 0 {
		t.Errorf("dependency left: %v", deps)
	}
	r = a.do("GET", "/audit?action=host.update", nil)
	if len(r.list) != 1 {
		t.Errorf("audit of the removed dependency: %v", r.list)
	}
	r = a.do("GET", fmt.Sprintf("/checks/%d", site), nil)
	e.expect(a.do("DELETE", fmt.Sprintf("/checks/%d", site), nil, "If-Match", versionOf(r)), 204, "")
}

func TestIncidentsAndAcknowledgment(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	before := e.clock.Now()
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:pve1", true, "no reply to ping", e.clock.Now())
	}
	r := a.do("GET", "/incidents", nil)
	if r.status != 200 || len(r.list) != 1 {
		t.Fatalf("incidents: %d %v", r.status, r.list)
	}
	inc := r.list[0].(map[string]any)
	id := int64(inc["id"].(float64))
	if inc["root"] != "host:pve1" || inc["severity"] != "critical" || inc["state"] != "open" {
		t.Errorf("incident: %v", inc)
	}
	if r := a.do("GET", "/hosts/pve1", nil); r.body["state"] != "down" {
		t.Errorf("host state: %v", r.body["state"])
	}
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("POST", fmt.Sprintf("/incidents/%d/ack", id), nil), 403, "forbidden")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	r = op.do("POST", fmt.Sprintf("/incidents/%d/ack", id), nil)
	e.expect(r, 200, "")
	if r.body["acknowledged_by"] != "op" {
		t.Errorf("ack: %v", r.body)
	}
	r = viewer.do("GET", fmt.Sprintf("/incidents/%d", id), nil)
	tl, _ := r.body["timeline"].([]any)
	var kinds []string
	for _, ev := range tl {
		kinds = append(kinds, ev.(map[string]any)["kind"].(string))
	}
	if !strings.Contains(strings.Join(kinds, ","), "opened") || !strings.Contains(strings.Join(kinds, ","), "acknowledged") {
		t.Errorf("timeline: %v", kinds)
	}
	if _, ok := r.body["notifications"].([]any); !ok {
		t.Errorf("notifications: %v", r.body["notifications"])
	}
	eng.Report("host:pve1", false, "", e.clock.Now())
	e.expect(op.do("POST", fmt.Sprintf("/incidents/%d/ack", id), nil), 409, "incident_not_open")
	if r := a.do("GET", "/incidents?state=resolved", nil); len(r.list) != 1 {
		t.Errorf("resolved: %v", r.list)
	}
	// A period ends with until: an incident that opened after it is left out.
	if r := a.do("GET", "/incidents?state=resolved&until="+before.Format(time.RFC3339Nano), nil); r.status != 200 || len(r.list) != 0 {
		t.Errorf("until: %d %v", r.status, r.list)
	}
	e.expect(a.do("GET", "/incidents?until=yesterday", nil), 400, "invalid_input")
	// Epiak's own reasons are stored coded, and read in the reader's language.
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:pve1", true, "@blips|15|1800", e.clock.Now())
	}
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 1 || r.list[0].(map[string]any)["reason"] != "15 short failures in 30 min" {
		t.Errorf("reason: %v", r.list)
	}
}

func TestMaintenanceAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	r := a.do("POST", "/maintenance", map[string]any{"object": "host:pve1", "kind": "switch", "active": true, "note": "kernel update"})
	e.expect(r, 201, "")
	if r.body["active_now"] != true || r.body["created_by"] != "admin" {
		t.Fatalf("switch: %v", r.body)
	}
	if r := a.do("GET", "/hosts/pve1", nil); r.body["state"] != "maintenance" {
		t.Errorf("host state in maintenance: %v", r.body["state"])
	}
	id := int64(r.body["id"].(float64))
	e.clock.Advance(time.Minute)
	r = a.do("PATCH", fmt.Sprintf("/maintenance/%d", id), map[string]any{"active": false}, "If-Match", versionOf(r))
	e.expect(r, 200, "")
	if r.body["active_now"] != false {
		t.Errorf("switched off: %v", r.body)
	}
	r = a.do("POST", "/maintenance", map[string]any{"object": "host:pve1", "kind": "weekly", "weekdays": []string{"sun"},
		"local_start": "02:00", "duration_s": 7200})
	e.expect(r, 201, "")
	if r.body["next_start"] == nil {
		t.Errorf("weekly: %v", r.body)
	}
	e.expect(a.do("POST", "/maintenance", map[string]any{"object": "host:none", "kind": "switch"}), 400, "invalid_object")
	e.expect(a.do("DELETE", fmt.Sprintf("/maintenance/%d", id), nil, "If-Match", "2"), 204, "")
}

// A one-off window that is running ends now with {"active": false} and keeps its start (spec 032):
// the time it covered stays on record. One that has not started has nothing to end.
func TestMaintenanceEndOnce(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	now := e.clock.Now()
	r := a.do("POST", "/maintenance", map[string]any{"object": "host:pve1", "kind": "once",
		"starts_at": now.Format(time.RFC3339), "ends_at": now.Add(time.Hour).Format(time.RFC3339)})
	e.expect(r, 201, "")
	id := int64(r.body["id"].(float64))
	if r.body["active_now"] != true {
		t.Fatalf("once: %v", r.body)
	}
	e.clock.Advance(10 * time.Minute)
	r = a.do("PATCH", fmt.Sprintf("/maintenance/%d", id), map[string]any{"active": false}, "If-Match", versionOf(r))
	e.expect(r, 200, "")
	if r.body["active_now"] != false || r.body["starts_at"] == nil {
		t.Errorf("ended: %v", r.body)
	}
	if h := a.do("GET", "/hosts/pve1", nil); h.body["state"] == "maintenance" {
		t.Errorf("the host is still in maintenance: %v", h.body["state"])
	}
	// Not started yet: ending it would put its end before its start.
	later := e.clock.Now().Add(2 * time.Hour)
	r = a.do("POST", "/maintenance", map[string]any{"object": "host:pve1", "kind": "once",
		"starts_at": later.Format(time.RFC3339), "ends_at": later.Add(time.Hour).Format(time.RFC3339)})
	e.expect(r, 201, "")
	e.expect(a.do("PATCH", fmt.Sprintf("/maintenance/%d", int64(r.body["id"].(float64))), map[string]any{"active": false}, "If-Match", versionOf(r)), 400, "window_order")
}

// The next runs of a window not saved yet, as the maintenance screen shows them (spec 006, R9).
func TestMaintenancePreview(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	before := len(a.do("GET", "/maintenance", nil).list)
	runs := func(body map[string]any) []any {
		r := a.do("POST", "/maintenance/preview", body)
		e.expect(r, 200, "")
		return r.body["runs"].([]any)
	}
	weekly := runs(map[string]any{"object": "host:pve1", "kind": "weekly", "weekdays": []string{"sun"}, "local_start": "02:00", "duration_s": 7200})
	if len(weekly) != 5 {
		t.Fatalf("weekly: %v", weekly)
	}
	var last time.Time
	for _, x := range weekly {
		run := x.(map[string]any)
		start, _ := time.Parse(time.RFC3339, run["starts_at"].(string))
		end, _ := time.Parse(time.RFC3339, run["ends_at"].(string))
		if start.Weekday() != time.Sunday || start.Hour() != 2 || end.Sub(start) != 2*time.Hour || !start.After(last) {
			t.Errorf("weekly run: %v", run)
		}
		if !last.IsZero() && start.Sub(last) != 7*24*time.Hour {
			t.Errorf("weekly runs a week apart: %v after %v", start, last)
		}
		last = start
	}
	monthly := runs(map[string]any{"object": "host:pve1", "kind": "cron", "cron": "0 3 1 * *", "duration_s": 3600})
	for _, x := range monthly {
		start, _ := time.Parse(time.RFC3339, x.(map[string]any)["starts_at"].(string))
		if start.Day() != 1 || start.Hour() != 3 {
			t.Errorf("cron run: %v", start)
		}
	}
	if len(monthly) != 5 {
		t.Errorf("cron: %v", monthly)
	}
	// Every run of the coming month, for the calendar: a daily window has about 31.
	if daily := runs(map[string]any{"object": "host:pve1", "kind": "cron", "cron": "0 4 * * *", "duration_s": 600}); len(daily) < 30 || len(daily) > 32 {
		t.Errorf("daily: %d runs", len(daily))
	}
	e.expect(a.do("POST", "/maintenance/preview", map[string]any{"object": "host:pve1", "kind": "cron", "cron": "every day", "duration_s": 60}), 400, "invalid_cron")
	e.expect(a.do("POST", "/maintenance/preview", map[string]any{"object": "host:none", "kind": "switch"}), 400, "invalid_object")
	if n := len(a.do("GET", "/maintenance", nil).list); n != before {
		t.Errorf("a preview stored a window: %d, was %d", n, before)
	}
	viewer := e.client()
	e.expect(a.do("POST", "/users", map[string]any{"username": "v", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(viewer.login("v", newPassword), 200, "")
	e.expect(viewer.do("POST", "/maintenance/preview", map[string]any{"object": "host:pve1", "kind": "switch"}), 403, "forbidden")
}

func TestChannelsAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("POST", "/channels", map[string]any{"name": "hook", "kind": "webhook", "url": "https://hooks.example.com/epiak"})
	e.expect(r, 201, "")
	once, _ := r.body["secret_once"].(string)
	if len(once) < 40 || r.body["has_secret"] != true {
		t.Fatalf("webhook: %v", r.body)
	}
	id := int64(r.body["id"].(float64))
	if r := a.do("GET", fmt.Sprintf("/channels/%d", id), nil); r.body["secret_once"] != nil {
		t.Error("the secret is shown again")
	}
	e.expect(a.do("POST", "/channels", map[string]any{"name": "tg", "kind": "telegram", "chat_id": "-1001", "secret": "x"}), 400, "invalid_bot_token")
	r = a.do("POST", "/channels", map[string]any{"name": "tg", "kind": "telegram", "chat_id": "-1001",
		"secret": "123456:" + strings.Repeat("a", 30), "templates": map[string]string{"opened": "{severity_marker} {target} caiu"}})
	e.expect(r, 201, "")
	tg := int64(r.body["id"].(float64))
	r = a.do("POST", fmt.Sprintf("/channels/%d/preview", tg), map[string]any{"event": "opened"})
	if r.status != 200 || r.body["text"] != "🔴 pve1 caiu" {
		t.Errorf("preview: %v", r.body)
	}
	e.expect(a.do("POST", fmt.Sprintf("/channels/%d/preview", tg), map[string]any{"event": "opened", "template": "{nope}"}), 400, "unknown_template_variable")
	r = a.do("GET", "/templates", nil)
	if vars, _ := r.body["variables"].([]any); len(vars) < 10 {
		t.Errorf("templates: %v", r.body)
	}
	e.expect(a.do("GET", "/deliveries", nil), 200, "")
}

// An administrator chooses a host's package, or gives the choice back; the host shows its
// package's charts (spec 005, FR-003, research R8).
func TestHostPackage(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1"}), 201, "")
	r := a.do("GET", "/hosts/web1", nil)
	if charts, _ := r.body["charts"].([]any); r.body["package"] != nil || r.body["package_chosen_by"] != "auto" || len(charts) != 0 {
		t.Fatalf("new host: %v", r.body)
	}
	version := r.header.Get("ETag")
	r = a.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["package"] != "linux" || r.body["package_chosen_by"] != "admin" {
		t.Errorf("chosen: %v", r.body)
	}
	r = a.do("GET", "/hosts/web1", nil)
	charts, _ := r.body["charts"].([]any)
	if len(charts) < 7 { // the Linux package has about twenty; the first is the CPU
		t.Fatalf("charts: %v", r.body["charts"])
	}
	first := charts[0].(map[string]any)
	series := first["series"].([]any)[0].(map[string]any)
	if first["id"] != "cpu" || !strings.Contains(series["expr"].(string), `host="web1"`) {
		t.Errorf("first chart: %v", first)
	}
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"package": "freebsd"}, "If-Match", r.header.Get("ETag")), 422, "invalid_choice")
	r = a.do("PATCH", "/hosts/web1", map[string]any{"package": "auto"}, "If-Match", r.header.Get("ETag"))
	e.expect(r, 200, "")
	if r.body["package_chosen_by"] != "auto" {
		t.Errorf("back to auto: %v", r.body)
	}
}

// Spec 051: dependencies on any object, through the API.
func TestDependenciesOnAnyObjectAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.5"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "app1", "address": "192.0.2.6"}), 201, "")
	r := a.do("POST", "/checks", map[string]any{"host": "db1", "name": "sql", "type": "tcp", "params": map[string]any{"port": 5432}})
	e.expect(r, 201, "")
	sql := fmt.Sprintf("check:%d", int64(r.body["id"].(float64)))
	r = a.do("POST", "/checks", map[string]any{"host": "app1", "name": "web", "type": "tcp", "params": map[string]any{"port": 443},
		"depends_on": []string{sql}})
	e.expect(r, 201, "")
	web := fmt.Sprintf("check:%d", int64(r.body["id"].(float64)))
	if deps, _ := r.body["depends_on"].([]any); len(deps) != 1 || deps[0] != sql {
		t.Errorf("depends_on: %v", r.body["depends_on"])
	}
	// The database check may not depend on the application: a cycle, named.
	id := strings.TrimPrefix(sql, "check:")
	r = a.do("GET", "/checks/"+id, nil)
	r = a.do("PATCH", "/checks/"+id, map[string]any{"depends_on": []string{web}}, "If-Match", versionOf(r))
	e.expect(r, 400, "dependency_cycle")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "db1/sql → app1/web → db1/sql") {
		t.Errorf("cycle message: %q", msg)
	}
	r = a.do("GET", "/checks/"+id, nil)
	e.expect(a.do("PATCH", "/checks/"+id, map[string]any{"depends_on": []string{"check:424242"}}, "If-Match", versionOf(r)), 400, "unknown_dependency")

	r = a.do("GET", "/dependencies/candidates?q=WEB&exclude="+sql, nil)
	if r.status != 200 || len(r.list) != 0 {
		t.Errorf("web depends on sql, so it cannot be chosen by sql: %v", r.list)
	}
	r = a.do("GET", "/dependencies/candidates?q=sql", nil)
	if r.status != 200 || len(r.list) != 1 {
		t.Fatalf("candidates: %v", r.list)
	}
	if c, _ := r.list[0].(map[string]any); c["ref"] != sql || c["kind"] != "check" || c["label"] != "db1/sql" {
		t.Errorf("candidate: %v", r.list[0])
	}
}

// TestIncidentsOfAHostAndWhatIsOnIt (#464): asked by host, the list has the incident of a check of
// the host too; asked by object, only what is about the host itself.
func TestIncidentsOfAHostAndWhatIsOnIt(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db1", "address": "192.0.2.5"}), 201, "")
	r := a.do("POST", "/checks", map[string]any{"host": "db1", "name": "sql", "type": "tcp", "params": map[string]any{"port": 5432}})
	e.expect(r, 201, "")
	sqlExec(e, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at, resolution)
		VALUES (41, ?, 'db1/sql', 'high', 'resolved', ?, ?, 'recovered')`, fmt.Sprintf("check:%d", int64(r.body["id"].(float64))),
		db.FormatTime(e.clock.Now().Add(-time.Hour)), db.FormatTime(e.clock.Now().Add(-23*time.Minute)))
	for q, want := range map[string]int{"host=db1&state=all": 1, "host=db1": 0, "object=host:db1&state=all": 0, "host=db&state=all": 0} {
		if r := a.do("GET", "/incidents?"+q, nil); r.status != 200 || len(r.list) != want {
			t.Errorf("%s: %d %v, want %d", q, r.status, r.list, want)
		}
	}
}

// TestEveryIncidentNamesItsHost (#424): whatever its object, an incident's answer says the host it
// is about, so its page always leads there.
func TestEveryIncidentNamesItsHost(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	id := openIncident(t, e, a) // about host:pve1
	if r := a.do("GET", fmt.Sprintf("/incidents/%d", id), nil); r.body["host"] != "pve1" {
		t.Errorf("a host's incident names %v", r.body["host"])
	}
	ctx := context.Background()
	for _, c := range []struct{ root, name, want string }{
		{"host:pve1", "pve1", "pve1"},
		{"container:docker1/db", "@container|docker1|db", "docker1"}, // gone, its key says where it ran
		{"threshold:9/0123456789abcdef", "@linux_port_exposed|pve1|tcp|2049", "pve1"},
		{"threshold:9/0123456789abcdef", "@linux_port_exposed|nope|tcp|2049", ""}, // no such host: no link
		{"threshold:9/0123456789abcdef", "a name", ""},
	} {
		if got := e.api.hostOfIncident(ctx, c.root, c.name); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.root, c.name, got, c.want)
		}
	}
}
