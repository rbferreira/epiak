// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
	"github.com/rbferreira/epiak/pluginkit/harness"
)

const planted = "planted-secret-0123456789"

// fake is a small Coolify: three servers and the resources on them, with the fields a read token
// still sees, some of them secrets. It records every request, and the test fails on one that is not
// a GET.
type fake struct {
	mu       sync.Mutex
	requests []string
	status   map[string]string // by resource name
	refuse   bool
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if f.refuse || r.Header.Get("Authorization") != "Bearer 1|t" {
		http.Error(w, `{"message":"Unauthenticated."}`, http.StatusUnauthorized)
		return
	}
	srv := func(uuid, name, ip string, reachable any) map[string]any {
		return map[string]any{"uuid": uuid, "name": name, "ip": ip, "is_coolify_host": uuid == "srv-local",
			"validation_logs": planted,
			"settings":        map[string]any{"is_reachable": reachable, "is_usable": true, "force_disabled": false}}
	}
	servers := map[string]map[string]any{
		"srv-local": srv("srv-local", "local", "host.docker.internal", true),
		"srv-b":     srv("srv-b", "node-b", "192.0.2.12", false),
		"srv-c":     srv("srv-c", "node-c", "192.0.2.13", float64(1)),
	}
	st := func(name, def string) string {
		if s, ok := f.status[name]; ok {
			return s
		}
		return def
	}
	switch r.URL.Path {
	case "/api/v1/version":
		_, _ = w.Write([]byte("4.7.5"))
	case "/api/v1/servers":
		_ = json.NewEncoder(w).Encode([]any{servers["srv-local"], servers["srv-b"], servers["srv-c"], "not an object"})
	case "/api/v1/resources":
		_ = json.NewEncoder(w).Encode([]any{
			map[string]any{"uuid": "app-web", "name": "web", "type": "application", "status": st("web", "running:healthy"),
				"destination": map[string]any{"server": servers["srv-b"]}, "git_https_password": planted},
			map[string]any{"uuid": "app-old", "name": "old", "type": "application", "status": st("old", "exited"),
				"destination": map[string]any{"server": servers["srv-c"]}},
			map[string]any{"uuid": "svc-mail", "name": "mail", "type": "service", "status": st("mail", "running:unknown"),
				"server": servers["srv-local"], "docker_compose_raw": "TOKEN: " + planted},
			map[string]any{"uuid": "db-pg", "name": "pg", "type": "standalone-postgresql", "status": st("pg", "degraded:unhealthy (excluded)"),
				"destination": map[string]any{"server": servers["srv-b"]}, "postgres_password": planted},
			map[string]any{"uuid": "k8s", "name": "future", "type": "kubernetes-cluster", "status": "running:healthy"},
			map[string]any{"name": "no id", "type": "application"},
			map[string]any{"uuid": "app-lost", "name": "lost", "type": "application", "status": "", "destination": []any{}},
		})
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) nonGET() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if !strings.HasPrefix(r, "GET ") {
			out = append(out, r)
		}
	}
	return out
}

func newFake(t *testing.T) (*fake, *client, *httptest.Server) {
	t.Helper()
	f := &fake{status: map[string]string{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := newClient(pluginkit.Settings{"url": srv.URL, "token": "1|t"})
	if err != nil {
		t.Fatal(err)
	}
	return f, c, srv
}

func byID(objs []pluginkit.Object) map[string]pluginkit.Object {
	m := map[string]pluginkit.Object{}
	for _, o := range objs {
		m[o.ID] = o
	}
	return m
}

func TestDiscover(t *testing.T) {
	f, c, _ := newFake(t)
	objs, err := c.discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 8 { // three servers, five resources; the kubernetes entry and the one with no id are skipped
		t.Fatalf("%d objects: %+v", len(objs), objs)
	}
	o := byID(objs)
	for id, want := range map[string]struct{ kind, state, parent, addr string }{
		"server/srv-local":     {"node", "up", "", ""}, // Coolify's own host has no usable address
		"server/srv-b":         {"node", "down", "", "192.0.2.12"},
		"server/srv-c":         {"node", "up", "", "192.0.2.13"},
		"application/app-web":  {"application", "up", "server/srv-b", ""},
		"application/app-old":  {"application", "down", "server/srv-c", ""},
		"service/svc-mail":     {"service", "up", "server/srv-local", ""},
		"database/db-pg":       {"service", "down", "server/srv-b", ""},
		"application/app-lost": {"application", "unknown", "", ""},
	} {
		g, ok := o[id]
		var addr string
		if len(g.Addresses) > 0 {
			addr = g.Addresses[0]
		}
		if !ok || g.Kind != want.kind || g.State != want.state || g.Parent != want.parent || addr != want.addr {
			t.Errorf("%s: %+v, want %+v", id, g, want)
		}
	}
	if g := o["database/db-pg"]; g.Labels["engine"] != "postgresql" || g.Labels["kind"] != "database" {
		t.Errorf("database labels: %+v", g.Labels)
	}
	if n := f.nonGET(); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
	// What Coolify marks as secret is never kept.
	all, _ := json.Marshal(objs)
	if strings.Contains(string(all), planted) {
		t.Fatalf("a planted secret reached the objects: %s", all)
	}
}

func TestStatuses(t *testing.T) {
	for status, want := range map[string]string{
		"running:healthy": "up", "running:unknown": "up", "running": "up",
		"exited": "down", "exited:unhealthy": "down", "degraded:unhealthy": "down", "running:unhealthy": "down",
		"restarting": "down", "starting": "down", "": "unknown",
	} {
		st, health := parseStatus(status)
		if got := (resource{status: status, st: st, health: health}).state(); got != want {
			t.Errorf("%q: %s, want %s", status, got, want)
		}
	}
}

// A body cut short is not a shorter list: the servers after the cut would be taken as gone.
func TestEachRefusesATruncatedList(t *testing.T) {
	for _, body := range []string{`[{"uuid":"a"},{"uuid":"b"}`, `[{"uuid":"a"},{"uu`, `[{"uuid":"a"},`, `[`} {
		n := 0
		_, err := each([]byte(body), "/api/v1/servers", func(apiServer) { n++ })
		if err == nil || err.(*pluginkit.Error).Code != "bad_json" {
			t.Errorf("%q: %d entries, error %v", body, n, err)
		}
	}
	if skipped, err := each([]byte(`[{"uuid":"a"},"x",{"uuid":"b"}]`), "p", func(apiServer) {}); err != nil || skipped != 1 {
		t.Errorf("a whole list with one entry of another type: skipped %d, %v", skipped, err)
	}
}

func TestRefusedAndFailures(t *testing.T) {
	f, c, _ := newFake(t)
	f.mu.Lock()
	f.refuse = true
	f.mu.Unlock()
	for name, fn := range map[string]func() error{
		"discover": func() error { _, err := c.discover(); return err },
		"check":    func() error { _, err := c.check(); return err },
	} {
		if err := fn(); err == nil || err.(*pluginkit.Error).Code != "token_refused" {
			t.Errorf("%s with a refused token: %v", name, err)
		}
	}
	for _, bad := range []pluginkit.Settings{{"url": "ftp://x", "token": "t"}, {"url": "http://192.0.2.1:8000"}} {
		if _, err := newClient(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

// TestContract builds the module and runs it the way Epiak does.
func TestContract(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the Go toolchain is not available")
	}
	out := filepath.Join(t.TempDir(), "coolify.wasm")
	cmd := exec.Command(goBin, "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the module: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f, _, srv := newFake(t)
	r := harness.Check(t, wasm, harness.Options{Settings: map[string]any{"url": srv.URL, "token": "1|t"}})
	if len(r.Objects) != 8 || !r.TestRan {
		t.Fatalf("%d objects, test ran: %v", len(r.Objects), r.TestRan)
	}
	if n := f.nonGET(); len(n) != 0 {
		t.Fatalf("requests that are not GET: %v", n)
	}
	if strings.Contains(fmt.Sprint(r), planted) {
		t.Fatalf("a planted secret reached the report: %s", r)
	}
}
