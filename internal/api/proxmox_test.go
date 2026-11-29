// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/proxmox"
)

// labCluster answers the API requests a test read makes with the lab cluster's recorded answers
// (internal/proxmox/testdata/lab). perms replaces the token's permissions when set.
func labCluster(t *testing.T, perms string) *httptest.Server {
	t.Helper()
	dir := filepath.Join("..", "proxmox", "testdata", "lab")
	files := map[*regexp.Regexp]string{
		regexp.MustCompile(`^/version$`):                          "version",
		regexp.MustCompile(`^/cluster/status$`):                   "cluster_status",
		regexp.MustCompile(`^/cluster/resources$`):                "cluster_resources",
		regexp.MustCompile(`^/access/permissions$`):               "access_permissions",
		regexp.MustCompile(`^/cluster/backup-info/not-backed-up`): "not_backed_up",
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "PVEAPIToken=epiak@pve!monitor=s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if path == "/access/permissions" && perms != "" {
			_, _ = w.Write([]byte(perms))
			return
		}
		for re, f := range files {
			if re.MatchString(path) {
				b, err := os.ReadFile(filepath.Join(dir, f+".json"))
				if err != nil {
					t.Error(err)
				}
				_, _ = w.Write(b)
				return
			}
		}
		_, _ = w.Write([]byte(`{"data":[]}`)) // configurations, addresses and backups: none
	}))
	t.Cleanup(ts.Close)
	return ts
}

// Adding a Proxmox VE cluster (spec 005, FR-008): the certificate to confirm, a token that can
// write refused, a test that changes nothing, and the secret never returned.
func TestProxmoxClusters(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	pve := labCluster(t, "")
	in := map[string]any{"name": "lab", "url": pve.URL, "token_id": "epiak@pve!monitor", "secret": "s3cret"}

	// First contact: the certificate is unknown, and its fingerprint comes back to be confirmed.
	r := a.do("POST", "/proxmox/test", in)
	e.expect(r, 422, "tls_unknown")
	fp := proxmox.Fingerprint(pve.Certificate().Raw)
	if r.body["params"].(map[string]any)["fingerprint"] != fp {
		t.Fatalf("fingerprint %v, want %s", r.body, fp)
	}
	in["tls_fingerprint"] = fp

	// The test reads it and says what would happen, changing nothing.
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve2", "address": "10.100.0.3"}), 201, "")
	r = a.do("POST", "/proxmox/test", in)
	e.expect(r, 200, "")
	if r.body["nodes"] != 3.0 || r.body["guests"] != 24.0 || r.body["version"] != "9.2.21" {
		t.Fatalf("test: %v", r.body)
	}
	if adopt := r.body["would_adopt"].([]any); len(adopt) != 1 || adopt[0] != "pve2" {
		t.Fatalf("would adopt %v", adopt)
	}
	if add := r.body["would_add"].([]any); len(add) != 26 { // 2 nodes and 24 guests
		t.Fatalf("would add %d: %v", len(add), add)
	}
	if hs := a.do("GET", "/hosts", nil).list; len(hs) != 1 {
		t.Fatalf("the test changed the hosts: %v", hs)
	}
	if cs := a.do("GET", "/proxmox/clusters", nil).list; len(cs) != 0 {
		t.Fatalf("the test saved the cluster: %v", cs)
	}

	// Saved; the secret never comes back.
	r = a.do("POST", "/proxmox/clusters", in)
	e.expect(r, 201, "")
	if r.body["has_secret"] != true || r.body["secret"] != nil || r.body["tls_fingerprint"] == "" {
		t.Fatalf("created: %v", r.body)
	}
	e.expect(a.do("POST", "/proxmox/clusters", in), 409, "name_taken")
	e.expect(a.do("POST", "/proxmox/clusters/lab/test", nil), 200, "")

	// A changed secret is contacted again before it is saved.
	e.expect(a.do("PATCH", "/proxmox/clusters/lab", map[string]any{"secret": "wrong"}, "If-Match", "1"), 422, "token_refused")
	e.expect(a.do("PATCH", "/proxmox/clusters/lab", map[string]any{"interval_s": 120}, "If-Match", "1"), 200, "")
	e.expect(a.do("PATCH", "/proxmox/clusters/lab", map[string]any{"name": "other"}, "If-Match", "2"), 400, "cluster_rename")

	// Removed: the adopted host would stay; the cluster goes.
	e.expect(a.do("DELETE", "/proxmox/clusters/lab", nil, "If-Match", "1"), 409, "version_conflict")
	e.expect(a.do("DELETE", "/proxmox/clusters/lab", nil, "If-Match", "2"), 204, "")
	e.expect(a.do("GET", "/proxmox/clusters/lab", nil), 404, "not_found")
}

func TestProxmoxRefusesATokenThatCanWrite(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	pve := labCluster(t, `{"data":{"/":{"Sys.Audit":1,"VM.Audit":1,"VM.PowerMgmt":1}}}`)
	in := map[string]any{"name": "lab", "url": pve.URL, "token_id": "epiak@pve!monitor", "secret": "s3cret",
		"tls_fingerprint": proxmox.Fingerprint(pve.Certificate().Raw)}
	e.expect(a.do("POST", "/proxmox/clusters", in), 422, "token_not_read_only")
	in["token_id"] = "no-realm"
	e.expect(a.do("POST", "/proxmox/clusters", in), 400, "invalid_token_id")
}
