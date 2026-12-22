// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/db"
)

// TestChecksListReadsAgentPoliciesOnce: the list of checks run from agents asks the database the same
// number of times however many checks there are (review of 2026-12-22, finding 10; spec 073).
func TestChecksListReadsAgentPoliciesOnce(t *testing.T) {
	var counter *db.QueryCounter
	openDB = func(ctx context.Context, path string) (*db.DB, error) {
		d, c, err := db.OpenCounting(ctx, path)
		counter = c
		return d, err
	}
	t.Cleanup(func() { openDB = func(ctx context.Context, path string) (*db.DB, error) { return db.Open(ctx, path) } })
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "edge", "address": "192.0.2.10"}), 201, "")
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at, can_probe, probe_policy)
			VALUES ((SELECT id FROM hosts WHERE name = 'edge'), 's', '2027-01-01T00:00:00Z', '0.3.0', 'amd64', '2026-11-29T12:00:00Z', 1,
			'{"state":"on","path":"/etc/epiak/vantage.yaml","targets":["192.0.2.0/24"],"ports":[443],"kinds":["tcp"],"allow":{},"runs_per_minute":30}')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	add := func(from, to int) {
		for n := from; n <= to; n++ {
			name := fmt.Sprintf("web%d", n)
			e.expect(a.do("POST", "/hosts", map[string]any{"name": name, "address": fmt.Sprintf("198.51.100.%d", n)}), 201, "")
			e.expect(a.do("POST", "/checks", map[string]any{"host": name, "name": "port", "type": "tcp", "params": map[string]any{"port": 443},
				"vantages": []string{"server", "agent:edge"}}), 201, "")
		}
	}
	count := func() int64 {
		counter.Reset()
		e.expect(a.do("GET", "/checks", nil), 200, "")
		return counter.Count()
	}
	add(1, 2)
	few := count()
	add(3, 20)
	if many := count(); many != few {
		t.Errorf("GET /checks asked %d times with 2 agent checks and %d with 20", few, many)
	}
}
