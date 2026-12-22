// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func openTemp(t *testing.T) (*DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "epiak.db")
	d, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, path
}

func TestOpenAppliesMigrations(t *testing.T) {
	d, _ := openTemp(t)
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := d.Read().QueryRow(`SELECT version FROM schema_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != len(ms) {
		t.Fatalf("schema version = %d, want %d", v, len(ms))
	}
	for _, table := range []string{"users", "sessions", "api_tokens", "login_failures", "targets",
		"settings", "audit_log", "backup_jobs"} {
		var n int
		err := d.Read().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
		if err != nil || n != 1 {
			t.Errorf("table %s: n=%d err=%v", table, n, err)
		}
	}
	var settings int
	if err := d.Read().QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&settings); err != nil || settings != 1 {
		t.Errorf("settings rows = %d, err %v; want exactly 1", settings, err)
	}
}

func TestReopenIsIdempotent(t *testing.T) {
	d, path := openTemp(t)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d2, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer func() { _ = d2.Close() }()
	var rows int
	if err := d2.Read().QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("schema_version rows = %d, err %v; want 1", rows, err)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	d, path := openTemp(t)
	err := d.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE schema_version SET version = version + 1`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), path); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("open newer schema: err = %v, want ErrNewerSchema", err)
	}
}

func TestReadPoolCannotWrite(t *testing.T) {
	d, _ := openTemp(t)
	if _, err := d.Read().Exec(`DELETE FROM settings`); err == nil {
		t.Fatal("write through the read pool succeeded")
	}
}

func TestWriteRollsBackOnError(t *testing.T) {
	d, _ := openTemp(t)
	boom := errors.New("boom")
	err := d.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE settings SET backup_keep = 99`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	var keep int
	if err := d.Read().QueryRow(`SELECT backup_keep FROM settings`).Scan(&keep); err != nil || keep != 7 {
		t.Fatalf("backup_keep = %d, err %v; want the default 7 after rollback", keep, err)
	}
}

func TestLoadMigrationsValidatesNames(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"bad name": {"m/one.sql": {Data: []byte("SELECT 1;")}},
		"gap":      {"m/0001_a.sql": {Data: []byte("SELECT 1;")}, "m/0003_c.sql": {Data: []byte("SELECT 1;")}},
		"not sql":  {"m/0001_a.txt": {Data: []byte("SELECT 1;")}},
	} {
		if _, err := loadMigrations(files, "m"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	ms, err := loadMigrations(fstest.MapFS{
		"m/0002_b.sql": {Data: []byte("SELECT 2;")},
		"m/0001_a.sql": {Data: []byte("SELECT 1;")},
	}, "m")
	if err != nil || len(ms) != 2 || ms[0].version != 1 || ms[1].version != 2 {
		t.Fatalf("ordered load: %+v, %v", ms, err)
	}
}

func TestFailedMigrationLeavesVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ms := []migration{
		{version: 1, name: "0001_a.sql", sql: "CREATE TABLE a (x INTEGER);"},
		{version: 2, name: "0002_b.sql", sql: "CREATE TABLE b (x INTEGER); THIS IS NOT SQL;"},
	}
	if err := applyMigrations(context.Background(), conn, ms, nil); err == nil {
		t.Fatal("want an error from the broken migration")
	}
	v, err := schemaVersion(context.Background(), conn)
	if err != nil || v != 1 {
		t.Fatalf("version = %d, err %v; want 1", v, err)
	}
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'b'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("table b exists after a failed migration (n=%d, err %v)", n, err)
	}
}

func TestBeforeMigrateRunsOnlyOnExistingDatabases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	v1 := []migration{{version: 1, name: "0001_a.sql", sql: "CREATE TABLE a (x INTEGER); INSERT INTO a VALUES (7);"}}
	calls := 0
	before := filepath.Join(filepath.Dir(path), "before.db")
	hook := func(_ context.Context, from int, copy func(string) error) error {
		calls++
		if from != 1 {
			t.Errorf("from = %d, want 1", from)
		}
		return copy(before)
	}
	if err := applyMigrations(context.Background(), conn, v1, hook); err != nil || calls != 0 {
		t.Fatalf("new database: calls=%d err=%v", calls, err)
	}
	v2 := append(v1, migration{version: 2, name: "0002_b.sql", sql: "ALTER TABLE a ADD COLUMN y INTEGER;"})
	if err := applyMigrations(context.Background(), conn, v2, hook); err != nil || calls != 1 {
		t.Fatalf("existing database: calls=%d err=%v", calls, err)
	}
	copyConn, err := sql.Open("sqlite", dsn(before, true))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = copyConn.Close() }()
	var x, v int
	if err := copyConn.QueryRow(`SELECT x FROM a`).Scan(&x); err != nil || x != 7 {
		t.Fatalf("copy content: %d %v", x, err)
	}
	if err := copyConn.QueryRow(`SELECT version FROM schema_version`).Scan(&v); err != nil || v != 1 {
		t.Errorf("the copy should be from before the migration: version %d %v", v, err)
	}
	failing := func(context.Context, int, func(string) error) error { return errors.New("disk full") }
	v3 := append(v2, migration{version: 3, name: "0003_c.sql", sql: "SELECT 1;"})
	if err := applyMigrations(context.Background(), conn, v3, failing); err == nil {
		t.Error("a failed copy must stop the migration")
	}
	if cur, _ := schemaVersion(context.Background(), conn); cur != 2 {
		t.Errorf("version after a refused migration: %d", cur)
	}
}

func TestCopyClearAndRestoreHistory(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO audit_log (at, actor_kind, actor_name, action) VALUES ('2026-10-14T00:00:00Z', 'system', 'x', 'kept')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(filepath.Dir(path), "copy.db")
	if err := d.CopyTo(ctx, cp); err != nil {
		t.Fatal(err)
	}
	if err := ClearHistory(ctx, cp); err != nil {
		t.Fatal(err)
	}
	count := func(p string) int {
		c, _ := sql.Open("sqlite", dsn(p, true))
		defer func() { _ = c.Close() }()
		var n int
		_ = c.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n)
		return n
	}
	if n := count(cp); n != 0 {
		t.Fatalf("history not cleared: %d", n)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CopyHistory(ctx, cp, path); err != nil {
		t.Fatal(err)
	}
	if n := count(cp); n != 1 {
		t.Errorf("history not copied back: %d", n)
	}
}

// TestConversationsStayOutOfABackupWithoutHistory: a conversation with the agent is private to the
// people of one installation. A backup without history leaves it out with its entries, the repair
// it proposed and the plans it made (the learning mode's too), and a restore without history
// neither fails on that repair nor brings the conversation back.
func TestConversationsStayOutOfABackupWithoutHistory(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (7, 'ana', 'x', 'operator', 'x', 'x');
			INSERT INTO conversations (id, user_id, title, agent, created_at, updated_at) VALUES (3, 7, 'Check web1', 'Epibot', 'x', 'x');
			INSERT INTO conversation_entries (conversation_id, seq, at, role, body) VALUES (3, 1, 'x', 'person', '{}');
			INSERT INTO repair_proposals (conversation_id, host, commands, expect, risk, state, created_at, expires_at)
				VALUES (3, 'web1', '[]', '', '', 'waiting', 'x', 'x');
			INSERT INTO plans (id, user_id, conversation_id, agent, action, risk, created_at, expires_at)
				VALUES (1, 7, 3, 'Epibot', 'PATCH /checks/{id}', 'change', 'x', 'x'), (2, NULL, NULL, 'Epibot', 'PATCH /checks/{id}', 'change', 'x', 'x');
			INSERT INTO plan_items (plan_id, n, name, args) VALUES (1, 1, 'web1/ping', '{}'), (2, 1, 'web1/ping', '{}')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(filepath.Dir(path), "copy.db")
	if err := d.CopyTo(ctx, cp); err != nil {
		t.Fatal(err)
	}
	counts := func(p string) [5]int {
		c, _ := sql.Open("sqlite", dsn(p, true))
		defer func() { _ = c.Close() }()
		var n [5]int
		for i, table := range []string{"conversations", "conversation_entries", "repair_proposals", "plans", "plan_items"} {
			_ = c.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n[i])
		}
		return n
	}
	if n := counts(cp); n != [5]int{1, 1, 1, 2, 2} {
		t.Fatalf("the full copy: %v", n)
	}
	if err := ClearHistory(ctx, cp); err != nil {
		t.Fatal(err)
	}
	if n := counts(cp); n != [5]int{} {
		t.Fatalf("a backup without history still holds a conversation: %v", n)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CopyHistory(ctx, cp, path); err != nil {
		t.Fatalf("a restore without history, over an installation with a conversation's repair: %v", err)
	}
	if n := counts(cp); n != [5]int{} {
		t.Errorf("a restore without history carried a conversation over: %v", n)
	}
}

// TestMigrateFromSchema1 upgrades a spec 001 database: its rows survive and the new columns get
// their defaults (spec 002, T002).
func TestMigrateFromSchema1(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := applyMigrations(ctx, conn, ms[:1], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO targets (name, url, created_at, updated_at) VALUES ('node', 'http://192.0.2.1:9100/metrics', 'x', 'x');
		UPDATE settings SET raw_retention_days = 30;
		INSERT INTO audit_log (at, actor_kind, actor_name, action) VALUES ('x', 'system', 'test', 'kept')`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	var hostID sql.NullInt64
	var confirm, raw, retry int
	var tz string
	if err := conn.QueryRow(`SELECT host_id, confirm_s FROM targets WHERE name = 'node'`).Scan(&hostID, &confirm); err != nil || hostID.Valid || confirm != 60 {
		t.Errorf("target after migration: host %v confirm %d err %v", hostID, confirm, err)
	}
	if err := conn.QueryRow(`SELECT raw_retention_days, check_retry_s, timezone FROM settings`).Scan(&raw, &retry, &tz); err != nil || raw != 30 || retry != 10 || tz != "" {
		t.Errorf("settings after migration: raw %d retry %d tz %q err %v", raw, retry, tz, err)
	}
	for _, table := range append(slices.Clone(HistoryTables), transientTables...) {
		if !has(ctx, conn, "main", table) {
			t.Errorf("table %s missing", table)
		}
	}
}

// TestMigrateFromSchema2 upgrades a spec 002 database: its checks survive the rebuild of the
// table, which now accepts type local, and the agent tables exist (spec 003, T003).
func TestMigrateFromSchema2(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := applyMigrations(ctx, conn, ms[:2], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web1', '192.0.2.10', 'x', 'x');
		INSERT INTO checks (host_id, name, type, params, severity, interval_s, timeout_s, created_at, updated_at)
			VALUES (1, 'ping', 'ping', '{"address":""}', 'critical', 30, 10, 'x', 'x');
		UPDATE hosts SET host_check_id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	var id int64
	var typ, params string
	if err := conn.QueryRow(`SELECT id, type, params FROM checks WHERE name = 'ping'`).Scan(&id, &typ, &params); err != nil ||
		id != 1 || typ != "ping" || params != `{"address":""}` {
		t.Errorf("check after migration: id %d type %q params %q err %v", id, typ, params, err)
	}
	if _, err := conn.Exec(`INSERT INTO checks (host_id, name, type, severity, created_at, updated_at)
		VALUES (1, 'mail-queue', 'local', 'high', 'x', 'x')`); err != nil {
		t.Errorf("local check refused: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO checks (host_id, name, type, severity, created_at, updated_at)
		VALUES (1, 'ping', 'tcp', 'high', 'x', 'x')`); err == nil {
		t.Error("the unique name index was lost in the rebuild")
	}
	var auto bool
	if err := conn.QueryRow(`SELECT agent_auto_update FROM settings`).Scan(&auto); err != nil || auto {
		t.Errorf("agent_auto_update = %v, err %v", auto, err)
	}
	for _, table := range append([]string{"agent_ca", "enrollment_tokens", "agents", "agent_actions"}, HistoryTables...) {
		if !has(ctx, conn, "main", table) {
			t.Errorf("table %s missing", table)
		}
	}
	// Deleting the host takes its agent and its tokens, which is what revokes it (FR-021).
	if _, err := conn.Exec(`PRAGMA foreign_keys = ON;
		INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at) VALUES (1, 'ab', 'x', 'amd64', 'x');
		INSERT INTO enrollment_tokens (hash, host_id, created_by, created_at, expires_at) VALUES ('h', 1, 'admin', 'x', 'x');
		DELETE FROM hosts WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := conn.QueryRow(`SELECT (SELECT COUNT(*) FROM agents) + (SELECT COUNT(*) FROM enrollment_tokens) + (SELECT COUNT(*) FROM checks)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after deleting the host: %d, err %v", left, err)
	}
}

func TestMigrateFromSchema3(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := applyMigrations(ctx, conn, ms[:3], nil); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO users (username, password_hash, role, created_at, updated_at)
		VALUES ('ana', 'x', 'viewer', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	var utc bool
	if err := conn.QueryRow(`SELECT utc FROM users WHERE username = 'ana'`).Scan(&utc); err != nil || utc {
		t.Errorf("utc = %v, err %v", utc, err)
	}
	insert := `INSERT INTO pinned_charts (user_id, title, kind, host, chart, expr, unit, period, position, created_at)
		VALUES (1, 'Memory', ?, ?, ?, ?, ?, '24h', 0, 'x')`
	if _, err := conn.Exec(insert, "host", "web1", "memory", nil, nil); err != nil {
		t.Errorf("host chart refused: %v", err)
	}
	if _, err := conn.Exec(insert, "query", nil, nil, "node_load1", "none"); err != nil {
		t.Errorf("query chart refused: %v", err)
	}
	if _, err := conn.Exec(insert, "host", "web1", nil, "node_load1", nil); err == nil {
		t.Error("a host chart with a query was accepted")
	}
	panel := `INSERT INTO panels (name, created_by, created_at, code_hash, code_expires_at, revoked_at) VALUES (?, 'admin', 'x', ?, 'x', ?)`
	if _, err := conn.Exec(panel, "office", "h1", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(panel, "office", "h2", nil); err != nil {
		t.Errorf("a name of a revoked panel was not reusable: %v", err)
	}
	if _, err := conn.Exec(panel, "office", "h3", nil); err == nil {
		t.Error("two live panels with one name")
	}
	// Deleting the user takes their charts.
	var left int
	if _, err := conn.Exec(`PRAGMA foreign_keys = ON; DELETE FROM users WHERE username = 'ana'`); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM pinned_charts`).Scan(&left); err != nil || left != 0 {
		t.Errorf("charts left after deleting the user: %d, err %v", left, err)
	}
}

func TestMigrateFromSchema4(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "epiak.db")
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := applyMigrations(ctx, conn, ms[:4], nil); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('ana', 'x', 'viewer', 'x', 'x')`,
		`INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web1', '192.0.2.1', 'x', 'x')`,
		`INSERT INTO pinned_charts (user_id, title, kind, host, chart, period, position, created_at) VALUES (1, 'CPU', 'host', 'web1', 'cpu', '24h', 0, 'x')`,
		`INSERT INTO thresholds (package, name, expr, op, value, for_s, severity, default_value, default_for_s, default_severity)
			VALUES ('linux', 'filesystem_used', 'x', '>', 90, 300, 'medium', 90, 300, 'medium')`,
	} {
		if _, err := conn.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigrations(ctx, conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	// Existing hosts start with no package, chosen automatically.
	var pkg sql.NullString
	var by string
	if err := conn.QueryRow(`SELECT package, package_chosen_by FROM hosts WHERE name = 'web1'`).Scan(&pkg, &by); err != nil || pkg.Valid || by != "auto" {
		t.Errorf("host: %v %q, err %v", pkg, by, err)
	}
	// The pinned chart survived the rebuild, and a package's chart id is accepted.
	var title string
	if err := conn.QueryRow(`SELECT title FROM pinned_charts WHERE chart = 'cpu'`).Scan(&title); err != nil || title != "CPU" {
		t.Errorf("pinned chart: %q, err %v", title, err)
	}
	if _, err := conn.Exec(`INSERT INTO pinned_charts (user_id, title, kind, host, chart, period, position, created_at)
		VALUES (1, 'Guest CPU', 'host', 'web1', 'guest_cpu', '24h', 1, 'x')`); err != nil {
		t.Errorf("a package chart refused: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO hosts (name, address, package_chosen_by, created_at, updated_at) VALUES ('web2', '192.0.2.2', 'someone', 'x', 'x')`); err == nil {
		t.Error("an unknown chooser was accepted")
	}
	// An override belongs to its threshold and its host.
	if _, err := conn.Exec(`INSERT INTO threshold_overrides (threshold_id, host_id, value) VALUES (1, 1, 99)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`PRAGMA foreign_keys = ON; DELETE FROM hosts WHERE name = 'web1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM threshold_overrides`).Scan(&left); err != nil || left != 0 {
		t.Errorf("overrides left after the host: %d, err %v", left, err)
	}
	// Two hosts cannot claim one Proxmox object; hosts outside a cluster do not collide.
	if _, err := conn.Exec(`INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at) VALUES ('lab', 'https://192.0.2.10:8006', 'epiak@pve!m', x'00', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	add := `INSERT INTO hosts (name, address, proxmox_cluster_id, proxmox_id, created_at, updated_at) VALUES (?, '192.0.2.3', ?, ?, 'x', 'x')`
	if _, err := conn.Exec(add, "vm1", 1, "qemu/104"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(add, "vm2", 1, "qemu/104"); err == nil {
		t.Error("two hosts for one guest")
	}
	if _, err := conn.Exec(add, "a", nil, nil); err != nil {
		t.Error(err)
	}
	if _, err := conn.Exec(add, "b", nil, nil); err != nil {
		t.Errorf("hosts outside a cluster collided: %v", err)
	}
}

// TestPanelCharts: a panel is on the overview unless told otherwise, only the three contents are
// accepted, a board's charts are shaped like pinned ones and go with their panel (spec 024).
func TestPanelCharts(t *testing.T) {
	d, _ := openTemp(t)
	exec := func(q string, args ...any) error {
		return d.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(q, args...)
			return err
		})
	}
	if err := exec(`INSERT INTO panels (id, name, created_by, created_at, code_expires_at) VALUES (1, 'tv', 'admin', 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	var content string
	if err := d.Read().QueryRow(`SELECT content FROM panels WHERE id = 1`).Scan(&content); err != nil || content != "overview" {
		t.Errorf("default content = %q, err %v", content, err)
	}
	if err := exec(`UPDATE panels SET content = 'everything' WHERE id = 1`); err == nil {
		t.Error("an unknown content was accepted")
	}
	add := `INSERT INTO panel_charts (panel_id, title, kind, host, chart, expr, unit, period, position, created_at) VALUES (1, 'c', ?, ?, ?, ?, ?, '1h', 0, 'x')`
	if err := exec(add, "host", "web1", "cpu", nil, nil); err != nil {
		t.Errorf("host chart refused: %v", err)
	}
	if err := exec(add, "query", nil, nil, "up", "none"); err != nil {
		t.Errorf("query chart refused: %v", err)
	}
	if err := exec(add, "host", "web1", nil, "up", nil); err == nil {
		t.Error("a host chart with a query was accepted")
	}
	if err := exec(`DELETE FROM panels WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.Read().QueryRow(`SELECT COUNT(*) FROM panel_charts`).Scan(&left); err != nil || left != 0 {
		t.Errorf("charts left after their panel: %d, err %v", left, err)
	}
}

// A data directory may have "#", "?" or "%" in its name: the database opens inside it, and not at
// the path cut where SQLite would end the address or begin its options.
func TestOpenInADirectoryWhoseNameSQLiteWouldRead(t *testing.T) {
	base := t.TempDir()
	names := []string{"lab#1", "what?", "50%", "a%23b"}
	for _, name := range names {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "epiak.db")
		d, err := Open(context.Background(), path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := d.Close(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: the database is not where it was asked: %v", name, err)
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(names) {
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		t.Errorf("something was written beside the directories: %v", got)
	}
}

// TestIncidentChildrenAreIndexed: the rows that name an incident are found by index, for its page
// and for the deletes of pruning (#678).
func TestIncidentChildrenAreIndexed(t *testing.T) {
	d, _ := openTemp(t)
	for query, index := range map[string]string{
		`SELECT id FROM deliveries WHERE incident_id = 1`:              "deliveries_incident",
		`SELECT id FROM repair_proposals WHERE incident_id = 1`:        "repair_proposals_incident",
		`SELECT 1 FROM incidents AS child WHERE child.merged_into = 1`: "incidents_merged",
	} {
		rows, err := d.Read().Query(`EXPLAIN QUERY PLAN ` + query)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "; "
		}
		_ = rows.Close()
		if !strings.Contains(plan, index) {
			t.Errorf("%s: %s, want %s", query, plan, index)
		}
	}
}

// TestCopyDoesNotWaitForTheWriter: the backup copy reads on a connection of its own, so it neither
// waits behind a write nor holds the only write connection while it runs (#681).
func TestCopyDoesNotWaitForTheWriter(t *testing.T) {
	ctx := context.Background()
	d, _ := openTemp(t)
	tx, err := d.Begin(ctx) // the only write connection, busy
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO audit_log (at, actor_kind, actor_name, action) VALUES ('x', 'system', 'test', 'a')`); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := d.CopyTo(cctx, filepath.Join(t.TempDir(), "copy.db")); err != nil {
		t.Errorf("a copy during a write: %v", err)
	}
}
