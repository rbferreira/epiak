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

// TestPolicyDefaults (spec 089, SC-011, FR-009, FR-012): the migration requires two-factor of
// administrators on a new database only; an upgraded installation keeps signing in as before, and
// its open sessions get a public id and keep working.
func TestPolicyDefaults(t *testing.T) {
	ctx := context.Background()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	before := 0
	for i, m := range ms {
		if strings.Contains(m.sql, "SET two_factor_policy = 'admins'") { // by content: the number may change at merge
			before = i
		}
	}
	if before == 0 {
		t.Fatal("no migration sets the two-factor policy")
	}
	policy := func(existing bool) (string, int) {
		conn, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "epiak.db"), false))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if err := applyMigrations(ctx, conn, ms[:before], nil); err != nil {
			t.Fatal(err)
		}
		if existing {
			for _, q := range []string{
				`INSERT INTO users (id, username, password_hash, role, created_at, updated_at) VALUES (1, 'admin', 'x', 'admin', 'x', 'x')`,
				`INSERT INTO sessions (id_hash, user_id, csrf_token, source, created_at, last_seen_at) VALUES (x'01', 1, 'c', '192.0.2.1', 'x', 'x')`,
				`INSERT INTO sessions (id_hash, user_id, csrf_token, source, created_at, last_seen_at) VALUES (x'02', 1, 'c', '192.0.2.1', 'x', 'x')`,
			} {
				if _, err := conn.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := applyMigrations(ctx, conn, ms, nil); err != nil {
			t.Fatal(err)
		}
		var p string
		if err := conn.QueryRow(`SELECT two_factor_policy FROM settings`).Scan(&p); err != nil {
			t.Fatal(err)
		}
		var ids int
		if err := conn.QueryRow(`SELECT COUNT(DISTINCT public_id) FROM sessions WHERE public_id IS NOT NULL`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return p, ids
	}
	if p, _ := policy(false); p != "admins" {
		t.Errorf("new database: %q", p)
	}
	if p, ids := policy(true); p != "off" || ids != 2 {
		t.Errorf("existing installation: policy %q, %d sessions with a public id", p, ids)
	}
}
