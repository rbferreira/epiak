// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"database/sql"
	"slices"
	"testing"
)

// TestListOfAHost: a host's incidents are its own, what brought it down and those of everything on
// it, gone or not, and never those of a host or a container whose name only looks like its (#464).
func TestListOfAHost(t *testing.T) {
	d := pruneDB(t)
	if err := d.Write(ctx, func(tx *sql.Tx) error {
		for i, r := range [][2]string{
			{"host:db1", "db1"},                               // 1: itself
			{"check:9", "db1/postgres"},                       // 2: a check on it now
			{"threshold:4/ab", "@linux_oom|db1|reports"},      // 3: a limit, by its coded name
			{"container:db1/cache", "@container|db1|cache"},   // 4: a container that is gone
			{"threshold:5/cd", "@linux_disk|db1"},             // 5: a coded name that ends with the host
			{"host:pve1", "pve1"},                             // 6: it took db1 down with it
			{"host:db10", "db10"},                             // 7: another host
			{"container:web1/db1", "@container|web1|db1"},     // 8: a container named as the host
			{"container:db10/cache", "@linux_oom|db10|cache"}, // 9: another host's container
			{"check:10", "web1/db1"},                          // 10: another host's check
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at)
				VALUES (?, ?, ?, 'high', 'resolved', '2026-12-16T00:00:00Z', '2026-12-16T01:00:00Z')`, i+1, r[0], r[1]); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (6, 'host:db1', 'db1', '2026-12-16T00:00:00Z')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		filter Filter
		want   []int64
	}{
		{Filter{State: "all", Host: "db1", On: []string{"host:db1", "check:9"}}, []int64{6, 5, 4, 3, 2, 1}},
		{Filter{State: "all", Host: "db1"}, []int64{6, 5, 4, 3, 1}},
		{Filter{State: "open", Host: "db1"}, nil},
		{Filter{State: "all", Host: "db"}, nil},
		{Filter{State: "all", Host: "d%"}, nil},
	} {
		got, err := List(ctx, d, c.filter)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, s := range got {
			ids = append(ids, s.ID)
		}
		if !slices.Equal(ids, c.want) {
			t.Errorf("%+v: %v, want %v", c.filter, ids, c.want)
		}
	}
}
