// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rbferreira/epiak/internal/db"
)

// TestListIsNotCutInSilence: the open incidents come whole when no limit is asked for, and a limit
// past the most allowed gives the most, not the default (#445).
func TestListIsNotCutInSilence(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300)
			INSERT INTO incidents (root, root_name, severity, state, opened_at, resolved_at)
			SELECT 'host:h' || i, 'h' || i, 'high', iif(i <= 150, 'open', 'resolved'), '2026-12-16T00:00:00Z', iif(i <= 150, NULL, '2026-12-16T01:00:00Z') FROM n`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		filter Filter
		want   int
	}{
		{Filter{}, 150}, {Filter{State: "open"}, 150}, {Filter{State: "open", Limit: 20}, 20},
		{Filter{State: "resolved"}, 100}, {Filter{State: "all", Limit: 5000}, 300},
	} {
		if got, err := List(ctx, d, c.filter); err != nil || len(got) != c.want {
			t.Errorf("%+v: %d incidents (%v), want %d", c.filter, len(got), err, c.want)
		}
	}
}
