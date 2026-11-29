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

// Spec 075: the rebuild of checks keeps every row and lets a speed check in.
func TestSpeedCheckMigrationKeepsChecks(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	cut := slices.IndexFunc(ms, func(m migration) bool { return m.version == 39 })
	if cut < 1 {
		t.Fatalf("no migration 39 in %d", len(ms))
	}
	conn, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "epiak.db"), false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := applyMigrations(ctx, conn, ms[:cut], nil); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO checks (name, type, params, interval_s, timeout_s, severity, recover_s, created_at, updated_at)
		VALUES (?, ?, '{}', ?, 10, 'high', 5, 'x', 'x')`
	if _, err := conn.Exec(insert, "old", "ping", 3600); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(insert, "speed", "speed", 21600); err == nil {
		t.Fatal("before the migration a speed check was accepted")
	}
	if err := applyMigrations(ctx, conn, ms, nil); err != nil {
		t.Fatal(err)
	}
	var typ string
	var interval, recoverS int
	if err := conn.QueryRow(`SELECT type, interval_s, recover_s FROM checks WHERE name = 'old'`).Scan(&typ, &interval, &recoverS); err != nil ||
		typ != "ping" || interval != 3600 || recoverS != 5 {
		t.Errorf("kept check: %s %d %d %v", typ, interval, recoverS, err)
	}
	if _, err := conn.Exec(insert, "speed", "speed", 21600); err != nil {
		t.Errorf("speed check after the migration: %v", err)
	}
	if _, err := conn.Exec(insert, "ping", "ping", 90000); err == nil {
		t.Error("an interval over a day was accepted")
	}
	if _, err := conn.Exec(insert, "old", "ping", 60); err == nil {
		t.Error("the unique name index was lost")
	}
}
