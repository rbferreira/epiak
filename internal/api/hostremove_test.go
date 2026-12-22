// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"database/sql"
	"testing"
)

// Spec 035 (#101): a host a Proxmox VE cluster reads is refused by the single removal too, as the
// bulk removal already refuses it. It comes back at the next read, so removing it changes nothing.
func TestRemoveAHostAReaderOwns(t *testing.T) {
	e, a, _ := bulkFixture(t)
	err := e.api.DB.Write(t.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES ('lab', 'https://192.0.2.20:8006', 'epiak@pve!monitor', x'00', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			return err
		}
		_, err := tx.ExecContext(t.Context(), `UPDATE hosts SET proxmox_cluster_id = (SELECT id FROM proxmox_clusters WHERE name = 'lab'), proxmox_id = 100
			WHERE name = 'web1'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	web := a.do("GET", "/hosts/web1", nil)
	if web.body["proxmox"] == nil {
		t.Fatalf("web1 is not read by the cluster: %v", web.body)
	}

	e.expect(a.do("DELETE", "/hosts/web1", nil, "If-Match", versionOf(web)), 409, "host_proxmox_owned")
	if g := a.do("GET", "/hosts/web1", nil); g.body["name"] != "web1" {
		t.Fatalf("the host went: %v", g.body)
	}

	// The bulk removal says the same: it skips the host with the same reason.
	r := a.do("POST", "/bulk", map[string]any{"action": "remove", "dry_run": true, "objects": []string{"host:web1"}})
	items := r.body["items"].([]any)
	if item := items[0].(map[string]any); item["status"] != "skip" || item["reason"] != "proxmox_owned" {
		t.Fatalf("bulk: %v", item)
	}
}

// A host a Coolify server or a plugin makes is refused too, in the single and the bulk removal: the
// reader makes it again at its next read, without the labels and dependencies it was given (review
// of 2026-12-22, finding 8).
func TestRemoveAHostACoolifyOrPluginOwns(t *testing.T) {
	e, a, _ := bulkFixture(t)
	err := e.api.DB.Write(t.Context(), func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO coolify_instances (id, name, url, secret, created_at, updated_at) VALUES (1, 'cool', 'https://192.0.2.30', x'00', 'x', 'x')`,
			`UPDATE hosts SET coolify_instance_id = 1, coolify_id = 'server/abc' WHERE name = 'web1'`,
			`INSERT INTO plugins (id, name, module_version, sha256, describe, created_at, updated_at) VALUES (1, 'unifi', '1', 'x', '{}', 'x', 'x')`,
			`UPDATE hosts SET plugin_id = 1, plugin_object = 'o1' WHERE name = 'db1'`,
		} {
			if _, err := tx.ExecContext(t.Context(), q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for host, owner := range map[string]string{"web1": "coolify", "db1": "plugin"} {
		h := a.do("GET", "/hosts/"+host, nil)
		e.expect(a.do("DELETE", "/hosts/"+host, nil, "If-Match", versionOf(h)), 409, "host_"+owner+"_owned")
		r := a.do("POST", "/bulk", map[string]any{"action": "remove", "dry_run": true, "objects": []string{"host:" + host}})
		if item := r.body["items"].([]any)[0].(map[string]any); item["status"] != "skip" || item["reason"] != owner+"_owned" {
			t.Fatalf("bulk %s: %v", host, item)
		}
	}
}
