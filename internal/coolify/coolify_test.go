// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package coolify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/bench/coolifysim/sim"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/store"
)

func newSim(t *testing.T) (*sim.Sim, *httptest.Server) {
	t.Helper()
	s := sim.New()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, ts
}

func client(t *testing.T, url, token string) *Client {
	t.Helper()
	c, err := NewClient(Conn{URL: url, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReadTheHealthyInstance(t *testing.T) {
	s, ts := newSim(t)
	c := client(t, ts.URL, sim.Token)
	snap, err := c.Read(context.Background(), time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "4.7.5" || len(snap.Servers) != 3 || len(snap.Resources) != 8 || snap.Skipped != 1 {
		t.Fatalf("version %q, %d servers, %d resources, %d skipped", snap.Version, len(snap.Servers), len(snap.Resources), snap.Skipped)
	}
	got := map[string]Resource{}
	for _, r := range snap.Resources {
		got[r.Name] = r
	}
	if r := got["pg-main"]; r.Kind != KindDatabase || r.Engine != "postgresql" || r.ServerUUID != "srv-b" || !r.Up() {
		t.Errorf("pg-main: %+v", r)
	}
	if r := got["grafana"]; r.Kind != KindService || r.ServerUUID != "srv-local" || !r.Up() {
		t.Errorf("grafana, a service whose server is under server: %+v", r)
	}
	if r := got["shop-api"]; !r.Up() || r.Health != "unknown" {
		t.Errorf("running:unknown is healthy: %+v", r)
	}
	if r := got["old-demo"]; r.Up() || r.Alive() {
		t.Errorf("old-demo, exited: %+v", r)
	}
	for _, sv := range snap.Servers {
		if sv.Down() {
			t.Errorf("%s down in the healthy scenario", sv.Name)
		}
		if sv.UUID == "srv-c" && (sv.Reachable == nil || !*sv.Reachable) {
			t.Errorf("is_reachable 1 is true: %+v", sv)
		}
	}
	// Only GET, and only the three endpoints.
	if n := s.NonGET(); len(n) != 0 {
		t.Fatalf("the client sent %v", n)
	}
	want := []string{"GET /api/v1/version", "GET /api/v1/servers", "GET /api/v1/resources"}
	if r := s.Requests(); strings.Join(r, ",") != strings.Join(want, ",") {
		t.Fatalf("requests %v, want %v", r, want)
	}
}

// The simulator refuses and records anything but GET, so a client that ever sent one fails the
// tests that read NonGET (spec 012, FR-003).
func TestTheSimulatorRecordsNonGET(t *testing.T) {
	s, ts := newSim(t)
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req, _ := http.NewRequest(m, ts.URL+"/api/v1/resources", nil)
		req.Header.Set("Authorization", "Bearer "+sim.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d", m, resp.StatusCode)
		}
	}
	if n := s.NonGET(); len(n) != 4 {
		t.Fatalf("recorded %v", n)
	}
}

func TestErrors(t *testing.T) {
	s, ts := newSim(t)
	c := client(t, ts.URL, sim.Token)
	ctx := context.Background()

	if _, err := client(t, ts.URL, "wrong").Read(ctx, time.Now()); !errors.Is(err, ErrTokenRefused) {
		t.Errorf("a wrong token: %v", err)
	}
	if _, err := client(t, ts.URL, "wrong").Check(ctx); !errors.Is(err, ErrTokenRefused) {
		t.Errorf("check with a wrong token: %v", err)
	}
	if v, err := c.Check(ctx); err != nil || v != "4.7.5" {
		t.Errorf("check: %q %v", v, err)
	}
	for _, scenario := range []string{sim.Unauthorized, sim.APIDown} {
		_ = s.Scenario(scenario)
		_, err := c.Read(ctx, time.Now())
		var he *HTTPError
		switch scenario {
		case sim.Unauthorized:
			if !errors.Is(err, ErrTokenRefused) {
				t.Errorf("%s: %v", scenario, err)
			}
		case sim.APIDown:
			if !errors.As(err, &he) || he.Status != 503 {
				t.Errorf("%s: %v", scenario, err)
			}
		}
	}
	ts.Close()
	if _, err := c.Read(ctx, time.Now()); !errors.Is(err, ErrUnreachable) {
		t.Errorf("a closed server: %v", err)
	}
	if _, err := NewClient(Conn{URL: "ftp://x"}); err == nil {
		t.Error("an ftp address was accepted")
	}
}

func TestTLSFingerprintIsPinned(t *testing.T) {
	ts := httptest.NewTLSServer(sim.New())
	t.Cleanup(ts.Close)
	fp := Fingerprint(ts.Certificate().Raw)
	ctx := context.Background()

	// Nothing trusts the certificate: its fingerprint comes back, to be confirmed.
	_, err := (func() (*Snapshot, error) { return client(t, ts.URL, sim.Token).Read(ctx, time.Now()) })()
	var tu *TLSUnknownError
	if !errors.As(err, &tu) || tu.Fingerprint != fp {
		t.Fatalf("an unknown certificate: %v, want fingerprint %s", err, fp)
	}
	// Pinned, it is read.
	c, err := NewClient(Conn{URL: ts.URL, Token: sim.Token, Fingerprint: strings.ToLower(fp)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(ctx, time.Now()); err != nil {
		t.Fatalf("pinned: %v", err)
	}
	// Another pin is refused.
	c, _ = NewClient(Conn{URL: ts.URL, Token: sim.Token, Fingerprint: strings.Repeat("AB:", 31) + "AB"})
	if _, err := c.Read(ctx, time.Now()); !errors.As(err, &tu) || tu.Fingerprint != fp {
		t.Fatalf("another pin: %v", err)
	}
}

func TestStatusAndState(t *testing.T) {
	for _, tc := range []struct {
		status        string
		state, health string
		up, alive     bool
	}{
		{"running:healthy", "running", "healthy", true, true},
		{"running:unknown", "running", "unknown", true, true},
		{"running", "running", "", true, true},
		{"running:unhealthy", "running", "unhealthy", false, true},
		{"exited", "exited", "", false, false},
		{"exited:unhealthy", "exited", "unhealthy", false, false},
		{"degraded:unhealthy", "degraded", "unhealthy", false, true},
		{"restarting", "restarting", "", false, true},
		{"starting", "starting", "", false, false},
		{"Running:Healthy (excluded)", "running", "healthy", true, true},
		{"", "unknown", "", false, false},
	} {
		st, h := ParseStatus(tc.status)
		r := Resource{State: st, Health: h}
		if st != tc.state || h != tc.health || r.Up() != tc.up || r.Alive() != tc.alive {
			t.Errorf("%q: state %q health %q up %v alive %v, want %q %q %v %v", tc.status, st, h, r.Up(), r.Alive(), tc.state, tc.health, tc.up, tc.alive)
		}
	}
}

func TestServersDown(t *testing.T) {
	f, tr := false, true
	for _, tc := range []struct {
		s    Server
		down bool
	}{
		{Server{}, false},
		{Server{Reachable: &tr, Usable: &tr}, false},
		{Server{Reachable: &f}, true},
		{Server{Reachable: &tr, Usable: &f}, true},
		{Server{Reachable: &f, ForceDisabled: true}, false},
		{Server{Usable: &f, Validating: true}, false},
	} {
		if tc.s.Down() != tc.down {
			t.Errorf("%+v: down %v", tc.s, tc.s.Down())
		}
	}
}

// Fields vary in type between resource types and versions; PHP writes an empty object as []. A
// resource of a type nobody reads, or an entry with no id, is skipped, never an error.
func TestDecodeIsDefensive(t *testing.T) {
	for name, tc := range map[string]struct {
		raw    string
		ok     bool
		server string
		status string
	}{
		"nulls":              {`{"type":"application","uuid":"a","name":null,"status":null,"server":null,"destination":null}`, true, "", ""},
		"empty destination":  {`{"type":"application","uuid":"a","name":"n","status":"exited","destination":[]}`, true, "", "exited"},
		"number name":        {`{"type":"service","uuid":"a","name":7,"status":"running:healthy"}`, true, "", "running:healthy"},
		"status as object":   {`{"type":"service","uuid":"a","name":"n","status":{"x":1}}`, true, "", ""},
		"server under dest":  {`{"type":"standalone-redis","uuid":"a","name":"n","status":"running","destination":{"server":{"uuid":"s1","name":"x","settings":[]}}}`, true, "s1", "running"},
		"server as string":   {`{"type":"application","uuid":"a","name":"n","status":"running","server":"srv"}`, true, "", "running"},
		"unknown type":       {`{"type":"kubernetes-cluster","uuid":"a","name":"n","status":"running"}`, false, "", ""},
		"bare standalone":    {`{"type":"standalone-","uuid":"a"}`, false, "", ""},
		"no uuid":            {`{"type":"application","name":"n"}`, false, "", ""},
		"not an object":      {`"application"`, false, "", ""},
		"uuid as a number":   {`{"type":"application","uuid":12,"name":"n","status":"running"}`, true, "", "running"},
		"settings as object": {`{"type":"service","uuid":"a","server":{"uuid":"s2","settings":{"is_reachable":"false"}}}`, true, "s2", ""},
	} {
		t.Run(name, func(t *testing.T) {
			r, sv, ok := decodeResource([]byte(tc.raw))
			if ok != tc.ok || (ok && (sv.UUID != tc.server || r.Status != tc.status)) {
				t.Fatalf("ok %v server %q status %q: %+v %+v", ok, sv.UUID, r.Status, r, sv)
			}
		})
	}
	for name, tc := range map[string]struct {
		raw  string
		down bool
	}{
		"top level false":    {`{"uuid":"s","is_reachable":false}`, true},
		"nested zero":        {`{"uuid":"s","settings":{"is_reachable":0}}`, true},
		"nested string":      {`{"uuid":"s","settings":{"is_usable":"false"}}`, true},
		"nulls":              {`{"uuid":"s","is_reachable":null,"is_usable":null,"settings":null}`, false},
		"settings is a list": {`{"uuid":"s","settings":[]}`, false},
		"top wins":           {`{"uuid":"s","is_reachable":true,"settings":{"is_reachable":false}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			sv, ok := decodeServer([]byte(tc.raw))
			if !ok || sv.Down() != tc.down {
				t.Fatalf("%+v %v", sv, ok)
			}
		})
	}
	if _, ok := decodeServer([]byte(`[]`)); ok {
		t.Error("a list is not a server")
	}
}

// A secret field an answer carries is never read: not into the snapshot, not into a series, not
// into an error (spec 012, FR-008).
func TestSecretsAreNeverKept(t *testing.T) {
	s, ts := newSim(t)
	c := client(t, ts.URL, sim.Token)
	snap, err := c.Read(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	all := fmt.Sprintf("%+v", snap)
	for _, smp := range snap.Series("lab", func(id string) string { return "h-" + id }) {
		all += strings.Join(smp.Labels, " ")
	}
	if strings.Contains(all, sim.PlantedSecret) || strings.Contains(all, "planted") {
		t.Fatalf("a secret reached the snapshot or the series")
	}
	// The same through an error: a malformed answer.
	_ = s
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"type":"application","uuid":"a","git_https_password":"`+sim.PlantedSecret+`"`)
	}))
	t.Cleanup(bad.Close)
	_, err = client(t, bad.URL, sim.Token).Read(context.Background(), time.Now())
	if err == nil || strings.Contains(err.Error(), sim.PlantedSecret) {
		t.Fatalf("error: %v", err)
	}
}

func TestSeries(t *testing.T) {
	_, ts := newSim(t)
	snap, err := client(t, ts.URL, sim.Token).Read(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]string{"server/srv-b": "node-b", "application/app-shop-web": "shop-web"}
	by := map[string][]Sample{}
	for _, smp := range snap.Series("lab", func(id string) string { return hosts[id] }) {
		if smp.Get("coolify") != "lab" {
			t.Fatalf("%v: no coolify label", smp.Labels)
		}
		by[smp.Get("__name__")] = append(by[smp.Get("__name__")], smp)
	}
	for name, n := range map[string]int{"coolify_up": 11, "coolify_server_info": 3, "coolify_server_resources": 3,
		"coolify_resource_info": 8, "coolify_version_info": 1} {
		if len(by[name]) != n {
			t.Errorf("%s: %d series, want %d", name, len(by[name]), n)
		}
	}
	for _, smp := range by["coolify_up"] {
		want := hosts[smp.Get("id")]
		if got := smp.Get("host"); got != want {
			t.Errorf("%s host %q, want %q", smp.Get("id"), got, want)
		}
		if smp.Value != 1 && smp.Get("id") != "application/app-old-demo" {
			t.Errorf("%s: %v", smp.Get("id"), smp.Value)
		}
	}
	for _, smp := range by["coolify_server_resources"] {
		if smp.Get("id") == "server/srv-b" && smp.Value != 3 { // shop-web, shop-api, pg-main; the unknown type is skipped
			t.Errorf("srv-b has %v resources, want 3", smp.Value)
		}
	}
	counts := map[string]float64{}
	for _, smp := range by["coolify_resources"] {
		counts[smp.Get("type")+"/"+smp.Get("state")] = smp.Value
	}
	if counts["application/running"] != 3 || counts["application/exited"] != 1 || counts["postgresql/running"] != 1 || counts["service/running"] != 2 {
		t.Errorf("counts %v", counts)
	}
}

func TestInstanceValidationAndSealedToken(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(d, clock.Real(), sealer)

	for name, c := range map[string]InstanceConfig{
		"name":        {Name: "Bad Name", URL: "http://x:8000"},
		"scheme":      {Name: "a", URL: "ftp://x"},
		"credentials": {Name: "a", URL: "https://bot:s3cret@coolify.example.com"},
		"path":        {Name: "a", URL: "https://x/api"},
		"query":       {Name: "a", URL: "https://x?a=1"},
		"interval":    {Name: "a", URL: "https://x", IntervalS: 5},
		"fingerprint": {Name: "a", URL: "https://x", TLSFingerprint: "nope"},
	} {
		var fe *FieldError
		if err := Validate(&c, "1|tok", false); !errors.As(err, &fe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c := InstanceConfig{Name: "a", URL: "http://192.0.2.10:8000"}
	var fe *FieldError
	if err := Validate(&c, "", false); !errors.As(err, &fe) || fe.Code != "secret_required" {
		t.Errorf("no token: %v", err)
	}
	if err := Validate(&c, "1|a b", false); !errors.As(err, &fe) || fe.Code != "invalid_coolify_token" {
		t.Errorf("a token with a space: %v", err)
	}

	created, err := s.Create(ctx, InstanceConfig{Name: "lab", URL: "http://192.0.2.10:8000", Enabled: true}, "1|abcdef")
	if err != nil || !created.HasSecret || created.IntervalS != 60 {
		t.Fatalf("create: %+v %v", created, err)
	}
	var raw []byte
	if err := d.Read().QueryRowContext(ctx, `SELECT secret FROM coolify_instances WHERE name = 'lab'`).Scan(&raw); err != nil || strings.Contains(string(raw), "abcdef") {
		t.Fatalf("the token is stored in the clear: %v", err)
	}
	if r, err := s.Resolve(ctx, "lab"); err != nil || r.Secret != "1|abcdef" || r.Conn().Token != "1|abcdef" {
		t.Fatalf("resolve: %+v %v", r, err)
	}
	if _, err := s.Create(ctx, InstanceConfig{Name: "lab", URL: "http://x:8000"}, "1|x"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("a name twice: %v", err)
	}
	// The stored token goes only to the host it was given for.
	created.URL = "http://attacker.example:8000"
	if _, err := s.Update(ctx, created, ""); !errors.As(err, &fe) || fe.Code != "new_address_needs_key" {
		t.Fatalf("a new host without a token: %v", err)
	}
	created.URL = "https://192.0.2.10:8000"
	if u, err := s.Update(ctx, created, ""); err != nil || !u.HasSecret || u.Version != created.Version+1 {
		t.Fatalf("same host, token kept: %+v %v", u, err)
	}
	if _, err := s.Update(ctx, created, ""); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("a stale version: %v", err)
	}
}

type memSink struct {
	mu   sync.Mutex
	rows []row
}

type row struct {
	name  string
	value float64
}

type memApp struct{ m *memSink }

func (a *memApp) Append(_ uint64, l labels.Labels, _ int64, v float64) (uint64, error) {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	a.m.rows = append(a.m.rows, row{l.Get("__name__"), v})
	return 0, nil
}
func (a *memApp) Commit() error   { return nil }
func (a *memApp) Rollback() error { return nil }

// stale counts the series ended with a stale marker.
func (m *memSink) stale() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if math.Float64bits(r.value) == math.Float64bits(store.StaleNaN) {
			n++
		}
	}
	return n
}

func (m *memSink) Appender(context.Context) store.Appender { return &memApp{m: m} }

// A read that fails ends the instance's series, and the instance's own key is reported (R10).
func TestReaderEndsTheSeriesWhenTheAPIDoesNotAnswer(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, _ := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	clk := clock.NewFake(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC))
	st := NewStore(d, clk, sealer)
	sm, ts := newSim(t)
	if _, err := st.Create(ctx, InstanceConfig{Name: "lab", URL: ts.URL, Enabled: true}, sim.Token); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reports []string
	synced := 0
	sink := &memSink{}
	m := NewManager(st, sink, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), Hooks{
		Sync: func(context.Context, string, *Snapshot) error { synced++; return nil },
		Report: func(key string, failing bool, reason string, _ time.Time) {
			mu.Lock()
			defer mu.Unlock()
			reports = append(reports, fmt.Sprintf("%s %v %s", key, failing, reason))
		}})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	wait := func(n int) {
		t.Helper()
		for i := 0; i < 500; i++ {
			mu.Lock()
			got := len(reports)
			mu.Unlock()
			if got >= n {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("waiting for report %d", n)
	}
	wait(1)
	if s := m.Status("lab"); s.Health != "up" || s.Servers != 3 || s.Resources != 8 || s.Version != "4.7.5" || synced != 1 {
		t.Fatalf("status %+v, synced %d", s, synced)
	}
	_ = sm.Scenario(sim.APIDown)
	clk.Advance(time.Minute)
	wait(2)
	s := m.Status("lab")
	if s.Health != "down" || !strings.Contains(s.LastError, "503") {
		t.Fatalf("status %+v", s)
	}
	mu.Lock()
	last := reports[len(reports)-1]
	mu.Unlock()
	if last != "coolify:lab true @coolify_http|503" {
		t.Fatalf("report %q", last)
	}
	if synced != 1 {
		t.Errorf("the inventory was synced from a failed read")
	}
	if n := sink.stale(); n == 0 {
		t.Error("no series ended")
	}
}

// What reaches the incident is a plain sentence, not the Go error chain with the address and the
// socket in it (#535).
func TestFailureReasonIsPlain(t *testing.T) {
	for name, err := range map[string]error{
		"refused": fmt.Errorf("%w: %w", ErrUnreachable, errors.New(`Get "https://192.0.2.10:8006/api2/json/version": dial tcp 192.0.2.10:8006: connect: connection refused`)),
		"status":  &HTTPError{Path: "/version", Status: 502},
	} {
		got := failureReason(err)
		if strings.Contains(got, "Get ") || strings.Contains(got, "dial tcp") || strings.Contains(got, "192.0.2.10") || strings.Contains(got, "coolify:") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := failureReason(&HTTPError{Path: "/version", Status: 502}); !strings.HasSuffix(got, "|502") {
		t.Errorf("the status is the parameter: %q", got)
	}
}
