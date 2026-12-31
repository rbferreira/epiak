// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/kfault"
)

// Spec 121: accepting is followed by an evaluation, and the evaluator's question is answered for
// the kernel fault threshold of the Linux package only, by the flag of the series.
func TestAcceptedKernelFaultsAnswerTheEvaluator(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	err = d.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('pve2', '192.0.2.2', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, 'kernel_fault', 'k1', '{"flag":"warning","where":"mm/x.c:12","release":"7.0.14-32-pve"}', ? FROM hosts`,
			db.FormatTime(now.Add(-time.Hour)), db.FormatTime(now))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	finder := &kfault.Finder{DB: d}
	evaluations := 0
	k := &kernelFaults{finder: finder, clock: clock.NewFake(now), evaluate: func(context.Context) { evaluations++ }}
	ask := func(pkg, name, flag string) bool {
		t.Helper()
		q, err := acceptedFaults(finder)(ctx)
		if err != nil {
			t.Fatal(err)
		}
		by, ok := q(pkg, name, "pve2", map[string]string{"host": "pve2", "flag": flag})
		return ok && by == "alex"
	}
	if ask("linux", "kernel_fault", "warning") {
		t.Fatal("accepted before anyone did")
	}
	if _, err := k.Accept(ctx, "pve2", "oops", "alex"); err == nil || evaluations != 0 {
		t.Fatalf("a refused acceptance: %v, %d evaluations", err, evaluations)
	}
	if a, err := k.Accept(ctx, "pve2", "warning", "alex"); err != nil || evaluations != 1 || !a.At.Equal(now) {
		t.Fatalf("accept: %+v %v, %d evaluations", a, err, evaluations)
	}
	if !ask("linux", "kernel_fault", "warning") || ask("linux", "kernel_fault", "oops") || ask("linux", "oom_kill", "warning") || ask("proxmox", "kernel_fault", "warning") {
		t.Fatal("only the accepted flag of the Linux package's kernel fault threshold is quiet")
	}
	if had, err := k.Remove(ctx, "pve2", "warning"); err != nil || !had || evaluations != 2 {
		t.Fatalf("remove: %v %v, %d evaluations", had, err, evaluations)
	}
	if had, _ := k.Remove(ctx, "pve2", "warning"); had || evaluations != 2 {
		t.Fatal("removing nothing evaluated again")
	}
}
