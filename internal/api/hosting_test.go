// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// A host's page says which machines it runs on, nearest first, so the UI can look up the
// temperature of the physical one (spec 013, FR-005); a host that runs on nothing says nothing.
func TestHostGivesTheMachinesItRunsOn(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	for _, n := range []string{"node", "vm", "app"} {
		e.expect(a.do("POST", "/hosts", map[string]any{"name": n, "address": "192.0.2.1"}), 201, "")
	}
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE hosts SET proxmox_parent = CASE name WHEN 'app' THEN 'vm' WHEN 'vm' THEN 'node' END
			WHERE name IN ('app', 'vm')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	r := a.do("GET", "/hosts/app", nil)
	e.expect(r, 200, "")
	var got []string
	for _, x := range r.body["hosted_on"].([]any) {
		got = append(got, x.(string))
	}
	if !slices.Equal(got, []string{"vm", "node"}) {
		t.Errorf("hosted_on %v", got)
	}
	r = a.do("GET", "/hosts/node", nil)
	e.expect(r, 200, "")
	if _, ok := r.body["hosted_on"]; ok {
		t.Errorf("a node runs on nothing: %v", r.body["hosted_on"])
	}
}
