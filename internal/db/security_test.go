// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// TestTelegramLinkedOnlyOnNewDatabasesOnly (spec 082, E6, FR-007): migration 0044 turns "only
// linked accounts acknowledge" on for a database without users, and leaves an existing
// installation's value alone.
func TestTelegramLinkedOnlyOnNewDatabasesOnly(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	before := 0
	for i, m := range ms {
		if strings.Contains(m.sql, "SET telegram_ack_linked_only = 1") { // found by content: the number may change at merge
			before = i
		}
	}
	if before == 0 {
		t.Fatal("no migration turns telegram_ack_linked_only on")
	}
	linkedOnly := func(existing bool) int {
		conn, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "epiak.db"), false))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if err := applyMigrations(ctx, conn, ms[:before], nil); err != nil {
			t.Fatal(err)
		}
		if existing {
			if _, err := conn.Exec(`INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('admin', 'x', 'admin', 'x', 'x')`); err != nil {
				t.Fatal(err)
			}
		}
		if err := applyMigrations(ctx, conn, ms, nil); err != nil {
			t.Fatal(err)
		}
		var v int
		if err := conn.QueryRow(`SELECT telegram_ack_linked_only FROM settings`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := linkedOnly(false); v != 1 {
		t.Errorf("new database: %d", v)
	}
	if v := linkedOnly(true); v != 0 {
		t.Errorf("existing installation: %d", v)
	}
}
