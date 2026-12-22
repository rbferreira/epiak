// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostrename

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

type fixture struct {
	t        *testing.T
	db       *db.DB
	inv      *inventory.Store
	rn       *Store
	pingID   int64 // web1's ping check
	incident int64 // the open incident rooted at host:web1
	clk      *clock.Fake
}

func exec(t *testing.T, d *db.DB, query string, args ...any) {
	t.Helper()
	if err := d.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(query, args...); return err }); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func scalar[T any](t *testing.T, d *db.DB, query string, args ...any) T {
	t.Helper()
	var v T
	if err := d.Read().QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

// newFixture is router <- web1 <- db1, a standalone check that depends on web1, and everything
// else that holds web1's name: windows, an override, incidents, knowledge, charts, history, an
// agent and the vantage setting.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC))
	inv := inventory.New(d, clk, sealer)
	f := &fixture{t: t, db: d, inv: inv, rn: &Store{DB: d, Inventory: inv}, clk: clk}
	mk := func(name string, deps ...string) inventory.Host {
		h, err := inv.CreateHost(ctx, inventory.Host{Name: name, Address: "192.0.2.1", DependsOn: deps}, true)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	mk("router")
	web := mk("web1", "router")
	mk("db1", "web1")
	if _, err := inv.CreateCheck(ctx, inventory.Check{Name: "ext", Type: inventory.TypePing, Params: inventory.Params{Address: "192.0.2.50"},
		Severity: inventory.High, ConfirmS: 60, IntervalS: 30, TimeoutS: 10, Enabled: true, DependsOn: []string{"web1"}}, ""); err != nil {
		t.Fatal(err)
	}
	f.pingID = scalar[int64](t, d, `SELECT id FROM checks WHERE host_id = ? AND name = 'ping'`, web.ID)

	exec(t, d, `INSERT INTO maintenance (object, kind, starts_at, created_by, created_at, updated_at) VALUES ('host:web1', 'switch', '2026-11-14T10:00:00Z', 'admin', 'x', 'x')`)
	exec(t, d, `INSERT INTO maintenance (object, kind, starts_at, created_by, created_at, updated_at) VALUES (?, 'switch', '2026-11-14T10:00:00Z', 'admin', 'x', 'x')`, "check:"+itoa(f.pingID))
	exec(t, d, `INSERT INTO thresholds (package, name, expr, op, unit, value, for_s, severity, default_value, default_for_s, default_severity)
		VALUES ('linux', 'cpu', 'up == 0', '>', '', 1, 60, 'high', 1, 60, 'high')`)
	exec(t, d, `INSERT INTO threshold_overrides (threshold_id, host_id, value) VALUES (1, ?, 5)`, web.ID)

	exec(t, d, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (1, 'host:web1', 'web1', 'high', 'open', 'x')`)
	exec(t, d, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (2, 'agent:web1', 'web1', 'high', 'resolved', 'x')`)
	exec(t, d, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (3, 'host:web1/blips', 'web1', 'medium', 'resolved', 'x')`)
	exec(t, d, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (4, ?, 'web1/ping', 'high', 'resolved', 'x')`, "check:"+itoa(f.pingID))
	exec(t, d, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (5, 'host:db1', 'db1', 'high', 'open', 'x')`)
	exec(t, d, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (5, 'host:web1', 'web1', 'x')`)
	exec(t, d, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (5, ?, 'web1/ping', 'x')`, "check:"+itoa(f.pingID))
	exec(t, d, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (1, 'host:db1', 'db1', 'x')`)
	f.incident = 1

	for i, subject := range []string{"host:web1", "agent:web1", "host:router"} {
		exec(t, d, `INSERT INTO knowledge_entries (id, type, title, status, origin, created_by, created_at, updated_at) VALUES (?, 'note', 'n', 'confirmed', 'person', 'a', 'x', 'x')`, i+1)
		exec(t, d, `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (?, ?)`, i+1, subject)
	}
	exec(t, d, `INSERT INTO knowledge_entries (id, type, title, status, origin, created_by, created_at, updated_at, root) VALUES (4, 'resolution', 'd', 'draft', 'mechanical', 'a', 'x', 'x', 'host:web1')`)
	exec(t, d, `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (4, 'label:role=web')`)

	exec(t, d, `INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (1, 'admin', 'x', 'admin', 'x', 'x')`)
	exec(t, d, `INSERT INTO pinned_charts (user_id, title, kind, host, chart, period, position, created_at) VALUES (1, 'CPU', 'host', 'web1', 'cpu', '1h', 1, 'x')`)
	exec(t, d, `INSERT INTO pinned_charts (user_id, title, kind, expr, unit, period, position, created_at) VALUES (1, 'by hand', 'query', 'up{host="web1"}', 'none', '1h', 2, 'x')`)
	exec(t, d, `INSERT INTO pinned_charts (user_id, title, kind, expr, unit, period, position, created_at) VALUES (1, 'other', 'query', 'up{host="web10"}', 'none', '1h', 3, 'x')`)
	exec(t, d, `INSERT INTO panels (id, name, created_by, created_at, code_expires_at) VALUES (1, 'wall', 'admin', 'x', 'x')`)
	exec(t, d, `INSERT INTO panel_charts (panel_id, title, kind, host, chart, period, position, created_at) VALUES (1, 'Load', 'host', 'web1', 'load', '1h', 1, 'x')`)
	exec(t, d, `INSERT INTO panel_charts (panel_id, title, kind, expr, unit, period, position, created_at) VALUES (1, 'by hand', 'query', 'up{host=~"db1|web1"}', 'none', '1h', 2, 'x')`)

	exec(t, d, `INSERT INTO action_runs (host, action, requested_by, requested_at, state) VALUES ('web1', 'restart', 'admin', 'x', 'done')`)
	exec(t, d, `INSERT INTO agent_gaps (host, from_at, to_at, samples, reported_at) VALUES ('web1', 'x', 'x', 1, 'x')`)
	exec(t, d, `INSERT INTO agent_updates (host, from_version, to_version, state) VALUES ('web1', '0.1.0', '0.2.0', 'done')`)
	exec(t, d, `INSERT INTO investigations (id, incident_id, host, mode, trigger, state, started_at) VALUES (1, 1, 'web1', 'diagnose', 'person', 'done', 'x')`)
	exec(t, d, `INSERT INTO repair_proposals (investigation_id, incident_id, host, commands, expect, risk, state, created_at, expires_at)
		VALUES (1, 1, 'web1', '[]', 'x', 'low', 'waiting', 'x', 'x')`)
	exec(t, d, `INSERT INTO conversations (user_id, title, subject_host, agent, created_at, updated_at) VALUES (1, 'q', 'web1', 'epibot', 'x', 'x')`)
	exec(t, d, `INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at) VALUES (?, 'abc', 'x', 'amd64', 'x')`, web.ID)
	exec(t, d, `UPDATE settings SET vantage_hosts = 'router,web1' WHERE id = 1`)
	return f
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (f *fixture) version(name string) int64 {
	f.t.Helper()
	return scalar[int64](f.t, f.db, `SELECT version FROM hosts WHERE name = ?`, name)
}

func TestPreviewCountsWhatWouldMove(t *testing.T) {
	f := newFixture(t)
	pv, err := f.rn.Preview(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Dependents: 2, Checks: 1, Windows: 2, Overrides: 1, Incidents: 4, OpenIncidents: 1, Knowledge: 2,
		PinnedCharts: 1, PanelCharts: 1, History: 6, Agent: true, Vantage: true}
	if pv.Owner != "" || pv.Counts != want {
		t.Errorf("preview %+v\nwant   %+v", pv.Counts, want)
	}
	got := map[string]bool{}
	for _, r := range pv.References {
		got[r.Kind+":"+r.Title] = true
	}
	// web10 is another host: a name that merely starts with this one is not a reference.
	if !reflect.DeepEqual(got, map[string]bool{"pinned_chart:by hand": true, "panel_chart:by hand": true}) {
		t.Errorf("references: %+v", pv.References)
	}
	if _, err := f.rn.Preview(ctx, "nope"); !errors.Is(err, inventory.ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
}

func TestRenameMovesEverythingThatNamesTheHost(t *testing.T) {
	f := newFixture(t)
	res, err := f.rn.Rename(ctx, "web1", "web2", f.version("web1"))
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "web1" || res.To != "web2" || res.Counts.Incidents != 4 || len(res.References) != 2 {
		t.Errorf("result %+v", res)
	}
	if !slices.Equal(res.DependentHosts, []string{"db1"}) || len(res.DependentChecks) != 1 {
		t.Errorf("dependents: hosts %v checks %v", res.DependentHosts, res.DependentChecks)
	}

	// The host, and the id-linked things that follow without moving.
	if _, err := f.inv.GetHost(ctx, "web1"); !errors.Is(err, inventory.ErrNotFound) {
		t.Errorf("the old name still finds a host: %v", err)
	}
	h, err := f.inv.GetHost(ctx, "web2")
	if err != nil || h.Version != 2 || h.HostCheck == nil || *h.HostCheck != "ping" {
		t.Fatalf("web2: %+v %v", h, err)
	}
	if n := scalar[int](t, f.db, `SELECT COUNT(*) FROM threshold_overrides WHERE host_id = ?`, h.ID); n != 1 {
		t.Errorf("overrides: %d", n)
	}
	if cs, _ := f.inv.ListChecks(ctx, "web2"); len(cs) != 1 {
		t.Errorf("checks of web2: %v", cs)
	}

	// Dependencies of hosts and of checks.
	db1, _ := f.inv.GetHost(ctx, "db1")
	if !slices.Equal(db1.DependsOn, []string{"web2"}) {
		t.Errorf("db1 depends on %v", db1.DependsOn)
	}
	if got := scalar[string](t, f.db, `SELECT depends_on FROM checks WHERE name = 'ext'`); got != `["web2"]` {
		t.Errorf("the check depends on %s", got)
	}
	router, _ := f.inv.GetHost(ctx, "router")
	if router.Version != 1 {
		t.Errorf("a host that did not depend on it changed: version %d", router.Version)
	}

	// Maintenance, by host and by check.
	if scalar[int](t, f.db, `SELECT COUNT(*) FROM maintenance WHERE object = 'host:web2'`) != 1 ||
		scalar[int](t, f.db, `SELECT COUNT(*) FROM maintenance WHERE object = 'host:web1'`) != 0 ||
		scalar[int](t, f.db, `SELECT COUNT(*) FROM maintenance WHERE object = 'check:`+itoa(f.pingID)+`'`) != 1 {
		t.Error("maintenance windows did not follow")
	}

	// Incidents: roots, names, impacts; the check's name carries the host.
	roots := map[int64][2]string{}
	rows, _ := f.db.Read().Query(`SELECT id, root, root_name FROM incidents ORDER BY id`)
	for rows.Next() {
		var id int64
		var r, n string
		_ = rows.Scan(&id, &r, &n)
		roots[id] = [2]string{r, n}
	}
	_ = rows.Close()
	want := map[int64][2]string{1: {"host:web2", "web2"}, 2: {"agent:web2", "web2"}, 3: {"host:web2/blips", "web2"},
		4: {"check:" + itoa(f.pingID), "web2/ping"}, 5: {"host:db1", "db1"}}
	if !reflect.DeepEqual(roots, want) {
		t.Errorf("incidents:\n got %v\nwant %v", roots, want)
	}
	if n := scalar[int](t, f.db, `SELECT COUNT(*) FROM incident_impacts WHERE object = 'host:web2' AND name = 'web2'`); n != 1 {
		t.Errorf("impact of the host: %d", n)
	}
	if n := scalar[int](t, f.db, `SELECT COUNT(*) FROM incident_impacts WHERE name = 'web2/ping'`); n != 1 {
		t.Errorf("impact of its check: %d", n)
	}
	if n := scalar[int](t, f.db, `SELECT COUNT(*) FROM incident_impacts WHERE object = 'host:web1' OR name LIKE 'web1%'`); n != 0 {
		t.Errorf("impacts left under the old name: %d", n)
	}

	// Knowledge, and the draft's root.
	subjects := scalar[string](t, f.db, `SELECT group_concat(subject) FROM (SELECT subject FROM knowledge_subjects ORDER BY entry_id)`)
	if subjects != "host:web2,agent:web2,host:router,label:role=web" {
		t.Errorf("subjects %s", subjects)
	}
	if got := scalar[string](t, f.db, `SELECT root FROM knowledge_entries WHERE id = 4`); got != "host:web2" {
		t.Errorf("draft root %s", got)
	}

	// Charts, history, the vantage setting.
	if scalar[int](t, f.db, `SELECT COUNT(*) FROM pinned_charts WHERE host = 'web2'`) != 1 ||
		scalar[int](t, f.db, `SELECT COUNT(*) FROM panel_charts WHERE host = 'web2'`) != 1 ||
		scalar[int](t, f.db, `SELECT COUNT(*) FROM pinned_charts WHERE host = 'web1'`) != 0 {
		t.Error("host charts did not follow")
	}
	// The hand-written expressions stay as written: they are reported, not edited.
	if got := scalar[string](t, f.db, `SELECT expr FROM pinned_charts WHERE title = 'by hand'`); got != `up{host="web1"}` {
		t.Errorf("a hand-written expression was edited: %s", got)
	}
	for _, table := range []string{"action_runs", "agent_gaps", "agent_updates", "investigations", "repair_proposals"} {
		if scalar[int](t, f.db, `SELECT COUNT(*) FROM `+table+` WHERE host = 'web2'`) != 1 {
			t.Errorf("%s did not follow", table)
		}
	}
	if scalar[int](t, f.db, `SELECT COUNT(*) FROM conversations WHERE subject_host = 'web2'`) != 1 {
		t.Error("the conversation about the host did not follow")
	}
	if got := scalar[string](t, f.db, `SELECT vantage_hosts FROM settings`); got != "router,web2" {
		t.Errorf("vantage %s", got)
	}

	// The old name is an alias of the host.
	as, err := f.inv.HostAliases(ctx)
	if err != nil || len(as) != 1 || as[0].Name != "web1" || as[0].Host != "web2" {
		t.Errorf("aliases %+v %v", as, err)
	}
}

func TestRenameRefusals(t *testing.T) {
	f := newFixture(t)
	v := f.version("web1")
	var fe *inventory.FieldError
	cases := []struct {
		name string
		to   string
		ver  int64
		is   func(error) bool
	}{
		{"duplicate", "db1", v, func(err error) bool { return errors.Is(err, inventory.ErrNameTaken) }},
		{"invalid", "Web 2", v, func(err error) bool { return errors.As(err, &fe) && fe.Code == "invalid_name" }},
		{"empty", "", v, func(err error) bool { return errors.As(err, &fe) && fe.Code == "invalid_name" }},
		{"unchanged", "web1", v, func(err error) bool { return errors.As(err, &fe) && fe.Code == "unchanged" }},
		{"stale", "web2", v + 7, func(err error) bool { return errors.Is(err, inventory.ErrVersionConflict) }},
	}
	for _, c := range cases {
		if _, err := f.rn.Rename(ctx, "web1", c.to, c.ver); err == nil || !c.is(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := f.rn.Rename(ctx, "nope", "web2", 1); !errors.Is(err, inventory.ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
	// Nothing moved: not the host, and not what the later statements would have moved.
	if _, err := f.inv.GetHost(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	if scalar[string](t, f.db, `SELECT root FROM incidents WHERE id = 1`) != "host:web1" ||
		scalar[int](t, f.db, `SELECT COUNT(*) FROM host_aliases`) != 0 {
		t.Error("a refused rename changed something")
	}
}

// TestFirstNameSurvivesARenameBack: a host renamed away, back and away again keeps its first name,
// which what follows a host across renames is keyed by (#388).
func TestFirstNameSurvivesARenameBack(t *testing.T) {
	f := newFixture(t)
	for _, step := range [][2]string{{"web1", "web2"}, {"web2", "web1"}, {"web1", "web3"}} {
		f.clk.Advance(time.Hour)
		if _, err := f.rn.Rename(ctx, step[0], step[1], f.version(step[0])); err != nil {
			t.Fatalf("%s to %s: %v", step[0], step[1], err)
		}
	}
	as, err := f.inv.HostAliases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := &hostalias.Map{}
	m.Replace(as)
	if got := m.Canonical("web3"); got != "web1" {
		t.Errorf("the first name after web1, web2, web1, web3 is %q, want web1", got)
	}
}

func TestOldNamesStayReserved(t *testing.T) {
	f := newFixture(t)
	if _, err := f.rn.Rename(ctx, "web1", "web2", f.version("web1")); err != nil {
		t.Fatal(err)
	}
	// Another host cannot take a name whose history is web2's, by rename or by creation.
	if _, err := f.rn.Rename(ctx, "db1", "web1", f.version("db1")); !errors.Is(err, inventory.ErrNameTaken) {
		t.Errorf("rename to an old name of another host: %v", err)
	}
	if _, err := f.inv.CreateHost(ctx, inventory.Host{Name: "web1", Address: "192.0.2.9"}, false); !errors.Is(err, inventory.ErrNameTaken) {
		t.Errorf("create with an old name: %v", err)
	}
	// The host itself may go back; the old row stays, and the name it left becomes an alias.
	if _, err := f.rn.Rename(ctx, "web2", "web1", f.version("web2")); err != nil {
		t.Fatalf("back to its first name: %v", err)
	}
	names := scalar[string](t, f.db, `SELECT group_concat(alias) FROM (SELECT alias FROM host_aliases ORDER BY alias)`)
	if names != "web1,web2" {
		t.Errorf("aliases %s", names)
	}
	// And removing the host removes its aliases, releasing the names.
	h, _ := f.inv.GetHost(ctx, "web1")
	if _, err := f.inv.DeleteHost(ctx, "web1", h.Version); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, f.db, `SELECT COUNT(*) FROM host_aliases`); n != 0 {
		t.Errorf("aliases of a removed host: %d", n)
	}
	if _, err := f.inv.CreateHost(ctx, inventory.Host{Name: "web2", Address: "192.0.2.9"}, false); err != nil {
		t.Errorf("a released name: %v", err)
	}
}

func TestReaderOwnedHostsAreRefused(t *testing.T) {
	f := newFixture(t)
	exec(t, f.db, `INSERT INTO proxmox_clusters (id, name, url, token_id, secret, created_at, updated_at) VALUES (1, 'pve', 'https://pve.example.com', 't', x'00', 'x', 'x')`)
	exec(t, f.db, `UPDATE hosts SET proxmox_cluster_id = 1, proxmox_id = 'qemu/104' WHERE name = 'db1'`)
	exec(t, f.db, `INSERT INTO coolify_instances (id, name, url, secret, created_at, updated_at) VALUES (1, 'cool', 'https://c.example.com', x'00', 'x', 'x')`)
	exec(t, f.db, `UPDATE hosts SET coolify_instance_id = 1, coolify_id = 'server/abc' WHERE name = 'router'`)
	for name, owner := range map[string]string{"db1": "proxmox", "router": "coolify"} {
		var oe *inventory.OwnedError
		if _, err := f.rn.Rename(ctx, name, name+"-x", f.version(name)); !errors.As(err, &oe) || oe.Owner != owner {
			t.Errorf("%s: %v", name, err)
		}
		pv, err := f.rn.Preview(ctx, name)
		if err != nil || pv.Owner != owner {
			t.Errorf("preview of %s: owner %q %v", name, pv.Owner, err)
		}
	}
	if _, err := f.inv.GetHost(ctx, "db1"); err != nil {
		t.Error("a refused rename changed the host")
	}
}

// A status page entry, the report's exclude list and the notebook name the host: they follow it.
func TestRenameMovesTheStatusPageTheReportAndTheNotes(t *testing.T) {
	f := newFixture(t)
	exec(t, f.db, `INSERT INTO status_pages (id, name, created_by, created_at, updated_at) VALUES (1, 'public', 'admin', 'x', 'x')`)
	exec(t, f.db, `INSERT INTO status_page_entries (page_id, kind, ref, display_name, position) VALUES (1, 'host', 'web1', 'Web', 1)`)
	exec(t, f.db, `INSERT INTO status_page_entries (page_id, kind, ref, display_name, position) VALUES (1, 'host', 'db1', 'Db', 2)`)
	exec(t, f.db, `UPDATE health_report_settings SET exclude_hosts = '["db1","web1"]' WHERE id = 1`)
	exec(t, f.db, `INSERT INTO agent_notes (id, subject, text, kind, written_by, created_at, updated_at) VALUES (1, 'host:web1', 'runs nginx', 'fact', 'agent', 'x', 'x')`)
	exec(t, f.db, `INSERT INTO agent_note_sources (note_id, kind, ref, day) VALUES (1, 'host', 'web1', '2026-11-01')`)
	if _, err := f.rn.Rename(ctx, "web1", "web2", f.version("web1")); err != nil {
		t.Fatal(err)
	}
	if got := scalar[string](t, f.db, `SELECT group_concat(ref) FROM (SELECT ref FROM status_page_entries ORDER BY position)`); got != "web2,db1" {
		t.Errorf("status page entries %s", got)
	}
	if got := scalar[string](t, f.db, `SELECT exclude_hosts FROM health_report_settings`); got != `["db1","web2"]` {
		t.Errorf("excluded hosts %s", got)
	}
	if got := scalar[string](t, f.db, `SELECT subject FROM agent_notes`); got != "host:web2" {
		t.Errorf("note subject %s", got)
	}
	if got := scalar[string](t, f.db, `SELECT ref FROM agent_note_sources`); got != "web2" {
		t.Errorf("note source %s", got)
	}
}

// The host's container engine and its containers are objects of the host: an open incident of one
// keeps its id and its names across a rename.
func TestRenameMovesTheContainerObjects(t *testing.T) {
	f := newFixture(t)
	exec(t, f.db, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (10, 'container:web1/blog', '@container|web1|blog', 'high', 'open', 'x')`)
	exec(t, f.db, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (11, 'docker:web1', '@docker|web1', 'high', 'open', 'x')`)
	exec(t, f.db, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (12, 'container:web10/blog', '@container|web10|blog', 'high', 'open', 'x')`)
	exec(t, f.db, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (5, 'container:web1/blog', '@container|web1|blog', 'x')`)
	if _, err := f.rn.Rename(ctx, "web1", "web2", f.version("web1")); err != nil {
		t.Fatal(err)
	}
	got := scalar[string](t, f.db, `SELECT group_concat(root || '=' || root_name, ' ') FROM (SELECT root, root_name FROM incidents WHERE id >= 10 ORDER BY id)`)
	want := "container:web2/blog=@container|web2|blog docker:web2=@docker|web2 container:web10/blog=@container|web10|blog"
	if got != want {
		t.Errorf("incidents:\n got %s\nwant %s", got, want)
	}
	if got := scalar[string](t, f.db, `SELECT object || '=' || name FROM incident_impacts WHERE incident_id = 5 AND object LIKE 'container:%'`); got != "container:web2/blog=@container|web2|blog" {
		t.Errorf("impact %s", got)
	}
}
