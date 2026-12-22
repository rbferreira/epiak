// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// TestCopyHistoryFromAnOlderSchema: a backup from before history tables changed (incident_causes
// gained a column in 0049, repair_proposals was rebuilt in 0056) is restored without history: the
// current history goes into it by the columns both have, and the migrations that follow bring the
// rest (#363).
func TestCopyHistoryFromAnOlderSchema(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	conn, err := sql.Open("sqlite", dsn(backup, false))
	if err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, conn, ms[:48], nil); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	cur, curPath := openTemp(t)
	err = cur.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, opened_at)
			VALUES (7, 'host:web1', 'web1', 'high', 'resolved', 'x')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO incident_causes (incident_id, found_at, model_answer) VALUES (7, 'x', 'the disk is full')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = cur.Close()

	if err := CopyHistory(ctx, backup, curPath); err != nil {
		t.Fatalf("CopyHistory into an older schema: %v", err)
	}
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatalf("migrating the restored database: %v", err)
	}
	defer func() { _ = restored.Close() }()
	var root string
	if err := restored.Read().QueryRow(`SELECT root FROM incidents WHERE id = 7`).Scan(&root); err != nil || root != "host:web1" {
		t.Errorf("the incident after the restore: %q %v", root, err)
	}
	var n int
	if err := restored.Read().QueryRow(`SELECT COUNT(*) FROM incident_causes WHERE incident_id = 7`).Scan(&n); err != nil || n != 1 {
		t.Errorf("the cause after the restore: %d %v", n, err)
	}
}

// TestCopyHistoryIntoANarrowerKey: before schema 49 an incident had one cause rating; since, one for
// the rules and one for the model. Copied into a backup from before, one of them is kept, and the
// copy does not fail (#675).
func TestCopyHistoryIntoANarrowerKey(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.db")
	conn, err := sql.Open("sqlite", dsn(backup, false))
	if err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, conn, ms[:48], nil); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	cur, curPath := openTemp(t)
	err = cur.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO incidents (id, root, root_name, severity, state, opened_at)
			VALUES (7, 'host:web1', 'web1', 'high', 'resolved', 'x');
			INSERT INTO cause_ratings (incident_id, of, verdict, source, rated_by, rated_at) VALUES
				(7, 'rules', 'up', 'rules', 'admin', 'x'), (7, 'model', 'down', 'qwen', 'admin', 'x')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = cur.Close()

	if err := CopyHistory(ctx, backup, curPath); err != nil {
		t.Fatalf("CopyHistory into a schema-48 database: %v", err)
	}
	restored, err := Open(ctx, backup)
	if err != nil {
		t.Fatalf("migrating the restored database: %v", err)
	}
	defer func() { _ = restored.Close() }()
	var n int
	if err := restored.Read().QueryRow(`SELECT COUNT(*) FROM cause_ratings WHERE incident_id = 7`).Scan(&n); err != nil || n != 1 {
		t.Errorf("ratings after the restore: %d %v", n, err)
	}
}
