// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// tableShape lists what the schema keeps for a table: its columns (name, type, not null, default, key)
// and its indexes and triggers by name.
func tableShape(t *testing.T, conn *sql.DB, table string) (cols, others []string) {
	t.Helper()
	rows, err := conn.Query(`SELECT name || ' ' || type || ' ' || "notnull" || ' ' || COALESCE(dflt_value, '') || ' ' || pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	rs, err := conn.Query(`SELECT type || ' ' || name FROM sqlite_master WHERE tbl_name = ? AND type IN ('index', 'trigger') ORDER BY name`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rs.Close() }()
	for rs.Next() {
		var o string
		if err := rs.Scan(&o); err != nil {
			t.Fatal(err)
		}
		others = append(others, o)
	}
	return cols, others
}

// Spec 080: deliveries is rebuilt to widen its state check. Every column, index and trigger, and
// every row, comes through; the foreign keys still act.
func TestQuietHoursMigrationKeepsDeliveries(t *testing.T) {
	conn, ms := beforeMigration(t, 43)
	colsBefore, othersBefore := tableShape(t, conn, "deliveries")
	if len(colsBefore) == 0 || len(othersBefore) == 0 {
		t.Fatalf("nothing to compare: %v %v", colsBefore, othersBefore)
	}
	ch := run(t, conn, `INSERT INTO channels (name, kind, language, secret, created_at, updated_at) VALUES ('c', 'webhook', 'en', x'01', 'x', 'x')`)
	inc := run(t, conn, addCase, "check:1", "r", at("01"))
	for i, state := range []string{"pending", "sent", "failed"} {
		run(t, conn, `INSERT INTO deliveries (channel_id, incident_id, event, payload, state, attempts, next_at, last_error, created_at, sent_at)
			VALUES (?, ?, 'opened', '{"n":1}', ?, ?, 'n', 'e', 'c', 's')`, ch, inc, state, i)
	}
	run(t, conn, `INSERT INTO deliveries (channel_id, event, payload, state, next_at, created_at) VALUES (?, 'x', '{}', 'pending', 'n', 'c')`, ch)
	// Through 0043 only: a later migration may add an index of its own.
	if err := applyMigrations(context.Background(), conn, ms[:43], nil); err != nil {
		t.Fatal(err)
	}

	colsAfter, othersAfter := tableShape(t, conn, "deliveries")
	if !slices.Equal(colsBefore, colsAfter) {
		t.Errorf("columns changed:\n%v\n%v", colsBefore, colsAfter)
	}
	if !slices.Equal(othersBefore, othersAfter) {
		t.Errorf("indexes or triggers changed:\n%v\n%v", othersBefore, othersAfter)
	}
	if got := text(t, conn, `SELECT group_concat(state || attempts || last_error || sent_at || payload, '|') FROM (SELECT * FROM deliveries WHERE incident_id IS NOT NULL ORDER BY id)`); got != `pending0es{"n":1}|sent1es{"n":1}|failed2es{"n":1}` {
		t.Errorf("rows: %s", got)
	}
	if got := text(t, conn, `SELECT COUNT(*) FROM deliveries`); got != "4" {
		t.Errorf("%s rows kept, want 4", got)
	}
	// The new states are allowed, an unknown one is not.
	run(t, conn, `INSERT INTO deliveries (channel_id, event, payload, state, next_at, created_at) VALUES (?, 'x', '{}', 'held', 'n', 'c')`, ch)
	run(t, conn, `INSERT INTO deliveries (channel_id, event, payload, state, next_at, created_at) VALUES (?, 'x', '{}', 'digested', 'n', 'c')`, ch)
	if _, err := conn.Exec(`INSERT INTO deliveries (channel_id, event, payload, state, next_at, created_at) VALUES (?, 'x', '{}', 'lost', 'n', 'c')`, ch); err == nil {
		t.Error("an unknown state was accepted")
	}
	// The foreign keys: an incident that goes leaves its deliveries unattached; a channel that goes takes them.
	run(t, conn, `DELETE FROM incidents WHERE id = ?`, inc)
	if got := text(t, conn, `SELECT COUNT(*) FROM deliveries WHERE incident_id IS NULL`); got != "6" {
		t.Errorf("%s unattached after the incident went, want 6", got)
	}
	run(t, conn, `DELETE FROM channels WHERE id = ?`, ch)
	if got := text(t, conn, `SELECT COUNT(*) FROM deliveries`); got != "0" {
		t.Errorf("%s deliveries left after the channel went", got)
	}
}
