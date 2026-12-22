// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// PruneEnded removes the one-time windows that ended before before, with the history retention
// (ADR-0007): they never run again, and nothing keeps them. Recurring windows and switches stay.
// It returns how many it removed.
func (m *Windows) PruneEnded(ctx context.Context, before time.Time) (int64, error) {
	var n int64
	err := m.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE kind = 'once' AND ends_at < ?`, db.FormatTime(before))
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("inventory: prune windows: %w", err)
	}
	if n > 0 {
		return n, m.Load(ctx)
	}
	return 0, nil
}
