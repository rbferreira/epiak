// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

// beforeMigration is a database as an installation had it just before migration n.
func beforeMigration(t *testing.T, n int) (*sql.DB, []migration) {
	t.Helper()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	cut := slices.IndexFunc(ms, func(m migration) bool { return m.version == n })
	if cut < 1 {
		t.Fatalf("no migration %d in %d", n, len(ms))
	}
	conn, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "epiak.db"), false))
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1) // the migration's temporary tables belong to one connection
	t.Cleanup(func() { _ = conn.Close() })
	if err := applyMigrations(context.Background(), conn, ms[:cut], nil); err != nil {
		t.Fatal(err)
	}
	return conn, ms
}

func run(t *testing.T, conn *sql.DB, q string, args ...any) int64 {
	t.Helper()
	res, err := conn.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func text(t *testing.T, conn *sql.DB, q string, args ...any) string {
	t.Helper()
	var v string
	if err := conn.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func at(day string) string { return "2026-11-" + day + "T10:00:00.000000000Z" }

const (
	addCheck = `INSERT INTO checks (host_id, name, type, severity, created_at, updated_at) VALUES (?, ?, 'ping', 'high', ?, ?)`
	addCase  = `INSERT INTO incidents (root, root_name, severity, state, opened_at) VALUES (?, ?, 'high', 'resolved', ?)`
	addEntry = `INSERT INTO knowledge_entries (type, title, status, origin, root, created_by, created_at, updated_at)
		VALUES ('note', 't', 'draft', 'mechanical', ?, 'x', ?, ?)`
	addSubject = `INSERT INTO knowledge_subjects (entry_id, subject) VALUES (?, ?)`
	addLink    = `INSERT INTO knowledge_incidents (entry_id, incident_id) VALUES (?, ?)`
)

// Issue #270, as it happened: check:2 was gateway/nio and is now internet/speed-test. Its history
// goes to a number of its own, and the check keeps only what happened since it exists.
func TestCheckIDsMigrationSeparatesReusedIDs(t *testing.T) {
	conn, ms := beforeMigration(t, 40)
	host := run(t, conn, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('internet', '', ?, ?)`, at("01"), at("01"))
	run(t, conn, addCheck, host, "agent-file", at("03"), at("03")) // 1: came back with the same name
	run(t, conn, addCheck, host, "speed-test", at("22"), at("22")) // 2: the number of a removed one
	run(t, conn, addCheck, host, "renamed", at("05"), at("06"))    // 3: renamed after its incident

	sameName := run(t, conn, addCase, "check:1", "internet/agent-file", at("02"))
	dead := run(t, conn, addCase, "check:2", "gateway/nio", at("20"))
	own := run(t, conn, addCase, "check:2", "internet/speed-test", at("23"))
	renamed := run(t, conn, addCase, "check:3", "internet/old-name", at("06"))
	outage := run(t, conn, addCase, "host:internet", "internet", at("19"))
	run(t, conn, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (?, 'check:2', 'gateway/nio', ?)`, outage, at("19"))

	queued := run(t, conn, addEntry, "check:2", at("20"), at("20"))
	run(t, conn, addSubject, queued, "check:2")
	run(t, conn, addLink, queued, dead)
	late := run(t, conn, addEntry, "", at("25"), at("25")) // drafted later, from the dead one's incident
	run(t, conn, addSubject, late, "check:2")
	run(t, conn, addLink, late, dead)
	mine := run(t, conn, addEntry, "", at("24"), at("24"))
	run(t, conn, addSubject, mine, "check:2")
	run(t, conn, addLink, mine, own)

	// Removed, and remembered only by the audit log.
	run(t, conn, `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES (?, 'user', 'a', 'check.delete', 'check:7')`, at("10"))

	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}

	const rootOf = `SELECT root FROM incidents WHERE id = ?`
	const subjectOf = `SELECT subject FROM knowledge_subjects WHERE entry_id = ?`
	for _, c := range []struct {
		what, q string
		id      int64
		want    string
	}{
		{"the removed check's incident", rootOf, dead, "check:8"},
		{"the removed check as impacted", `SELECT object FROM incident_impacts WHERE incident_id = ?`, outage, "check:8"},
		{"its queued draft", `SELECT root FROM knowledge_entries WHERE id = ?`, queued, "check:8"},
		{"that draft's subject", subjectOf, queued, "check:8"},
		{"a draft written later from its incident", subjectOf, late, "check:8"},
		{"the check's own incident", rootOf, own, "check:2"},
		{"the check's own draft", subjectOf, mine, "check:2"},
		{"a check back with the same name", rootOf, sameName, "check:1"},
		{"a renamed check", rootOf, renamed, "check:3"},
		{"an incident of a host", rootOf, outage, "host:internet"},
	} {
		if got := text(t, conn, c.q, c.id); got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
	if got := text(t, conn, `SELECT object FROM audit_log WHERE action = 'check.delete'`); got != "check:7" {
		t.Errorf("the audit log was rewritten: %s", got)
	}
	if got := text(t, conn, `SELECT name FROM checks WHERE id = 2`); got != "speed-test" {
		t.Errorf("the check lost its id: %s", got)
	}
	if id := run(t, conn, addCheck, host, "next", at("26"), at("26")); id != 9 {
		t.Errorf("the next check got %d, want 9: after the audit's 7 and the retired 8", id)
	}
}

// Every kind of reference holds the mark up, also where no check is left.
func TestCheckIDsMigrationMark(t *testing.T) {
	for name, seed := range map[string]string{
		"incident":    `INSERT INTO incidents (root, root_name, severity, state, opened_at) VALUES ('check:41', 'x', 'high', 'resolved', 'x')`,
		"audit":       `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES ('x', 'user', 'a', 'check.delete', 'check:41')`,
		"dependency":  `INSERT INTO hosts (name, address, depends_on, created_at, updated_at) VALUES ('web', '', '["gw","check:41"]', 'x', 'x')`,
		"not a check": `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES ('x', 'user', 'a', 'x', 'check:9nine')`,
		"nothing":     "",
	} {
		conn, ms := beforeMigration(t, 40)
		if seed != "" {
			run(t, conn, seed)
		}
		if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := int64(42)
		if name == "nothing" || name == "not a check" {
			want = 1
		}
		if id := run(t, conn, addCheck, nil, "new", "x", "x"); id != want {
			t.Errorf("%s: the next check got %d, want %d", name, id, want)
		}
	}
}

// The rebuild keeps a check's columns, its unique name and the cascade from its host.
func TestCheckIDsMigrationKeepsTheTable(t *testing.T) {
	conn, ms := beforeMigration(t, 40)
	host := run(t, conn, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web', '', 'x', 'x')`)
	run(t, conn, `INSERT INTO checks (host_id, name, type, secret, interval_s, severity, recover_s, created_at, updated_at)
		VALUES (?, 'link', 'speed', x'0102', 21600, 'high', 5, 'x', 'x')`, host)
	if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	if got := text(t, conn, `SELECT type || hex(secret) || interval_s || '/' || recover_s FROM checks WHERE id = 1`); got != "speed010221600/5" {
		t.Errorf("kept check: %s", got)
	}
	if _, err := conn.Exec(addCheck, host, "link", "x", "x"); err == nil {
		t.Error("the unique name index was lost")
	}
	run(t, conn, `DELETE FROM hosts WHERE id = ?`, host)
	if got := text(t, conn, `SELECT COUNT(*) FROM checks`); got != "0" {
		t.Error("removing the host no longer removes its checks")
	}
	if id := run(t, conn, addCheck, nil, "after", "x", "x"); id != 2 {
		t.Errorf("after a cascade the next check got %d, want 2", id)
	}
}

// Restoring configuration without history must not turn the mark back: the history that stays
// names checks the backup never knew.
func TestRestoreKeepsTheCheckMark(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	add := func(name string) {
		t.Helper()
		if err := d.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(addCheck, nil, name, "x", "x")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("one")
	backup := filepath.Join(filepath.Dir(path), "backup.db")
	if err := d.CopyTo(ctx, backup); err != nil {
		t.Fatal(err)
	}
	add("two")
	add("three")
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CopyHistory(ctx, backup, path); err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("sqlite", dsn(backup, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if id := run(t, conn, addCheck, nil, "four", "x", "x"); id != 4 {
		t.Errorf("after the restore the next check got %d, want 4", id)
	}
}
