// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// TestResetTwoFactorCommand (spec 089, SC-012): the last administrator, with two-factor on and the
// phone lost, signs in with the password again after `epiak reset-two-factor admin`.
func TestResetTwoFactorCommand(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	clk := clock.NewFake(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	authn := auth.New(d, clk, sealer)
	if _, err := authn.Bootstrap(ctx, "a-long-admin-password"); err != nil {
		t.Fatal(err)
	}
	if err := d.Write(ctx, func(tx *sql.Tx) error { // two-factor on, its secret out of reach
		_, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_sealed = x'00'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if in, err := authn.SignIn(ctx, auth.Attempt{Username: "admin", Password: "a-long-admin-password"}); err != nil || in.Pending == "" {
		t.Fatalf("before: %+v %v", in, err)
	}
	_ = d.Close()

	var out, errOut bytes.Buffer
	getenv := func(k string) string { return map[string]string{"EPIAK_DATA_DIR": dir}[k] }
	if code := resetTwoFactorMain([]string{"admin"}, getenv, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "admin: two-factor sign-in removed") || !strings.Contains(out.String(), "set two-factor up again") {
		t.Errorf("output: %s", out.String())
	}
	if code := resetTwoFactorMain([]string{"nobody"}, getenv, &out, &errOut); code != 1 {
		t.Errorf("unknown user: exit %d", code)
	}

	d, err = db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	authn = auth.New(d, clk, sealer)
	in, err := authn.SignIn(ctx, auth.Attempt{Username: "admin", Password: "a-long-admin-password"})
	if err != nil || in.Session == "" || !in.Principal.MustSetUp {
		t.Errorf("after: %+v %v", in, err)
	}
	var n int
	if err := d.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action = 'two_factor.reset' AND actor_name = 'command line'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit: %d %v", n, err)
	}
}

// A reset that succeeded is reported as one even when its audit entry cannot be written: run again,
// it would say the user had no two-factor (review of spec 089, finding 9).
func TestResetTwoFactorSucceedsWithoutTheAuditEntry(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	clk := clock.NewFake(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.New(d, clk, sealer).Bootstrap(ctx, "a-long-admin-password"); err != nil {
		t.Fatal(err)
	}
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1, totp_sealed = x'00'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `ALTER TABLE audit_log RENAME TO audit_log_away`) // the entry cannot be written
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	msg, err := resetTwoFactor(ctx, dir, "admin", clk)
	if err != nil || !strings.Contains(msg, "two-factor sign-in removed") || !strings.Contains(msg, "audit log entry could not be written") {
		t.Errorf("reset: %q %v", msg, err)
	}
}

// TestMissingKeyBesideADatabase (#670): a database whose key file was left behind is refused with a
// sentence naming the file, and no new key takes the place where the old one must go back.
func TestMissingKeyBesideADatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if _, err := resetTwoFactor(ctx, dir, "admin", clock.Real()); err == nil || !strings.Contains(err.Error(), "secret.key is missing") {
		t.Errorf("reset without the key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); !os.IsNotExist(err) {
		t.Errorf("a new key was made: %v", err)
	}
}
