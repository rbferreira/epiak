// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"database/sql"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

func count(t *testing.T, e *env, table string) int {
	t.Helper()
	var n int
	if err := e.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPruneHistory: spec 034. Gaps, finished runs and finished updates older than the retention
// go; recent ones, and runs and updates still in progress, stay.
func TestPruneHistory(t *testing.T) {
	e := newEnv(t)
	now := e.clock.Now()
	old := db.FormatTime(now.Add(-100 * 24 * time.Hour))
	recent := db.FormatTime(now.Add(-time.Hour))
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		for _, at := range []string{old, recent} {
			if _, err := tx.Exec(`INSERT INTO agent_gaps (host, from_at, to_at, samples, reported_at) VALUES ('web1', ?, ?, 3, ?)`, at, at, at); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO action_runs (host, action, requested_by, requested_at, finished_at, state)
				VALUES ('web1', 'hello', 'ops', ?, ?, 'done')`, at, at); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO agent_updates (host, from_version, to_version, state, started_at, finished_at)
				VALUES ('web1', '0.1.0', '0.2.0', 'done', ?, ?)`, at, at); err != nil {
				return err
			}
		}
		// Old but still in progress.
		if _, err := tx.Exec(`INSERT INTO action_runs (host, action, requested_by, requested_at, state) VALUES ('web1', 'hello', 'ops', ?, 'running')`, old); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO agent_updates (host, from_version, to_version, state, started_at) VALUES ('web1', '0.1.0', '0.2.0', 'pending', ?)`, old)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := PruneHistory(ctx, e.db, now.Add(-90*24*time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	for table, want := range map[string]int{"agent_gaps": 1, "action_runs": 2, "agent_updates": 2} {
		if got := count(t, e, table); got != want {
			t.Errorf("%s: %d rows, want %d", table, got, want)
		}
	}
	// Time moves on: the recent rows age out too, the in-progress ones still stay.
	e.clock.Advance(200 * 24 * time.Hour)
	if n, err := PruneHistory(ctx, e.db, e.clock.Now().Add(-90*24*time.Hour)); err != nil || n != 3 {
		t.Fatalf("second pass pruned %d, %v", n, err)
	}
	if count(t, e, "action_runs") != 1 || count(t, e, "agent_updates") != 1 || count(t, e, "agent_gaps") != 0 {
		t.Error("in-progress rows were pruned or aged rows were kept")
	}
}
