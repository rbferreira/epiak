// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package e2e holds tests that run several packages together, through the public APIs only.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/api"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/configio"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/promapi"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/tlscert"
	"github.com/rbferreira/epiak/locales"
)

const adminPassword = "e2e-admin-password"

const backupPassword = "e2e-backup-password"

type stack struct {
	t        *testing.T
	ts       *httptest.Server
	clock    *clock.Fake
	browser  *http.Client
	csrf     string
	token    string
	dir      string
	restarts atomic.Int32
	agent    *api.AgentTools
	oneTime  string // the first administrator's one-time password, at a first start (spec 082)
}

// newStack wires the server as cmd/epiak does, with a fake clock, and logs in as admin.
func newStack(t *testing.T) *stack {
	t.Helper()
	s := startStack(t, adminPassword)
	r := s.call("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": adminPassword})
	s.csrf, _ = r["csrf_token"].(string)
	r = s.call("POST", "/api/v1/tokens", map[string]string{"name": "grafana", "scope": "read"})
	s.token, _ = r["value_once"].(string)
	return s
}

// startStack starts the server without logging in. An empty admin password means a first start:
// the administrator has the one-time password s.oneTime.
func startStack(t *testing.T, adminPassword string) *stack {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	clk := clock.NewFake(time.Now().UTC().Truncate(time.Minute))
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	authn := auth.New(d, clk, sealer)
	first, err := authn.Bootstrap(ctx, adminPassword)
	if err != nil {
		t.Fatal(err)
	}
	// A scripted install, as with EPIAK_TWO_FACTOR=off: these stories sign in by script (spec 089).
	if err := authn.SetTwoFactorPolicy(ctx, auth.PolicyOff); err != nil {
		t.Fatal(err)
	}
	sets := settings.New(d, clk, sealer, filepath.Join(dir, "backups"))
	if err := sets.EnsureBackupPassword(ctx, ""); err != nil {
		t.Fatal(err)
	}
	certs, err := tlscert.Open(filepath.Join(dir, "tls"), []string{"localhost"}, clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	series, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Log: log, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = series.Close() })
	tstore := targets.New(d, clk, sealer)
	coll := collect.New(series, tstore, clk, log, func(context.Context) int { return 10000 })
	if err := coll.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(coll.Stop)
	engine := query.New(series.Queryable(), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(log, cat)
	backups := &backup.Service{DataDir: dir, DB: d, Metrics: series, Settings: sets, Clock: clk, Log: log}
	t.Cleanup(backups.Wait)
	s := &stack{t: t, clock: clk, dir: dir, oneTime: first.OneTimePassword}
	rest := &api.API{Server: srv, Auth: authn, Audit: audit.New(d, clk), Settings: sets, Certs: certs,
		Targets: tstore, Collect: coll, Backups: backups, Clock: clk, Log: log,
		Config:  &configio.Service{DB: d, Targets: tstore, Settings: sets},
		Restart: func() { s.restarts.Add(1) },
		Health:  api.Health{Started: clk.Now(), PreviousStopClean: true, Storage: series.Overview}}
	rest.Register()
	s.agent = api.NewAgentTools(rest, cat)
	(&promapi.API{Engine: engine, Authenticate: rest.Authenticate, Metadata: coll.Metadata, Clock: clk, Log: log}).Register(srv.Handle)
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)

	jar, _ := cookiejar.New(nil)
	s.ts, s.browser = ts, &http.Client{Transport: ts.Client().Transport, Jar: jar}
	return s
}

// call does a REST request as the logged-in admin and decodes a JSON object.
func (s *stack) call(method, path string, body any, headers ...string) map[string]any {
	s.t.Helper()
	status, out := s.raw(s.browser, method, path, body, append([]string{"X-Epiak-CSRF", s.csrf}, headers...)...)
	if status >= 300 {
		s.t.Fatalf("%s %s: %d %v", method, path, status, out)
	}
	return out
}

func (s *stack) raw(c *http.Client, method, path string, body any, headers ...string) (int, map[string]any) {
	s.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, s.ts.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// prom queries the Prometheus API with the read token, as Grafana would.
func (s *stack) prom(path string, params url.Values) (int, map[string]any) {
	s.t.Helper()
	return s.raw(s.ts.Client(), "GET", "/prometheus/api/v1/"+path+"?"+params.Encode(), nil, "Authorization", "Bearer "+s.token)
}

// collectOnce moves the fake clock one interval, then waits for the target to be collected.
func (s *stack) collectOnce(name string, wantHealth string) {
	s.t.Helper()
	before := s.status(name)["last_scrape_at"]
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.clock.Advance(10 * time.Second)
		time.Sleep(20 * time.Millisecond)
		st := s.status(name)
		if st["last_scrape_at"] != before && st["health"] == wantHealth {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("no collection of %s with health %s: %v", name, wantHealth, st)
		}
	}
}

func (s *stack) status(name string) map[string]any {
	st, _ := s.call("GET", "/api/v1/targets/"+name, nil)["status"].(map[string]any)
	return st
}

// TestStory2 walks the acceptance scenarios of User Story 2 (spec 001).
func TestStory2(t *testing.T) {
	var mu sync.Mutex
	up := true
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !up {
			http.Error(w, "exporter down", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "# TYPE node_load1 gauge\nnode_load1 0.25\n"+
			"node_systemd_unit_state{name=\"a\"} 1\nnode_systemd_unit_state{name=\"b\"} 0\n")
	}))
	defer exporter.Close()
	s := newStack(t)

	// Scenario 1, 5: a target with a drop list is collected; dropped series are not stored.
	s.call("POST", "/api/v1/targets", map[string]any{"name": "node-a", "url": exporter.URL + "/metrics", "interval_s": 10,
		"filter": map[string]any{"mode": "drop", "patterns": []string{"node_systemd_*"}}})
	s.collectOnce("node-a", "up")
	s.collectOnce("node-a", "up")
	st := s.status("node-a")
	if st["series_offered"] != float64(3) || st["series_kept"] != float64(1) {
		t.Errorf("status: %v", st)
	}
	at := strconv.FormatInt(s.clock.Now().Unix(), 10)
	code, r := s.prom("query", url.Values{"query": {"node_load1"}, "time": {at}})
	data, _ := r["data"].(map[string]any)
	result, _ := data["result"].([]any)
	if code != 200 || len(result) != 1 {
		t.Fatalf("query node_load1: %d %v", code, r)
	}
	sample := result[0].(map[string]any)
	if sample["value"].([]any)[1] != "0.25" || sample["metric"].(map[string]any)["job"] != "node-a" {
		t.Errorf("sample: %v", sample)
	}
	if _, ok := r["epiak"].(map[string]any)["resolutions"]; !ok {
		t.Errorf("no resolutions in the response: %v", r)
	}
	_, r = s.prom("query", url.Values{"query": {`count({__name__=~"node_systemd.*"})`}, "time": {at}})
	if res := r["data"].(map[string]any)["result"].([]any); len(res) != 0 {
		t.Errorf("dropped series are queryable: %v", res)
	}

	// Scenario 2: an unreachable target shows down with the reason, and recovers by itself.
	mu.Lock()
	up = false
	mu.Unlock()
	s.collectOnce("node-a", "down")
	if e, _ := s.status("node-a")["last_error"].(string); !strings.Contains(e, "503") {
		t.Errorf("last_error: %q", e)
	}
	mu.Lock()
	up = true
	mu.Unlock()
	s.collectOnce("node-a", "up")

	// Scenario 3, partly: what Grafana calls, with a read token.
	for _, path := range []string{"status/buildinfo", "labels", "label/job/values", "metadata"} {
		if code, r := s.prom(path, url.Values{}); code != 200 || r["status"] != "success" {
			t.Errorf("%s: %d %v", path, code, r)
		}
	}
	if code, r := s.prom("label/job/values", url.Values{}); code == 200 {
		vals, _ := r["data"].([]any)
		if len(vals) == 0 || vals[0] != "node-a" {
			t.Errorf("job values: %v", vals)
		}
	}
	code, r = s.prom("rules", url.Values{})
	if code != 404 || r["errorType"] != "not_supported" {
		t.Errorf("unsupported endpoint: %d %v", code, r)
	}
	code, _ = s.raw(s.ts.Client(), "GET", "/prometheus/api/v1/query?query=up", nil)
	if code != 401 {
		t.Errorf("query without a token: %d", code)
	}

	// Scenario 4: bad PromQL is a clear error.
	code, r = s.prom("query", url.Values{"query": {"sum("}})
	if code != 400 || r["errorType"] != "bad_data" {
		t.Errorf("bad query: %d %v", code, r)
	}

	// The status endpoint describes the storage (FR-019).
	st2 := s.call("GET", "/api/v1/status", nil)
	storage, _ := st2["storage"].(map[string]any)
	if levels, _ := storage["levels"].([]any); len(levels) != 9 || storage["raw_oldest"] == nil || storage["disk_bytes"].(float64) <= 0 {
		t.Errorf("status storage: %v", storage)
	}

	// Removing the target stops its collection.
	tg := s.call("GET", "/api/v1/targets/node-a", nil)
	ver := int(tg["version"].(float64))
	status, _ := s.raw(s.browser, "DELETE", "/api/v1/targets/node-a", nil, "X-Epiak-CSRF", s.csrf, "If-Match", itoa(ver))
	if status != 204 {
		t.Fatalf("delete: %d", status)
	}
	list, _ := s.raw(s.browser, "GET", "/api/v1/targets", nil)
	if list != 200 {
		t.Errorf("list: %d", list)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }
