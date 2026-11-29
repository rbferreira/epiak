// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// TestWarnStoredCredentials (spec 034): one warning for each object whose stored URL still has a
// password, naming the object and never the password; clean objects are not mentioned.
func TestWarnStoredCredentials(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC))
	const leak = "s3cret-pw"
	err = d.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO channels (name, kind, language, params, secret, templates, enabled, created_at, updated_at)
				VALUES ('old', 'webhook', 'en', '{"url":"https://bot:` + leak + `@hooks.example.com/a"}', x'00', '{}', 1, 'x', 'x'),
				       ('clean', 'webhook', 'en', '{"url":"https://hooks.example.com/b"}', x'00', '{}', 1, 'x', 'x')`,
			`INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
				VALUES ('pve', 'https://bot:` + leak + `@192.0.2.10:8006', 'epiak@pve!m', x'00', 'x', 'x')`,
			`INSERT INTO coolify_instances (name, url, secret, created_at, updated_at)
				VALUES ('cool', 'http://bot:` + leak + `@192.0.2.11:8000', x'00', 'x', 'x')`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	n := warnStoredCredentials(ctx, log, notify.NewStore(d, clk, sealer), proxmox.NewStore(d, clk, sealer), coolify.NewStore(d, clk, sealer))
	out := buf.String()
	if n != 3 || strings.Count(out, "level=WARN") != 3 {
		t.Errorf("%d warnings:\n%s", n, out)
	}
	for _, want := range []string{"name=old", "name=pve", "name=cool"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, leak) || strings.Contains(out, "clean") {
		t.Errorf("the log leaks or names a clean object:\n%s", out)
	}
}
