// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
)

// TestStoredURLCredentialsAreFlagged (spec 034): a webhook, Proxmox or Coolify URL stored with a
// user and password before they were refused is shown without them and flagged; the secret is in
// no response, in the lists or one by one; a clean one is not flagged.
func TestStoredURLCredentialsAreFlagged(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	ctx := context.Background()
	const leak = "s3cret-pw"

	e.expect(a.do("POST", "/channels", map[string]any{"name": "old", "kind": "webhook", "url": "https://hooks.example.com/a"}), 201, "")
	e.expect(a.do("POST", "/channels", map[string]any{"name": "clean", "kind": "webhook", "url": "https://hooks.example.com/b"}), 201, "")
	// Stored the way an older version allowed: straight into the tables.
	rows := []string{
		`UPDATE channels SET params = '{"url":"https://bot:` + leak + `@hooks.example.com/a"}' WHERE name = 'old'`,
		`INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES ('pve', 'https://bot:` + leak + `@192.0.2.10:8006', 'epiak@pve!m', x'00', 'x', 'x')`,
		`INSERT INTO coolify_instances (name, url, secret, interval_s, enabled, version, created_at, updated_at)
			VALUES ('cool', 'http://bot:` + leak + `@192.0.2.11:8000', x'00', 60, 1, 1, 'x', 'x')`,
	}
	for _, q := range rows {
		if err := e.api.DB.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q); return err }); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	for _, path := range []string{"/channels", "/proxmox/clusters", "/coolify/instances"} {
		r := a.do("GET", path, nil)
		e.expect(r, 200, "")
		if strings.Contains(r.raw, leak) {
			t.Errorf("GET %s leaks the password: %s", path, r.raw)
		}
	}
	flags := map[string]bool{}
	for _, c := range a.do("GET", "/channels", nil).list {
		m := c.(map[string]any)
		flags[m["name"].(string)] = m["url_has_credentials"] == true
	}
	if !flags["old"] || flags["clean"] {
		t.Errorf("channel flags: %v", flags)
	}
	for path, name := range map[string]string{"/proxmox/clusters/pve": "pve", "/coolify/instances/cool": "cool"} {
		r := a.do("GET", path, nil)
		e.expect(r, 200, "")
		if r.body["url_has_credentials"] != true || strings.Contains(r.raw, leak) || strings.Contains(r.body["url"].(string), "@") {
			t.Errorf("%s: %s", name, r.raw)
		}
	}
	// Saving the shown address stores it without the credentials, and the flag goes.
	var id any
	var ver string
	for _, c := range a.do("GET", "/channels", nil).list {
		if m := c.(map[string]any); m["name"] == "old" {
			id, ver = m["id"], strings.TrimSpace(strings.Trim(formatVersion(m["version"]), `"`))
		}
	}
	path := "/channels/" + formatVersion(id)
	r := a.do("GET", path, nil)
	r = a.do("PATCH", path, map[string]any{"url": r.body["url"]}, "If-Match", ver)
	e.expect(r, 200, "")
	if r.body["url_has_credentials"] != false || strings.Contains(r.raw, leak) {
		t.Errorf("after saving: %s", r.raw)
	}
}

func formatVersion(v any) string { return strconv.FormatInt(int64(v.(float64)), 10) }
