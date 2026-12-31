// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentdist"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/investigate"
	"github.com/rbferreira/epiak/internal/kfault"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/panels"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/remotewrite"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/statuspages"
	tsstore "github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/thresholds"
	"github.com/rbferreira/epiak/internal/tlscert"
	"github.com/rbferreira/epiak/internal/trafficdeps"
	"github.com/rbferreira/epiak/internal/views"
	"github.com/rbferreira/epiak/internal/watch"
	"github.com/rbferreira/epiak/locales"
)

const newPassword = "a-much-better-password"

// seriesStore is an empty time-series storage for the API tests.
func seriesStore(t testing.TB, clk *clock.Fake) *tsstore.Store {
	t.Helper()
	dir := t.TempDir()
	s, err := tsstore.Open(tsstore.Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// noStatuses stands in for the check scheduler: no check has run.
type noStatuses struct{}

type noReaders struct{}

func (noReaders) Status(string) proxmox.Status { return proxmox.Status{Health: "unknown"} }

func (noStatuses) Status(int64) checks.Status { return checks.Status{State: "unknown"} }

func (noStatuses) Landings() map[int64]string { return nil }

type env struct {
	t     testing.TB
	api   *API
	ts    *httptest.Server
	clock *clock.Fake
	audit *audit.Log
	ai    *aitest.Provider // spec 010's fake provider, at aiURL
	aiURL string
	// Spec 036: the samples behind the query layer, and the names renamed hosts had.
	series *tsstore.Store
	// oneTime is the first administrator's one-time password when newEnv had no password (spec 082).
	oneTime string
	// agent is the fake agent plugin behind the conversations (spec 109), off by default.
	agent *testAgent
}

// openDB opens the database of a test environment; a test swaps it to count queries (spec 073).
var openDB = func(ctx context.Context, path string) (*db.DB, error) { return db.Open(ctx, path) }

// newEnv starts the API over TLS with a fresh database. adminPassword "" means the first start:
// admin with the one-time password e.oneTime and a forced change.
func newEnv(t testing.TB, adminPassword string) *env {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	d, err := openDB(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Now().UTC().Truncate(time.Second))
	authn := auth.New(d, clk, sealer)
	first, err := authn.Bootstrap(ctx, adminPassword)
	if err != nil {
		t.Fatal(err)
	}
	// The tests sign in by script, as an install with EPIAK_TWO_FACTOR=off does; the two-factor
	// tests set the policy themselves (spec 089).
	if err := authn.SetTwoFactorPolicy(ctx, auth.PolicyOff); err != nil {
		t.Fatal(err)
	}
	store := settings.New(d, clk, sealer, filepath.Join(dir, "backups"))
	if err := store.EnsureBackupPassword(ctx, ""); err != nil {
		t.Fatal(err)
	}
	certs, err := tlscert.Open(filepath.Join(dir, "tls"), []string{"localhost"}, clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := server.New(log, cat)
	a := &API{Server: srv, Auth: authn, Audit: audit.New(d, clk), Settings: store, Certs: certs, Clock: clk, Log: log}
	// Spec 002 parts, with the engine fed by the inventory as cmd/epiak does.
	inv := inventory.New(d, clk, sealer)
	win := inventory.NewWindows(inv, func() *time.Location { return time.UTC })
	if err := win.Load(ctx); err != nil {
		t.Fatal(err)
	}
	chans := notify.NewStore(d, clk, sealer)
	rend := &notify.Renderer{Catalog: cat, Version: "test", Location: func() *time.Location { return time.UTC },
		BaseURL: func() string { return "" }}
	svc := &notify.Service{Store: chans, DB: d, Clock: clk, Log: log, Renderer: rend}
	eng := incident.New(d, clk, log, svc, win)
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	a.DB, a.Inventory, a.Windows, a.Checks, a.Engine = d, inv, win, noStatuses{}, eng
	a.Channels, a.Notify, a.Renderer = chans, svc, rend
	a.Thresholds = thresholds.NewStore(d, clk)
	a.Containers = &containers.Store{DB: d, Clock: clk} // spec 081
	pkgs, err := packages.Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	a.Packages = pkgs
	a.Proxmox, a.ProxmoxReaders = proxmox.NewStore(d, clk, sealer), noReaders{}
	a.Coolify, a.CoolifyReaders = coolify.NewStore(d, clk, sealer), noCoolifyReaders{}
	a.Plugins, a.PluginReaders = plugin.NewStore(d, clk, sealer, filepath.Join(dir, "plugins"), log), noPluginReaders{}
	ts := seriesStore(t, clk)
	a.RemoteWrite = &remotewrite.Receiver{Writer: ts, Clock: clk}
	aliases := &hostalias.Map{}
	a.Aliases = aliases
	a.Query = query.New(query.WithAliases(ts.Queryable(), aliases), func(context.Context) (query.Limits, error) {
		return query.Limits{Timeout: 10 * time.Second, MaxSamples: 1_000_000, Concurrency: 2}, nil
	}, log)
	a.Changed = func(ctx context.Context) {
		nodes, err := inv.Nodes(ctx)
		if err != nil {
			t.Error(err)
		}
		if err := eng.Reload(ctx, nodes, incident.DefaultSettings); err != nil {
			t.Error(err)
		}
	}
	// Spec 003 parts.
	ca, err := agentca.Open(ctx, d, sealer, clk)
	if err != nil {
		t.Fatal(err)
	}
	a.Agents = agentsrv.New(agentsrv.Config{DB: d, CA: ca, Audit: a.Audit, Clock: clk, Log: log, Version: "0.3.0"})
	a.Traffic = &trafficdeps.Service{DB: d, Inventory: inv, Clock: clk}
	a.Ports = &portwatch.Store{DB: d, Clock: clk, Log: log, Events: a.Agents} // spec 087, part 2
	a.Services = &hostservices.Store{DB: d, Clock: clk}                       // spec 118
	a.AgentDist = agentdist.New(filepath.Join(dir, "agents"), log)
	// Spec 004 parts.
	a.Panels = panels.New(d, clk)
	a.StatusPages = statuspages.New(d, clk)
	a.StatusLimit = &statuspages.Limiter{Clock: clk}
	a.StatusBuilder = &statuspages.Builder{DB: d, Clock: clk, Inventory: inv, States: eng, Series: a.Query.(*query.Engine)}
	a.Charts = charts.New(d, clk, a.Query.(*query.Engine).Validate)
	a.Views = views.New(d, clk) // spec 047
	// Spec 009 parts.
	a.Knowledge = &knowledge.Store{DB: d, Clock: clk}
	a.Retriever = &knowledge.Retriever{Store: a.Knowledge, Graph: eng.Graph,
		Labels: func(ctx context.Context, host string) (map[string]string, error) {
			h, err := inv.GetHost(ctx, host)
			return h.Labels, err
		}}
	a.Bundles = &knowledge.Builder{Retriever: a.Retriever, Catalog: cat, Reason: rend.Reason,
		States: func() map[string]incident.ObjectState { return eng.Objects(clk.Now()) }}
	// Spec 010 parts.
	a.Causes = &cause.Store{DB: d, Clock: clk}
	a.CauseWords = cause.Words{Catalog: cat, Reason: rend.Reason, Name: rend.Name}
	fake := aitest.New()
	fakeSrv := aitest.Start(fake)
	t.Cleanup(fakeSrv.Close)
	a.AI = &ai.Store{DB: d, Clock: clk, Sealer: sealer, Location: a.Windows.Location}
	a.Offsite = &offsite.Store{DB: d, Clock: clk, Sealer: sealer}
	a.Discovery = &discovery.Manager{Store: &discovery.Store{DB: d, Clock: clk}, Scanner: &discovery.Scanner{Net: &fakeDiscoveryNet{}, Clock: clk}, Clock: clk, Log: log,
		Audit: func(ctx context.Context, action, object string, detail map[string]any) {
			_ = a.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "discovery", Action: action, Object: object, Detail: detail})
		}}
	a.AIRunner = &ai.Runner{Store: a.AI, Client: &ai.Client{Clock: clock.Real(), Wait: func() <-chan time.Time { return time.After(0) }},
		DB: d, Clock: clk, Log: log, Audit: a.Audit, Language: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, d) }}
	a.Assist = &ai.Assist{Runner: a.AIRunner, Store: a.AI, Bundles: a.Bundles, Knowledge: a.Knowledge, Causes: a.Causes, DB: d,
		Catalog: cat, Clock: clk, Log: log, Audit: a.Audit, Graph: eng.Graph, PromQL: a.Query.(*query.Engine),
		Threshold: func(context.Context) (time.Duration, error) { return 5 * time.Minute, nil }}
	// Spec 090: the watch of a fix, and the model's proposals kept for it.
	a.Watch = &watch.Service{DB: d, Clock: clk, Log: log, Query: a.Query.(*query.Engine), Threshold: a.Thresholds.Get, Checks: inv.Enabled,
		Graph: eng.Graph, Catalog: cat, Name: rend.Name, Watched: rend.Watched, Audit: a.Audit,
		Language: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, d) }}
	// Spec 121: kernel faults accepted as known; the evaluator's part is played by the test.
	faults := &kfault.Finder{DB: d}
	rend.KernelFault = func(host, flag string, opened, until time.Time) kfault.Found {
		f, _ := faults.Find(context.Background(), host, flag, opened, until)
		return f
	}
	a.KernelFaults = &testKernelFaults{finder: faults, clock: clk, eng: eng}
	// Spec 104: accesses to hosts and the AI's sessions there.
	a.HostAccess = &hostaccess.Store{DB: d, Clock: clk, Sealer: sealer}
	a.Investigations = &investigate.Service{DB: d, Clock: clk, Log: log, Audit: a.Audit, Access: a.HostAccess,
		Thinker: &investigate.ModelThinker{Runner: a.AIRunner}, HostOf: eng.HostOf}
	ta := wireAgent(a, cat) // spec 109: an agent plugin that is off until a test turns it on
	a.Assist.Proposed = func(ctx context.Context, id int64, w ai.WatchIdea, model string) {
		_ = a.Watch.Propose(ctx, id, w.Condition, w.Fact, w.Value, w.Minutes, w.Times, model)
	}
	a.HealthReports = &healthreport.Service{Store: &healthreport.Store{DB: d, Clock: clk}, Clock: clk, Log: log, Notify: svc,
		Builder: &healthreport.Builder{DB: d, Query: a.Query, Log: log}, Writer: &healthreport.Writer{Catalog: cat, BaseURL: rend.BaseURL}}
	runCtx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go a.AIRunner.Run(runCtx)
	a.Register()
	srvTS := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(srvTS.Close)
	return &env{t: t, api: a, ts: srvTS, clock: clk, audit: a.Audit, ai: fake, aiURL: fakeSrv.URL, series: ts, oneTime: first.OneTimePassword, agent: ta}
}

// client is a browser-like client: it keeps cookies and sends the CSRF header after login.
type client struct {
	e     *env
	http  *http.Client
	csrf  string
	token string // when set, sent as a bearer token instead of using cookies
	lang  string
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	// ts.Client() returns one shared client; each browser needs its own cookie jar.
	return &client{e: e, http: &http.Client{Transport: e.ts.Client().Transport, Jar: jar}}
}

type resp struct {
	status int
	header http.Header
	body   map[string]any
	list   []any
	raw    string
}

func (c *client) do(method, path string, body any, headers ...string) resp {
	c.e.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.ts.URL+Prefix+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	} else if c.csrf != "" {
		req.Header.Set(CSRFHeader, c.csrf)
	}
	if c.lang != "" {
		req.Header.Set("Accept-Language", c.lang)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := resp{status: res.StatusCode, header: res.Header, raw: string(raw)}
	if len(raw) > 0 && raw[0] == '[' {
		_ = json.Unmarshal(raw, &out.list)
	} else if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out.body)
	}
	if path == "/auth/password" && out.status == http.StatusOK { // a new session, a new CSRF token (spec 082)
		c.csrf, _ = out.body["csrf_token"].(string)
	}
	return out
}

func (c *client) login(user, pw string) resp {
	r := c.do("POST", "/auth/login", map[string]string{"username": user, "password": pw})
	if r.status == http.StatusOK {
		c.csrf, _ = r.body["csrf_token"].(string)
	}
	return r
}

func (e *env) expect(r resp, status int, code string) {
	e.t.Helper()
	if r.status != status || (code != "" && r.body["code"] != code) {
		e.t.Fatalf("got %d %v, want %d %s", r.status, r.body, status, code)
	}
}

// TestStory1 walks the acceptance scenarios of User Story 1 (spec 001).
func TestStory1(t *testing.T) {
	e := newEnv(t, "")
	anon := e.client()

	// Scenario 1 and 5: nothing without credentials.
	e.expect(anon.do("GET", "/settings", nil), 401, "unauthenticated")
	e.expect(anon.do("GET", "/users", nil), 401, "unauthenticated")

	// Scenario 2: the default admin can only change the password.
	admin := e.client()
	r := admin.login(auth.DefaultAdminName, e.oneTime)
	e.expect(r, 200, "")
	if r.body["backup_password_once"] != nil {
		t.Fatal("backup password shown before the forced change")
	}
	e.expect(admin.do("GET", "/settings", nil), 403, "password_change_required")
	e.expect(admin.do("POST", "/tokens", map[string]string{"name": "x", "scope": "read"}), 403, "password_change_required")
	e.expect(admin.do("GET", "/me", nil), 200, "")
	r = admin.do("POST", "/auth/password", map[string]string{"current_password": e.oneTime, "new_password": newPassword})
	e.expect(r, 200, "")
	backupPassword, _ := r.body["backup_password_once"].(string)
	if len(backupPassword) != 32 {
		t.Fatalf("backup password not shown once after the forced change: %v", r.body)
	}
	e.expect(admin.do("GET", "/settings", nil), 200, "")

	// The backup password is never shown again (FR-022).
	again := e.client()
	if r := again.login(auth.DefaultAdminName, newPassword); r.body["backup_password_once"] != nil {
		t.Fatal("backup password shown a second time")
	}
	if strings.Contains(admin.rawGet("/settings"), backupPassword) {
		t.Fatal("settings expose the backup password")
	}

	// CSRF: a session change without the header is refused.
	noCSRF := *admin
	noCSRF.csrf = ""
	e.expect(noCSRF.do("PATCH", "/settings", map[string]any{"backup_keep": 9}, "If-Match", "1"), 403, "csrf_failed")

	// Scenario 4: users with roles, tokens with scopes, token value shown once.
	e.expect(admin.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", "/settings", nil), 200, "")
	e.expect(viewer.do("PATCH", "/settings", map[string]any{"backup_keep": 9}, "If-Match", "1"), 403, "forbidden")
	e.expect(viewer.do("GET", "/users", nil), 403, "forbidden")

	r = admin.do("POST", "/tokens", map[string]any{"name": "grafana", "scope": "read"})
	e.expect(r, 201, "")
	readToken := e.client()
	readToken.token, _ = r.body["value_once"].(string)
	if !strings.HasPrefix(readToken.token, "epk_") {
		t.Fatalf("token value: %v", r.body)
	}
	list := admin.do("GET", "/tokens", nil)
	if len(list.list) != 1 || list.list[0].(map[string]any)["value_once"] != nil {
		t.Fatalf("token list exposes values: %v", list.list)
	}
	e.expect(readToken.do("GET", "/settings", nil), 200, "")
	e.expect(readToken.do("PATCH", "/settings", map[string]any{"backup_keep": 9}, "If-Match", "1"), 403, "forbidden")
	e.expect(readToken.do("POST", "/tokens", map[string]any{"name": "more", "scope": "read"}), 403, "session_required")

	r = admin.do("POST", "/tokens", map[string]any{"name": "ci", "scope": "read-write"})
	rwToken := e.client()
	rwToken.token, _ = r.body["value_once"].(string)
	e.expect(rwToken.do("PATCH", "/settings", map[string]any{"backup_keep": 9}, "If-Match", "1"), 200, "")

	// Scenario 5: an expired token is refused.
	exp := e.clock.Now().Add(time.Hour)
	r = admin.do("POST", "/tokens", map[string]any{"name": "short", "scope": "read", "expires_at": exp})
	short := e.client()
	short.token, _ = r.body["value_once"].(string)
	e.expect(short.do("GET", "/settings", nil), 200, "")
	e.clock.Advance(time.Hour)
	e.expect(short.do("GET", "/settings", nil), 401, "unauthenticated")
	bad := e.client()
	bad.token = "epk_not-a-real-token"
	e.expect(bad.do("GET", "/settings", nil), 401, "unauthenticated")

	// Logging out ends the session.
	e.expect(viewer.do("POST", "/auth/logout", nil), 204, "")
	e.expect(viewer.do("GET", "/me", nil), 401, "unauthenticated")

	// Everything above was audited, and no audit entry holds a secret.
	entries, err := e.audit.List(context.Background(), audit.Filter{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, en := range entries {
		actions[en.Action] = true
		raw, _ := json.Marshal(en)
		for _, secret := range []string{newPassword, backupPassword, readToken.token, rwToken.token} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("audit entry %s contains a secret", en.Action)
			}
		}
	}
	for _, want := range []string{"login", "password.change", "backup_password.shown", "user.create", "token.create", "settings.update", "logout"} {
		if !actions[want] {
			t.Errorf("no audit entry %s (have %v)", want, actions)
		}
	}
}

func (c *client) rawGet(path string) string {
	req, _ := http.NewRequest("GET", c.e.ts.URL+Prefix+path, nil)
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func TestUnattendedInstall(t *testing.T) {
	e := newEnv(t, newPassword)
	c := e.client()
	e.expect(c.login(auth.DefaultAdminName, "admin"), 401, "invalid_credentials")
	r := c.login(auth.DefaultAdminName, newPassword)
	e.expect(r, 200, "")
	if pw, _ := r.body["backup_password_once"].(string); len(pw) != 32 {
		t.Fatalf("first admin login of an unattended install should show the generated backup password once: %v", r.body)
	}
	e.expect(c.do("GET", "/settings", nil), 200, "")
}

func TestThrottlingAndTranslation(t *testing.T) {
	e := newEnv(t, newPassword)
	c := e.client()
	c.lang = "pt-BR"
	for range 5 {
		e.expect(c.login(auth.DefaultAdminName, "wrong-password!"), 401, "invalid_credentials")
	}
	r := c.login(auth.DefaultAdminName, newPassword)
	e.expect(r, 429, "too_many_attempts")
	if r.header.Get("Retry-After") == "" || !strings.HasPrefix(r.body["message"].(string), "Muitas tentativas") {
		t.Errorf("throttled response: %v %v", r.header, r.body)
	}
}

func TestLoginBodyIsSmall(t *testing.T) {
	e := newEnv(t, newPassword)
	c := e.client()
	e.expect(c.do("POST", "/auth/login", map[string]string{"username": auth.DefaultAdminName, "password": strings.Repeat("x", 8<<10)}), 413, "body_too_large")
}

// TestLoginRefusesAMalformedUsername: an unknown-shaped name is refused before it reaches the
// database, and the audit row keeps only a short placeholder for it.
func TestLoginRefusesAMalformedUsername(t *testing.T) {
	e := newEnv(t, newPassword)
	c := e.client()
	e.expect(c.do("POST", "/auth/login", map[string]string{"username": strings.Repeat("u", 3<<10), "password": "wrong-password!"}), 401, "invalid_credentials")
	entries, err := e.audit.List(context.Background(), audit.Filter{Action: "login.failed", Limit: 1})
	if err != nil || len(entries) != 1 {
		t.Fatalf("audit: %v, %d entries", err, len(entries))
	}
	if n := len(entries[0].ActorName); n > 64 {
		t.Errorf("audited actor name is %d bytes", n)
	}
}

func TestOptimisticConcurrencyAndRanges(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.client()
	a.login(auth.DefaultAdminName, newPassword)
	e.expect(a.do("PATCH", "/settings", map[string]any{"raw_retention_days": 30}), 428, "if_match_required")
	r := a.do("PATCH", "/settings", map[string]any{"raw_retention_days": 91}, "If-Match", "1")
	e.expect(r, 400, "out_of_range")
	if r.body["message"] != "raw_retention_days must be between 1 and 90." {
		t.Errorf("message: %v", r.body["message"])
	}
	e.expect(a.do("PATCH", "/settings", map[string]any{"raw_retention_days": 30}, "If-Match", "1"), 200, "")
	e.expect(a.do("PATCH", "/settings", map[string]any{"raw_retention_days": 20}, "If-Match", "1"), 409, "version_conflict")
	e.expect(a.do("PATCH", "/settings", map[string]any{"no_such_field": 1}, "If-Match", "2"), 400, "bad_json")
	r = a.do("PATCH", "/settings", map[string]any{"history_retention_days": 400}, "If-Match", "2")
	e.expect(r, 200, "")
	r = a.do("PATCH", "/settings", map[string]any{"history_retention_days": nil}, "If-Match", "3")
	if r.body["history_retention_days"] != nil {
		t.Errorf("null should return to following the total retention: %v", r.body)
	}

	users := a.do("GET", "/users", nil)
	adminID := strconv.Itoa(int(users.list[0].(map[string]any)["id"].(float64)))
	e.expect(a.do("PATCH", "/users/"+adminID, map[string]any{"role": "viewer"}, "If-Match", "1"), 409, "last_admin")
}

func TestTLSInstall(t *testing.T) {
	e := newEnv(t, newPassword)
	a := e.client()
	a.login(auth.DefaultAdminName, newPassword)
	certPEM, keyPEM, err := tlscert.SelfSigned([]string{"epiak.example.com"}, e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	e.expect(a.do("PUT", "/tls", map[string]string{"certificate_pem": string(certPEM), "key_pem": "garbage"}), 400, "invalid_certificate")
	r := a.do("PUT", "/tls", map[string]string{"certificate_pem": string(certPEM), "key_pem": string(keyPEM)})
	e.expect(r, 200, "")
	if names, _ := r.body["dns_names"].([]any); len(names) != 1 || names[0] != "epiak.example.com" {
		t.Errorf("installed: %v", r.body)
	}
	if strings.Contains(a.rawGet("/tls"), "PRIVATE KEY") {
		t.Error("the key is exposed")
	}

	// A check describes a new pair without switching to it (spec 006, R10).
	before := a.do("GET", "/tls", nil).body["fingerprint_sha256"]
	certPEM, keyPEM, err = tlscert.SelfSigned([]string{"next.example.com"}, e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	r = a.do("POST", "/tls/check", map[string]string{"certificate_pem": string(certPEM), "key_pem": string(keyPEM)})
	e.expect(r, 200, "")
	if names, _ := r.body["dns_names"].([]any); len(names) != 1 || names[0] != "next.example.com" {
		t.Errorf("checked: %v", r.body)
	}
	if after := a.do("GET", "/tls", nil).body["fingerprint_sha256"]; after != before {
		t.Errorf("a check switched the certificate: %v, was %v", after, before)
	}
	_, otherKey, _ := tlscert.SelfSigned([]string{"other.example.com"}, e.clock.Now())
	e.expect(a.do("POST", "/tls/check", map[string]string{"certificate_pem": string(certPEM), "key_pem": string(otherKey)}), 400, "invalid_certificate")
}

// complete lists the specs whose every documented route must already be served; a spec joins it
// when its implementation is done.
var complete = map[string]bool{"001-foundation-storage": true, "002-checks-incidents": true}

// TestContract checks that every registered route is documented in a spec's contract, and that
// every route documented by a complete spec is registered (Principle III).
func TestContract(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "specs", "*", "contracts", "rest-api.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no contracts: %v", err)
	}
	documented := map[string]map[string]string{} // path → method → spec
	pathRe := regexp.MustCompile(`^  (/\S+):\s*$`)
	methodRe := regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	for _, file := range files {
		spec := filepath.Base(filepath.Dir(filepath.Dir(file)))
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		var current string
		s := bufio.NewScanner(f)
		for s.Scan() {
			if m := pathRe.FindStringSubmatch(s.Text()); m != nil {
				current = m[1]
				if documented[current] == nil {
					documented[current] = map[string]string{}
				}
			} else if m := methodRe.FindStringSubmatch(s.Text()); m != nil && current != "" {
				documented[current][strings.ToUpper(m[1])] = spec
			}
		}
		_ = f.Close()
	}
	e := newEnv(t, newPassword)
	registered := map[string]bool{}
	for _, r := range e.api.Routes() {
		method, path, _ := strings.Cut(r, " ")
		path = strings.TrimPrefix(path, Prefix)
		registered[method+" "+path] = true
		if documented[path][method] == "" {
			t.Errorf("%s is registered but in no contracts/rest-api.yaml", r)
		}
	}
	for path, methods := range documented {
		for method, spec := range methods {
			if complete[spec] && !registered[method+" "+path] {
				t.Errorf("%s %s is in the contract of %s but not registered", method, path, spec)
			}
		}
	}
}
