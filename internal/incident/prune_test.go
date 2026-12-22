// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var (
	pruneNow = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	pruneDay = 24 * time.Hour
)

func pruneDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO channels (id, name, kind, language, secret, created_at, updated_at)
			VALUES (1, 'ops', 'webhook', 'en', X'00', ?, ?)`, db.FormatTime(pruneNow), db.FormatTime(pruneNow)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO knowledge_entries (id, type, title, status, origin, created_by, created_at, updated_at)
			VALUES (1, 'note', 'a note', 'confirmed', 'person', 'me', ?, ?)`, db.FormatTime(pruneNow), db.FormatTime(pruneNow))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

// seedIncident writes an incident with the rows the engine writes for it. A zero resolved time
// leaves it open. merged is the id of the incident it was merged into, 0 for none.
func seedIncident(t *testing.T, d *db.DB, id int64, opened, resolved time.Time, merged int64) {
	t.Helper()
	state, resolvedAt, resolution := "open", any(nil), any(nil)
	if !resolved.IsZero() {
		state, resolvedAt, resolution = "resolved", db.FormatTime(resolved), "resolved"
	}
	var mergedInto any
	if merged != 0 {
		mergedInto = merged
	}
	o := db.FormatTime(opened)
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		stmts := []struct {
			q    string
			args []any
		}{
			{`INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at, resolution, merged_into)
				VALUES (?, 'host:x', 'x', 'high', ?, ?, ?, ?, ?)`,
				[]any{id, state, o, resolvedAt, resolution, mergedInto}},
			{`INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (?, 'host:y', 'y', ?)`, []any{id, o}},
			{`INSERT INTO incident_events (incident_id, at, kind) VALUES (?, ?, 'opened')`, []any{id, o}},
			{`INSERT INTO incident_messages (incident_id, channel_id, message_id) VALUES (?, 1, ?)`, []any{id, id}},
			{`INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
				VALUES (1, ?, 'opened', '{}', 'sent', ?, ?)`, []any{id, o, o}},
			{`INSERT INTO incident_causes (incident_id, found_at) VALUES (?, ?)`, []any{id, o}},
			{`INSERT INTO cause_ratings (incident_id, of, verdict, source, rated_by, rated_at) VALUES (?, 'rules', 'up', 'rules', 'me', ?)`,
				[]any{id, o}},
			{`INSERT INTO knowledge_incidents (entry_id, incident_id) VALUES (1, ?)`, []any{id}},
		}
		for _, s := range stmts {
			if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
				return fmt.Errorf("seed %d: %w", id, err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func rowCount(t *testing.T, d *db.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.Read().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// childRows counts the rows that refer to incident id in every table that refers to incidents.
func childRows(t *testing.T, d *db.DB, id int64) int {
	t.Helper()
	n := 0
	for _, table := range []string{"incident_impacts", "incident_events", "incident_messages", "deliveries",
		"incident_causes", "cause_ratings", "knowledge_incidents"} {
		n += rowCount(t, d, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE incident_id = ?", table), id)
	}
	return n
}

func TestPruneDeletesOnlyResolvedHistoryPastRetention(t *testing.T) {
	d := pruneDB(t)
	before := pruneNow.Add(-30 * pruneDay)
	old := pruneNow.Add(-60 * pruneDay)
	oldResolved := pruneNow.Add(-40 * pruneDay)
	// old, resolved: pruned
	seedIncident(t, d, 1, old, oldResolved, 0)
	// old, still open: kept
	seedIncident(t, d, 2, old, time.Time{}, 0)
	// recent, resolved: kept
	seedIncident(t, d, 3, pruneNow.Add(-2*pruneDay), pruneNow.Add(-pruneDay), 0)
	// old, but a delivery is pending
	seedIncident(t, d, 4, old, oldResolved, 0)
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'pending' WHERE incident_id = 4`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// merge target, old: pruned after its child
	seedIncident(t, d, 5, old, oldResolved, 0)
	// merged into 5, old: pruned first
	seedIncident(t, d, 6, old, oldResolved, 5)
	// merge target of a recent child: kept
	seedIncident(t, d, 7, old, oldResolved, 0)
	seedIncident(t, d, 8, pruneNow.Add(-2*pruneDay), pruneNow.Add(-pruneDay), 7)

	n, err := Prune(ctx, d, before)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("deleted %d incidents, want 3 (1, 5, 6)", n)
	}
	for _, id := range []int64{1, 5, 6} {
		if got := rowCount(t, d, `SELECT COUNT(*) FROM incidents WHERE id = ?`, id); got != 0 {
			t.Errorf("incident %d still there", id)
		}
		if got := childRows(t, d, id); got != 0 {
			t.Errorf("incident %d: %d child rows left", id, got)
		}
	}
	for _, id := range []int64{2, 3, 4, 7, 8} {
		if got := rowCount(t, d, `SELECT COUNT(*) FROM incidents WHERE id = ?`, id); got != 1 {
			t.Errorf("incident %d was deleted", id)
		}
		if got := childRows(t, d, id); got == 0 {
			t.Errorf("incident %d lost its child rows", id)
		}
	}
	if got := rowCount(t, d, `SELECT COUNT(*) FROM deliveries WHERE incident_id = 4 AND state = 'pending'`); got != 1 {
		t.Errorf("the pending delivery of incident 4 was deleted")
	}
	if got := rowCount(t, d, `SELECT COUNT(*) FROM knowledge_entries WHERE id = 1`); got != 1 {
		t.Errorf("a knowledge entry linked to a pruned incident was deleted")
	}
}

func TestPruneWorksInBatches(t *testing.T) {
	d := pruneDB(t)
	const old = 2*pruneBatch + 500
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		for i := 1; i <= old; i++ {
			if _, err := tx.ExecContext(ctx, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at)
				VALUES (?, 'host:x', 'x', 'high', 'resolved', ?, ?)`, i, db.FormatTime(pruneNow.Add(-60*pruneDay)),
				db.FormatTime(pruneNow.Add(-40*pruneDay))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	n, err := Prune(ctx, d, pruneNow.Add(-30*pruneDay))
	if err != nil {
		t.Fatal(err)
	}
	if n != old-1 {
		t.Errorf("deleted %d incidents, want %d (all but the newest)", n, old-1)
	}
	if left := rowCount(t, d, `SELECT COUNT(*) FROM incidents`); left != 1 {
		t.Errorf("%d incidents left, want the newest only", left)
	}
}

// The newest incident is never pruned, so its id is never handed to the next one: the knowledge
// and summary cursors record the last id they processed and would skip a reused one.
func TestPruneKeepsTheNewestIncidentSoIDsAreNotReused(t *testing.T) {
	d := pruneDB(t)
	old, oldResolved := pruneNow.Add(-60*pruneDay), pruneNow.Add(-40*pruneDay)
	seedIncident(t, d, 1, old, oldResolved, 0)
	seedIncident(t, d, 2, old, oldResolved, 0)
	n, err := Prune(ctx, d, pruneNow.Add(-30*pruneDay))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || rowCount(t, d, `SELECT COUNT(*) FROM incidents WHERE id = 2`) != 1 {
		t.Fatalf("deleted %d, want 1 with incident 2 kept", n)
	}
	var next int64
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO incidents (root, root_name, severity, state, opened_at)
			VALUES ('host:x', 'x', 'high', 'open', ?)`, db.FormatTime(pruneNow))
		if err != nil {
			return err
		}
		next, err = res.LastInsertId()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if next != 3 {
		t.Errorf("the next incident got id %d, want 3", next)
	}
}

// Deliveries that belong to no incident are pruned with the history; a pending one stays.
func TestPruneDeletesOldDeliveriesWithoutAnIncident(t *testing.T) {
	d := pruneDB(t)
	old, recent := db.FormatTime(pruneNow.Add(-40*pruneDay)), db.FormatTime(pruneNow.Add(-pruneDay))
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		for _, row := range []struct{ state, at string }{{"sent", old}, {"failed", old}, {"pending", old}, {"sent", recent}} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
				VALUES (1, NULL, 'report', '{}', ?, ?, ?)`, row.state, row.at, row.at); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Prune(ctx, d, pruneNow.Add(-30*pruneDay)); err != nil {
		t.Fatal(err)
	}
	if got := rowCount(t, d, `SELECT COUNT(*) FROM deliveries WHERE incident_id IS NULL AND state = 'pending'`); got != 1 {
		t.Errorf("the pending delivery: %d", got)
	}
	if got := rowCount(t, d, `SELECT COUNT(*) FROM deliveries WHERE incident_id IS NULL`); got != 2 {
		t.Errorf("%d deliveries are left, want the pending one and the recent one", got)
	}
}
