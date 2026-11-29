// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const offsiteSecret = "s3-secret-access-key-for-the-test"

// anyS3 accepts every PUT and DELETE, or refuses them with 403 while deny is set.
func anyS3(t *testing.T, deny *bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *deny {
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `<Error><Code>AccessDenied</Code><Message>no</Message></Error>`)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func offsiteBody(endpoint string, extra map[string]any) map[string]any {
	b := map[string]any{"kind": "s3", "s3": map[string]any{"endpoint": endpoint, "region": "eu-test-1", "bucket": "epiak-backups",
		"prefix": "prod", "access_key_id": "AKIAEXAMPLE", "path_style": true}}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func TestOffsiteSettings(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	deny := false
	s3 := anyS3(t, &deny)

	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("GET", "/settings/backup-offsite", nil), 403, "forbidden")

	r := a.do("GET", "/settings/backup-offsite", nil)
	e.expect(r, 200, "")
	if r.body["kind"] != "none" || r.body["secret_set"] != false {
		t.Fatalf("nothing saved yet: %s", r.raw)
	}

	// A new target needs its secret; the field is named.
	r = a.do("PUT", "/settings/backup-offsite", offsiteBody(s3.URL, nil))
	e.expect(r, 400, "offsite_required")
	if r.body["params"].(map[string]any)["field"] != "secret" {
		t.Errorf("field = %v", r.body["params"])
	}
	r = a.do("PUT", "/settings/backup-offsite", offsiteBody(s3.URL, map[string]any{"secret": offsiteSecret}))
	e.expect(r, 200, "")
	if r.body["secret_set"] != true || strings.Contains(r.raw, offsiteSecret) {
		t.Fatalf("saved: %s", r.raw)
	}
	version := versionOf(r)
	for _, path := range []string{"/settings/backup-offsite", "/audit?action=settings.backup_offsite", "/settings"} {
		if got := a.do("GET", path, nil); strings.Contains(got.raw, offsiteSecret) {
			t.Errorf("the secret is in GET %s", path)
		}
	}
	if got := a.do("GET", "/audit?action=settings.backup_offsite", nil); len(got.list) != 1 {
		t.Errorf("audit entries: %s", got.raw)
	}

	// Save again without the secret: kept. Another address without it: refused.
	moved := offsiteBody(s3.URL, nil)
	moved["s3"].(map[string]any)["bucket"] = "another"
	r = a.do("PUT", "/settings/backup-offsite", moved, "If-Match", version)
	e.expect(r, 200, "")
	e.expect(a.do("PUT", "/settings/backup-offsite", moved, "If-Match", version), 409, "version_conflict")
	moved["s3"].(map[string]any)["endpoint"] = "https://s3.example.com"
	e.expect(a.do("PUT", "/settings/backup-offsite", moved, "If-Match", versionOf(r)), 400, "offsite_new_address_needs_secret")

	// Test, with the saved secret; then a refusal in the service's words; then nothing listening.
	e.expect(a.do("POST", "/settings/backup-offsite/test", offsiteBody(s3.URL, nil)), 200, "")
	deny = true
	r = a.do("POST", "/settings/backup-offsite/test", offsiteBody(s3.URL, nil))
	e.expect(r, 502, "offsite_test_failed")
	if !strings.Contains(fmt.Sprint(r.body["message"]), "AccessDenied") {
		t.Errorf("the refusal's words are missing: %s", r.raw)
	}
	deny = false
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "http://" + l.Addr().String()
	_ = l.Close()
	e.expect(a.do("POST", "/settings/backup-offsite/test", offsiteBody(closed, map[string]any{"secret": "x"})), 502, "offsite_test_failed")

	// SFTP: the host key is read first; saving needs the fingerprint.
	sftp := map[string]any{"kind": "sftp", "secret": "pw", "sftp": map[string]any{"host": "127.0.0.1", "username": "epiak", "auth": "password", "directory": "backups"}}
	e.expect(a.do("PUT", "/settings/backup-offsite", sftp, "If-Match", versionOf(a.do("GET", "/settings/backup-offsite", nil))), 400, "offsite_required")

	// None removes it.
	cur := a.do("GET", "/settings/backup-offsite", nil)
	e.expect(a.do("PUT", "/settings/backup-offsite", map[string]any{"kind": "none"}, "If-Match", versionOf(cur)), 200, "")
	if r := a.do("GET", "/settings/backup-offsite", nil); r.body["kind"] != "none" {
		t.Errorf("after removal: %s", r.raw)
	}
}
