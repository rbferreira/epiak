// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/plugin/plugintest"
)

// TestRemovePluginIsOneChange: a plugin that cannot be removed keeps the hosts it created, as a
// cluster does (#388); removed, the hosts go with it and are audited (review of 2026-12-22,
// finding 7).
func TestRemovePluginIsOneChange(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.upload("/plugins", plugintest.Fixture(t, "behave"))
	e.expect(r, 201, "")
	etag := fmt.Sprint(int64(r.body["version_etag"].(float64)))
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "made", "address": "192.0.2.9"}), 201, "")
	sqlExec(e, `UPDATE hosts SET plugin_id = (SELECT id FROM plugins WHERE name = 'behave'), plugin_object = 'o1', plugin_created = 1 WHERE name = 'made'`)

	sqlExec(e, `CREATE TRIGGER refuse_plugin_delete BEFORE DELETE ON plugins BEGIN SELECT RAISE(ABORT, 'no'); END`)
	if r := a.do("DELETE", "/plugins/behave", nil, "If-Match", etag); r.status < 500 {
		t.Fatalf("the removal should fail: %d", r.status)
	}
	e.expect(a.do("GET", "/hosts/made", nil), 200, "")

	sqlExec(e, `DROP TRIGGER refuse_plugin_delete`)
	e.expect(a.do("DELETE", "/plugins/behave", nil, "If-Match", etag), 204, "")
	e.expect(a.do("GET", "/hosts/made", nil), 404, "")
	if got := a.do("GET", "/audit?action=plugin.remove", nil); len(got.list) != 1 {
		t.Fatalf("audit: %v", got.list)
	}
}
