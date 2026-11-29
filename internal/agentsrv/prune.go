// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// PruneHistory deletes the agent history older than before, with the audit log's retention
// (ADR-0007, spec 034): reported gaps, finished action runs, finished agent updates and host events. Runs and
// updates still in progress stay however old they look; the sweepers settle them. It returns how
// many rows it deleted.
func PruneHistory(ctx context.Context, d *db.DB, before time.Time) (int64, error) {
	cutoff := db.FormatTime(before)
	var total int64
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM agent_gaps WHERE reported_at < ?`,
			`DELETE FROM action_runs WHERE state NOT IN ('sent', 'running') AND COALESCE(finished_at, requested_at) < ?`,
			`DELETE FROM agent_updates WHERE state <> 'pending' AND COALESCE(finished_at, started_at, '') <> ''
				AND COALESCE(finished_at, started_at) < ?`,
			`DELETE FROM host_events WHERE at < ?`, // spec 087
		} {
			res, err := tx.ExecContext(ctx, q, cutoff)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += n
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("agentsrv: prune history: %w", err)
	}
	return total, nil
}
