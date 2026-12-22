// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/plugin/plugintest"
	"github.com/rbferreira/epiak/internal/pluginsign"
)

type noPluginReaders struct{}

func (noPluginReaders) Status(string) plugin.Status { return plugin.Status{Health: "unknown"} }

// upload sends a module as the body of POST /plugins, as the screen does.
func (c *client) upload(path string, body []byte) resp {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.ts.URL+Prefix+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/wasm")
	if c.csrf != "" {
		req.Header.Set(CSRFHeader, c.csrf)
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: string(raw)}
	out.body = map[string]any{}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func objectsOf(t *testing.T, r resp) []map[string]any {
	t.Helper()
	list, _ := r.body["objects"].([]any)
	out := make([]map[string]any, len(list))
	for i, o := range list {
		out[i] = o.(map[string]any)
	}
	return out
}

// Installing a plugin (spec 067): refusals with the reason, the notice of an unofficial plugin
// before anything runs, hosts to approve, the secret that never comes back, a test through
// discover, and everything audited.
func TestPlugins(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	behave := plugintest.Fixture(t, "behave")

	if r := a.do("GET", "/plugins", nil); r.status != 200 || len(r.body["plugins"].([]any)) != 0 {
		t.Fatalf("a new install has plugins: %v", r.body)
	}
	if r := e.client().do("GET", "/plugins", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}

	// Refused on upload, with the reason.
	r := a.upload("/plugins", []byte("not a module"))
	e.expect(r, 422, "plugin_not_a_plugin")
	r = a.upload("/plugins", plugintest.Fixture(t, "extism"))
	e.expect(r, 422, "plugin_extism")
	if reason := r.body["params"].(map[string]any)["reason"].(string); !strings.Contains(reason, "Extism") {
		t.Fatalf("reason %q", reason)
	}
	e.expect(a.upload("/plugins", plugintest.Fixture(t, "noabi")), 422, "plugin_no_abi")
	e.expect(a.upload("/plugins?name=Bad%20Name", behave), 400, "invalid_name")
	if r := a.do("GET", "/plugins", nil); len(r.body["plugins"].([]any)) != 0 {
		t.Fatal("a refused module was stored")
	}

	// Installed inactive, unofficial, with the notice.
	r = a.upload("/plugins", behave)
	e.expect(r, 201, "")
	if r.body["name"] != "behave" || r.body["official"] != false || r.body["disclaimer_required"] != true || r.body["active"] != false {
		t.Fatalf("installed: %v", r.body)
	}
	if creds := r.body["credentials"].([]any); len(creds) != 1 || creds[0] != "Token" {
		t.Fatalf("credentials: %v", r.body["credentials"])
	}
	if len(r.body["hosts"].([]any)) != 0 || len(r.body["settings"].([]any)) != 3 {
		t.Fatalf("what it asks for: %v", r.body)
	}
	e.expect(a.upload("/plugins", behave), 409, "name_taken")
	etag := func(r resp) string { return fmt.Sprint(int64(r.body["version_etag"].(float64))) }

	// Nothing runs before the notice is acknowledged.
	e.expect(a.do("POST", "/plugins/behave/test", nil), 422, "plugin_unofficial_unacknowledged")
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"active": true}, "If-Match", etag(r)), 422, "plugin_unofficial_unacknowledged")

	// A server the plugin will reach, a secret, the notice acknowledged.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("hello")) }))
	t.Cleanup(srv.Close)
	r = a.do("PATCH", "/plugins/behave", map[string]any{
		"settings":               map[string]any{"mode": "http", "url": srv.URL, "token": "s3cret-token"},
		"acknowledge_unofficial": true,
	}, "If-Match", etag(r))
	e.expect(r, 200, "")
	hosts := r.body["hosts"].([]any)
	canonical := plugin.CanonicalHost(srv.URL)
	if len(hosts) != 1 || hosts[0].(map[string]any)["host"] != canonical || hosts[0].(map[string]any)["approved"] != false {
		t.Fatalf("hosts: %v", hosts)
	}
	for _, p := range []string{"/plugins", "/plugins/behave"} {
		if raw := a.do("GET", p, nil).raw; strings.Contains(raw, "s3cret-token") {
			t.Fatalf("%s returned the secret", p)
		}
	}
	tok := r.body["settings"].([]any)[2].(map[string]any)
	if tok["key"] != "token" || tok["has_value"] != true || tok["value"] != nil {
		t.Fatalf("the secret setting: %v", tok)
	}
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"settings": map[string]any{"nope": "x"}}, "If-Match", etag(r)), 400, "plugin_unknown_setting")
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"settings": map[string]any{"url": "ftp://x"}}, "If-Match", etag(r)), 400, "plugin_invalid_url")
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"memory_mib": 4}, "If-Match", etag(r)), 400, "out_of_range")
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"memory_mib": 128}, "If-Match", "999"), 409, "version_conflict")

	// The host is not approved yet: the plugin is refused it, and cannot be activated.
	res := a.do("POST", "/plugins/behave/test", nil)
	e.expect(res, 200, "")
	if res.body["ok"] != false || res.body["used_discover"] != true || res.body["error"].(map[string]any)["code"] != "host_not_approved" {
		t.Fatalf("test before approving: %v", res.body)
	}
	e.expect(a.do("PATCH", "/plugins/behave", map[string]any{"active": true}, "If-Match", etag(r)), 422, "plugin_hosts_not_approved")

	// Approved: the test runs discover, as the plugin has no `test`, and shows the objects.
	r = a.do("PATCH", "/plugins/behave", map[string]any{"approved_hosts": []string{canonical}}, "If-Match", etag(r))
	e.expect(r, 200, "")
	res = a.do("POST", "/plugins/behave/test", nil)
	e.expect(res, 200, "")
	objs := objectsOf(t, res)
	if res.body["ok"] != true || res.body["used_discover"] != true || len(objs) != 1 || objs[0]["name"] != "status-200" {
		t.Fatalf("test: %v", res.body)
	}

	// Activated, limits changed, then deactivated.
	r = a.do("PATCH", "/plugins/behave", map[string]any{"active": true, "memory_mib": 96, "interval_s": 120}, "If-Match", etag(r))
	e.expect(r, 200, "")
	if lim := r.body["limits"].(map[string]any); r.body["active"] != true || lim["memory_mib"] != 96.0 || lim["interval_s"] != 120.0 || lim["timeout_s"] != 30.0 {
		t.Fatalf("activated: %v", r.body)
	}
	r = a.do("PATCH", "/plugins/behave", map[string]any{"active": false}, "If-Match", etag(r))
	e.expect(r, 200, "")

	for _, action := range []string{"plugin.install", "plugin.acknowledge", "plugin.approve_hosts", "plugin.activate", "plugin.deactivate", "plugin.update", "plugin.test"} {
		if got := a.do("GET", "/audit?action="+action, nil); len(got.list) == 0 {
			t.Errorf("%s was not audited", action)
		}
	}
	if raw := a.do("GET", "/audit?limit=1000", nil).raw; strings.Contains(raw, "s3cret-token") {
		t.Fatal("the audit log holds the secret")
	}

	// Removed with its module.
	files, _ := filepath.Glob(filepath.Join(e.api.Plugins.Dir(), "behave.wasm*"))
	if len(files) == 0 {
		t.Fatal("the module is not in the plugins folder")
	}
	e.expect(a.do("DELETE", "/plugins/behave", nil, "If-Match", etag(r)), 204, "")
	e.expect(a.do("GET", "/plugins/behave", nil), 404, "not_found")
	if files, _ = filepath.Glob(filepath.Join(e.api.Plugins.Dir(), "behave.wasm*")); len(files) != 0 {
		t.Fatalf("the module stayed: %v", files)
	}
}

// ADR-0017: anything unsigned, or signed by another key, is unofficial, and says so.
func TestPluginsSignedByAnotherKeyAreUnofficial(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	behave := plugintest.Fixture(t, "behave")
	_, priv, _ := ed25519.GenerateKey(rand.Reader) // a throwaway key, not the project's
	sig := strings.TrimSpace(string(pluginsign.Sign(priv, behave)))
	r := a.upload("/plugins?name=signed&signature="+url.QueryEscape(sig), behave)
	e.expect(r, 201, "")
	if r.body["official"] != false || r.body["disclaimer_required"] != true {
		t.Fatalf("a plugin signed by another key: %v", r.body)
	}
	e.expect(a.upload("/plugins?name=garbled&signature=nope", behave), 400, "plugin_invalid_value")
}

// A module placed in <data-dir>/plugins/ is found, inspected and stored inactive; one that is not a
// plugin is listed with the reason; a replaced module is deactivated.
func TestPluginsFolder(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	dir := e.api.Plugins.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	behave := plugintest.Fixture(t, "behave")
	if err := os.WriteFile(filepath.Join(dir, "found.wasm"), behave, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "junk.wasm"), []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := a.do("GET", "/plugins", nil)
	e.expect(r, 200, "")
	ps := r.body["plugins"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["name"] != "found" || ps[0].(map[string]any)["source"] != "folder" || ps[0].(map[string]any)["active"] != false {
		t.Fatalf("plugins: %v", ps)
	}
	ref := r.body["refused"].([]any)
	if len(ref) != 1 || ref[0].(map[string]any)["file"] != "junk.wasm" || ref[0].(map[string]any)["code"] != "plugin_not_a_plugin" {
		t.Fatalf("refused: %v", ref)
	}
	if got := a.do("GET", "/audit?action=plugin.install", nil); len(got.list) != 1 {
		t.Fatalf("the install from the folder was not audited once: %v", got.list)
	}
	// Rescanning changes nothing.
	r = a.do("POST", "/plugins/rescan", nil)
	e.expect(r, 200, "")
	if len(r.body["installed"].([]any)) != 0 {
		t.Fatalf("rescan: %v", r.body)
	}
}

func TestPluginsAreAdminOnly(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := adminClient(e)
	e.expect(admin.do("POST", "/users", map[string]any{"username": "viewer", "password": newPassword, "role": "viewer"}), 201, "")
	v := e.client()
	e.expect(v.login("viewer", newPassword), 200, "")
	for _, c := range [][2]string{{"GET", "/plugins"}, {"POST", "/plugins/rescan"}, {"GET", "/plugins/x"}} {
		if r := v.do(c[0], c[1], nil); r.status != 403 {
			t.Errorf("%s %s: %d %v", c[0], c[1], r.status, r.body)
		}
	}
}

// A test that found nothing (an agent plugin always) answers an empty list of objects, not none:
// the screen counts them (#413). A long list is cut and its length kept.
func TestATestAnswerAlwaysHasItsObjects(t *testing.T) {
	raw, _ := json.Marshal(testAnswer(plugin.TestResult{OK: true, UsedDiscover: true}))
	if !strings.Contains(string(raw), `"objects":[]`) || !strings.Contains(string(raw), `"objects_total":0`) {
		t.Fatalf("an empty test answered %s", raw)
	}
	many := make([]plugin.Object, maxTestObjects+5)
	many[0].Metrics = "up 1\n"
	got := testAnswer(plugin.TestResult{OK: true, Objects: many})
	if got.Objects[0].Metrics != "" || many[0].Metrics == "" {
		t.Errorf("a test answer carries metrics, or took them from the result: %q %q", got.Objects[0].Metrics, many[0].Metrics)
	}
	if len(got.Objects) != maxTestObjects || got.ObjectsTotal != maxTestObjects+5 {
		t.Fatalf("a long test answered %d objects of %d", len(got.Objects), got.ObjectsTotal)
	}
	var back map[string]any
	raw, _ = json.Marshal(got)
	_ = json.Unmarshal(raw, &back)
	if n := len(back["objects"].([]any)); n != maxTestObjects {
		t.Fatalf("the JSON carries %d objects", n)
	}
}
