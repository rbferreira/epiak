// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/query"
	tsstore "github.com/rbferreira/epiak/internal/store"
)

// Spec 036: renaming a host.

func sqlExec(e *env, query string, args ...any) {
	e.t.Helper()
	err := e.api.DB.Write(e.t.Context(), func(tx *sql.Tx) error { _, err := tx.Exec(query, args...); return err })
	if err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

// writeCPU writes a counter of idle CPU time that grows by half a second per second, for host,
// from fromMin to toMin minutes before now, one sample every 15 seconds. The counter is the same
// process's across a rename: it continues where it was, whatever the name.
func writeCPU(e *env, host string, fromMin, toMin int) {
	e.t.Helper()
	app := e.series.Appender(e.t.Context())
	now := e.clock.Now()
	for s := -fromMin * 60; s < -toMin*60; s += 15 {
		ts := now.Add(time.Duration(s) * time.Second)
		l := tsstore.Labels("__name__", "node_cpu_seconds_total", "job", "node", "instance", host, "host", host, "cpu", "0", "mode", "idle")
		if _, err := app.Append(0, l, ts.UnixMilli(), float64(s+20*60)/2); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

func TestRenameAHost(t *testing.T) {
	e, a, ids := bulkFixture(t)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "app", "address": "192.0.2.12", "depends_on": []string{"web1"}}), 201, "")
	web := a.do("GET", "/hosts/web1", nil)
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"package": "linux"}, "If-Match", versionOf(web)), 200, "")
	web = a.do("GET", "/hosts/web1", nil)

	// What holds web1's name besides its row: a window, an override, an entry, a pinned chart, an
	// open incident, and its samples (the agent writes them under the name of its certificate).
	sqlExec(e, `INSERT INTO maintenance (object, kind, starts_at, ends_at, created_by, created_at, updated_at) VALUES ('host:web1', 'once', ?, ?, 'admin', 'x', 'x')`,
		e.clock.Now().Add(2*time.Hour).UTC().Format(time.RFC3339), e.clock.Now().Add(3*time.Hour).UTC().Format(time.RFC3339))
	sqlExec(e, `INSERT INTO thresholds (package, name, expr, op, unit, value, for_s, severity, default_value, default_for_s, default_severity)
		VALUES ('linux', 'cpu', 'up == 0', '>', '', 1, 60, 'high', 1, 60, 'high')`)
	sqlExec(e, `INSERT INTO threshold_overrides (threshold_id, host_id, value) SELECT 1, id, 5 FROM hosts WHERE name = 'web1'`)
	sqlExec(e, `INSERT INTO knowledge_entries (id, type, title, status, origin, created_by, created_at, updated_at) VALUES (1, 'note', 'n', 'confirmed', 'person', 'a', 'x', 'x')`)
	sqlExec(e, `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (1, 'host:web1')`)
	sqlExec(e, `INSERT INTO pinned_charts (user_id, title, kind, host, chart, period, position, created_at) SELECT id, 'CPU', 'host', 'web1', 'cpu', '1h', 1, 'x' FROM users LIMIT 1`)
	if err := e.api.Windows.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	rep := e.api.Engine.(reporter)
	for range 8 {
		e.clock.Advance(10 * time.Second)
		rep.Report("host:web1", true, "no answer", e.clock.Now())
	}
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 1 || r.list[0].(map[string]any)["root"] != "host:web1" {
		t.Fatalf("open incidents: %v", r.list)
	}
	writeCPU(e, "web1", 20, 10) // ten minutes of history under the old name

	// Administrators only.
	for _, role := range []string{"viewer", "operator"} {
		e.expect(a.do("POST", "/users", map[string]any{"username": role, "password": newPassword, "role": role}), 201, "")
		c := e.client()
		e.expect(c.login(role, newPassword), 200, "")
		e.expect(c.do("PATCH", "/hosts/web1", map[string]any{"name": "web2"}, "If-Match", versionOf(web)), 403, "forbidden")
		e.expect(c.do("GET", "/hosts/web1/rename-preview", nil), 403, "forbidden")
	}

	pv := a.do("GET", "/hosts/web1/rename-preview", nil)
	e.expect(pv, 200, "")
	counts := pv.body["counts"].(map[string]any)
	for k, want := range map[string]float64{"dependents": 1, "windows": 1, "overrides": 1, "open_incidents": 1, "knowledge": 1, "pinned_charts": 1} {
		if counts[k] != want {
			t.Errorf("preview %s = %v, want %v (%v)", k, counts[k], want, counts)
		}
	}
	e.expect(a.do("GET", "/hosts/nope/rename-preview", nil), 404, "not_found")

	// Refusals change nothing.
	v := versionOf(web)
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"name": "db1"}, "If-Match", v), 409, "name_taken")
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"name": "Web 2"}, "If-Match", v), 400, "invalid_name")
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"name": "web2"}, "If-Match", "99"), 409, "version_conflict")
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"name": "web2", "address": "192.0.2.99"}, "If-Match", v), 400, "invalid_input")
	e.expect(a.do("GET", "/hosts/web1", nil), 200, "")

	// The rename.
	r := a.do("PATCH", "/hosts/web1", map[string]any{"name": "web2"}, "If-Match", v)
	e.expect(r, 200, "")
	if r.body["name"] != "web2" || r.body["state"] != "down" || r.header.Get("ETag") == v {
		t.Errorf("renamed host: %v", r.body)
	}
	renamed := r.body["renamed"].(map[string]any)
	if renamed["from"] != "web1" || renamed["to"] != "web2" {
		t.Errorf("renamed: %v", renamed)
	}
	e.expect(a.do("GET", "/hosts/web1", nil), 404, "not_found")
	e.expect(a.do("GET", "/hosts/web2", nil), 200, "")

	// Dependents, windows, incidents (and the engine's memory of them), audit.
	app := a.do("GET", "/hosts/app", nil)
	if deps := fmt.Sprint(app.body["depends_on"]); deps != "[web2]" {
		t.Errorf("app depends on %s", deps)
	}
	if m := a.do("GET", "/maintenance", nil); len(m.list) != 1 || m.list[0].(map[string]any)["object"] != "host:web2" {
		t.Errorf("windows: %v", m.list)
	}
	inc := a.do("GET", "/incidents?state=open", nil)
	if len(inc.list) != 1 || inc.list[0].(map[string]any)["root"] != "host:web2" || inc.list[0].(map[string]any)["root_name"] != "web2" {
		t.Errorf("open incidents: %v", inc.list)
	}
	au := a.do("GET", "/audit?action=host.renamed", nil)
	if len(au.list) != 1 {
		t.Fatalf("audit: %v", au.list)
	}
	if ent, d := au.list[0].(map[string]any), au.list[0].(map[string]any)["detail"].(map[string]any); ent["object"] != "host:web2" || d["from"] != "web1" || d["to"] != "web2" {
		t.Errorf("audit entry: %v", ent)
	}
	if du := a.do("GET", "/audit?action=host.update", nil); !strings.Contains(du.raw, `"host:app"`) {
		t.Errorf("the dependent's change is not in the audit: %s", du.raw)
	}

	// The charts: samples written before (old name) and after (new name) are one line. Checked
	// before the clock moves on, so the two writes meet without a hole in the data itself.
	writeCPU(e, "web2", 10, 0)
	host := a.do("GET", "/hosts/web2", nil)
	chart := host.body["charts"].([]any)[0].(map[string]any)
	expr := chart["series"].([]any)[0].(map[string]any)["expr"].(string)
	if !strings.Contains(expr, `host="web2"`) {
		t.Fatalf("the chart does not name the new host: %s", expr)
	}
	end := e.clock.Now().Add(-time.Minute)
	eng := e.api.Query.(*query.Engine)
	for _, name := range []string{"web2", "web1"} { // a chart written with the old name still works
		series, err := eng.Matrix(t.Context(), strings.ReplaceAll(strings.ReplaceAll(expr, "$window", "1m"), `host="web2"`, `host="`+name+`"`),
			end.Add(-18*time.Minute), end, 15*time.Second)
		if err != nil || len(series) != 1 {
			t.Fatalf("chart of %s: %d series, %v", name, len(series), err)
		}
		s, gaps := series[0], 0
		for i := 1; i < len(s.Times); i++ {
			if s.Times[i]-s.Times[i-1] > 30_000 {
				gaps++
			}
		}
		if s.Labels["host"] != "web2" || len(s.Times) < 70 || gaps > 0 {
			t.Errorf("chart of %s: host %q, %d points, %d gaps: one continuous line wanted", name, s.Labels["host"], len(s.Times), gaps)
		}
		if first, last := s.Values[0], s.Values[len(s.Values)-1]; first < 0.4 || first > 0.6 || last < 0.4 || last > 0.6 {
			t.Errorf("chart of %s: values %.2f .. %.2f, want about 0.5 throughout (the counter continues across the rename)", name, first, last)
		}
	}

	// The incident belongs to the host under its new name: the check that recovers, recovers it.
	for range 8 {
		e.clock.Advance(10 * time.Second)
		rep.Report("host:web2", false, "", e.clock.Now())
	}
	if r := a.do("GET", "/incidents?state=open", nil); len(r.list) != 0 {
		t.Errorf("recovery under the new name left the incident open: %v", r.list)
	}

	// Another host cannot take the old name; the new one is taken.
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.77"}), 409, "name_taken")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web2", "address": "192.0.2.77"}), 409, "name_taken")
	_ = ids
}

func TestRenameRefusesAHostAReaderOwns(t *testing.T) {
	e, a, _ := bulkFixture(t)
	sqlExec(e, `INSERT INTO proxmox_clusters (id, name, url, token_id, secret, created_at, updated_at) VALUES (1, 'pve', 'https://pve.example.com', 't', x'00', 'x', 'x')`)
	sqlExec(e, `UPDATE hosts SET proxmox_cluster_id = 1, proxmox_id = 'qemu/104' WHERE name = 'db1'`)
	db := a.do("GET", "/hosts/db1", nil)
	e.expect(a.do("PATCH", "/hosts/db1", map[string]any{"name": "db2"}, "If-Match", versionOf(db)), 409, "host_owned")
	pv := a.do("GET", "/hosts/db1/rename-preview", nil)
	e.expect(pv, 200, "")
	if pv.body["owner"] != "proxmox" {
		t.Errorf("preview: %v", pv.body)
	}
	e.expect(a.do("GET", "/hosts/db1", nil), 200, "")
}

// renameGap is the engine with a reload asked for between a rename's commit and the engine's
// rekeying, as an agent's enrolment or a change of where checks land can ask for one.
type renameGap struct {
	*incident.Engine
	between func()
}

func (g renameGap) HostRenamed(ctx context.Context, from, to string) {
	g.between()
	g.Engine.HostRenamed(ctx, from, to)
}

// A reload asked for while a host is renamed waits for the engine to follow the rename: before, it
// read the new name in the inventory against incidents still under the old one in memory, closed
// them as removed and opened them again (#493).
func TestAReloadDuringARenameWaitsForIt(t *testing.T) {
	e, a, _ := bulkFixture(t)
	eng := e.api.Engine.(*incident.Engine)
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:web1", true, "no answer", e.clock.Now())
	}
	open := a.do("GET", "/incidents?state=open", nil)
	if len(open.list) != 1 {
		t.Fatalf("open incidents: %v", open.list)
	}
	id := open.list[0].(map[string]any)["id"]

	var applying sync.Mutex // what cmd/epiak's apply holds
	e.api.Applying = &applying
	reloaded := make(chan struct{})
	e.api.Engine = renameGap{Engine: eng, between: func() {
		go func() {
			defer close(reloaded)
			applying.Lock()
			defer applying.Unlock()
			nodes, err := e.api.Inventory.Nodes(context.Background())
			if err != nil {
				t.Error(err)
			}
			if err := eng.Reload(context.Background(), nodes, incident.DefaultSettings); err != nil {
				t.Error(err)
			}
		}()
		select { // the reload gets its chance to come first; with the lock held it cannot
		case <-reloaded:
		case <-time.After(300 * time.Millisecond):
		}
	}}
	web := a.do("GET", "/hosts/web1", nil)
	e.expect(a.do("PATCH", "/hosts/web1", map[string]any{"name": "web2"}, "If-Match", versionOf(web)), 200, "")
	<-reloaded

	if r := a.do("GET", "/incidents?state=resolved", nil); len(r.list) != 0 {
		t.Errorf("the rename closed incidents: %v", r.list)
	}
	r := a.do("GET", "/incidents?state=open", nil)
	if len(r.list) != 1 || r.list[0].(map[string]any)["id"] != id || r.list[0].(map[string]any)["root"] != "host:web2" {
		t.Errorf("open incidents after the rename: %v, want incident %v on host:web2", r.list, id)
	}
}
