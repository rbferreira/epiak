// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package db

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

// TestMoreChannelsMigrationKeepsWhatRefersToChannels (spec 037): the migration rebuilds channels,
// whose children delete their rows with it unless they are saved and rebuilt. A database with
// channels, a delivery and a remembered message comes out of it with all three, the new kinds are
// accepted, and the cascade still works.
func TestMoreChannelsMigrationKeepsWhatRefersToChannels(t *testing.T) {
	ctx := context.Background()
	conn, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "epiak.db"), false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ms, err := migrations()
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(ms, func(m migration) bool { return m.name == "0020_more_channels.sql" })
	if idx < 0 {
		t.Fatal("no 0020_more_channels.sql")
	}
	if err := applyMigrations(ctx, conn, ms[:idx], nil); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO channels (id, name, kind, language, params, secret, templates, enabled, version, created_at, updated_at)
			VALUES (7, 'ops', 'telegram', 'en', '{"chat_id":"1"}', x'0102', '{}', 1, 3, 'x', 'x')`,
		`INSERT INTO incidents (id, root, root_name, severity, state, opened_at) VALUES (5, 'host:a', 'a', 'critical', 'open', 'x')`,
		`INSERT INTO deliveries (id, channel_id, incident_id, event, payload, state, next_at, created_at)
			VALUES (3, 7, 5, 'opened', '{}', 'pending', 'x', 'x')`,
		`INSERT INTO incident_messages (incident_id, channel_id, message_id) VALUES (5, 7, 101)`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyMigrations(ctx, conn, ms[:idx+1], nil); err != nil {
		t.Fatal(err)
	}
	var secret []byte
	var version, deliveries, messages int
	if err := conn.QueryRowContext(ctx, `SELECT secret, version FROM channels WHERE id = 7`).Scan(&secret, &version); err != nil ||
		!bytes.Equal(secret, []byte{1, 2}) || version != 3 {
		t.Fatalf("channel after the migration: %x %d %v", secret, version, err)
	}
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE id = 3 AND channel_id = 7 AND incident_id = 5`).Scan(&deliveries)
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_messages WHERE message_id = 101`).Scan(&messages)
	if deliveries != 1 || messages != 1 {
		t.Fatalf("deliveries %d, messages %d: want 1 and 1", deliveries, messages)
	}
	for _, kind := range []string{"email", "ntfy", "discord", "slack"} {
		if _, err := conn.ExecContext(ctx, `INSERT INTO channels (name, kind, language, secret, created_at, updated_at) VALUES (?, ?, 'en', x'', 'x', 'x')`, kind, kind); err != nil {
			t.Errorf("kind %s refused: %v", kind, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO channels (name, kind, language, secret, created_at, updated_at) VALUES ('sms', 'sms', 'en', x'', 'x', 'x')`); err == nil {
		t.Error("an unknown kind was accepted")
	}
	if _, err := conn.ExecContext(ctx, `DELETE FROM channels WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries`).Scan(&deliveries)
	_ = conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM incident_messages`).Scan(&messages)
	if deliveries != 0 || messages != 0 {
		t.Errorf("removing a channel left %d deliveries and %d messages", deliveries, messages)
	}
}
