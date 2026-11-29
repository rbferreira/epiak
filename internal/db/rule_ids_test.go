// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

const (
	addRule    = `INSERT INTO alert_rules (name, expr, severity) VALUES (?, 'up == 0', 'high')`
	addCreated = `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES (?, 'user', 'a', 'rule.create', ?)`
)

// Issue #271: a rule with the id of a removed one keeps only what happened since it was created.
// The rule whose id starts with the same digit (1 and 12) is another rule.
func TestRuleIDsMigrationSeparatesReusedIDs(t *testing.T) {
	conn, ms := beforeMigration(t, 41)
	run(t, conn, addRule, "now") // 1
	run(t, conn, addRule, "imported")
	run(t, conn, `INSERT INTO alert_rules (id, name, expr, severity) VALUES (12, 'twelve', 'up == 0', 'high')`)
	run(t, conn, addCreated, at("02"), "rule:1") // the removed rule
	run(t, conn, addCreated, at("10"), "rule:1")

	dead := run(t, conn, addCase, "threshold:r1/aaaa", "before", at("05"))
	own := run(t, conn, addCase, "threshold:r1/aaaa", "now", at("11"))
	imported := run(t, conn, addCase, "threshold:r2/bbbb", "imported", at("03"))
	twelve := run(t, conn, addCase, "threshold:r12/cccc", "twelve", at("04"))
	builtin := run(t, conn, addCase, "threshold:1/dddd", "disk", at("04"))
	outage := run(t, conn, addCase, "host:web", "web", at("06"))
	run(t, conn, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (?, 'threshold:r1/aaaa', 'before', ?)`, outage, at("06"))

	queued := run(t, conn, addEntry, "threshold:r1/aaaa", at("05"), at("05"))
	run(t, conn, addSubject, queued, "threshold:r1/aaaa")
	run(t, conn, addLink, queued, dead)
	late := run(t, conn, addEntry, "", at("15"), at("15")) // drafted later, from the dead one's incident
	run(t, conn, addSubject, late, "threshold:r1/aaaa")
	run(t, conn, addLink, late, dead)
	mine := run(t, conn, addEntry, "", at("12"), at("12"))
	run(t, conn, addSubject, mine, "threshold:r1/aaaa")
	run(t, conn, addLink, mine, own)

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
		{"the removed rule's incident", rootOf, dead, "threshold:r13/aaaa"},
		{"the removed rule as impacted", `SELECT object FROM incident_impacts WHERE incident_id = ?`, outage, "threshold:r13/aaaa"},
		{"its queued draft", `SELECT root FROM knowledge_entries WHERE id = ?`, queued, "threshold:r13/aaaa"},
		{"that draft's subject", subjectOf, queued, "threshold:r13/aaaa"},
		{"a draft written later from its incident", subjectOf, late, "threshold:r13/aaaa"},
		{"the rule's own incident", rootOf, own, "threshold:r1/aaaa"},
		{"the rule's own draft", subjectOf, mine, "threshold:r1/aaaa"},
		{"a rule with no creation on record", rootOf, imported, "threshold:r2/bbbb"},
		{"a rule whose id starts the same", rootOf, twelve, "threshold:r12/cccc"},
		{"a package's threshold", rootOf, builtin, "threshold:1/dddd"},
	} {
		if got := text(t, conn, c.q, c.id); got != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
	if id := run(t, conn, addRule, "next"); id != 14 {
		t.Errorf("the next rule got %d, want 14: after 12 and the retired 13", id)
	}
	if _, err := conn.Exec(addRule, "next"); err == nil {
		t.Error("the unique name was lost")
	}
}

// Whatever still names a removed rule holds the mark up, also where no rule is left; and from
// then on the newest rule removed does not give its id back.
func TestRuleIDsMigrationMark(t *testing.T) {
	for name, seed := range map[string]string{
		"incident":    `INSERT INTO incidents (root, root_name, severity, state, opened_at) VALUES ('threshold:r41/0a1b2c3d4e5f6a7b', 'x', 'high', 'resolved', 'x')`,
		"audit":       `INSERT INTO audit_log (at, actor_kind, actor_name, action, object) VALUES ('x', 'user', 'a', 'rule.delete', 'rule:41')`,
		"a threshold": `INSERT INTO incidents (root, root_name, severity, state, opened_at) VALUES ('threshold:41/0a1b2c3d4e5f6a7b', 'x', 'high', 'resolved', 'x')`,
		"nothing":     "",
	} {
		conn, ms := beforeMigration(t, 41)
		if seed != "" {
			run(t, conn, seed)
		}
		if err := applyMigrations(context.Background(), conn, ms, nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := int64(42)
		if name == "nothing" || name == "a threshold" {
			want = 1
		}
		id := run(t, conn, addRule, "new")
		if id != want {
			t.Errorf("%s: the next rule got %d, want %d", name, id, want)
		}
		run(t, conn, `DELETE FROM alert_rules WHERE id = ?`, id)
		if again := run(t, conn, addRule, "another"); again != want+1 {
			t.Errorf("%s: after a removal the next rule got %d, want %d", name, again, want+1)
		}
	}
}

// Restoring configuration without history must not turn the rules' mark back either.
func TestRestoreKeepsTheRuleMark(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	add := func(name string) {
		t.Helper()
		if err := d.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(addRule, name)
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
	if id := run(t, conn, addRule, "four"); id != 4 {
		t.Errorf("after the restore the next rule got %d, want 4", id)
	}
}
