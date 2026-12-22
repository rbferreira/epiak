// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/tlscert"
)

var ctx = context.Background()

// fakeWriter records what reached the storage.
type fakeWriter struct {
	mu       sync.Mutex
	identity [][]string
	limited  bool
}

func (f *fakeWriter) IngestRemoteWrite(_ context.Context, body []byte, _ int, identity ...string) (store.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if string(body) == "garbage" {
		return store.WriteResult{}, store.ErrMalformed
	}
	f.identity = append(f.identity, identity)
	return store.WriteResult{Series: 1, Samples: 1, Limited: f.limited}, nil
}

type env struct {
	t      *testing.T
	inv    *inventory.Store
	rec    *recorder
	db     *db.DB
	clock  *clock.Fake
	svc    *Service
	writer *fakeWriter
	srv    *httptest.Server
	audit  *audit.Log
}

func newEnv(t *testing.T) *env {
	t.Helper()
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
	clk := clock.NewFake(time.Now())
	ca, err := agentca.Open(ctx, d, sealer, clk)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: d, clock: clk, writer: &fakeWriter{}, inv: inventory.New(d, clk, sealer), rec: &recorder{}}
	e.audit = audit.New(d, clk)
	e.svc = New(Config{DB: d, CA: ca, Audit: e.audit, Clock: clk, Log: slog.New(slog.DiscardHandler), Version: "0.3.0", Writer: e.writer,
		Inventory: e.inv, Checks: e.rec})
	certPEM, keyPEM, err := tlscert.SelfSigned([]string{"127.0.0.1"}, clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	normal, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	e.svc.Register(mux.Handle)
	e.srv = httptest.NewUnstartedServer(mux)
	e.srv.TLS = e.svc.TLSConfig(&tls.Config{MinVersion: tls.VersionTLS12},
		func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &normal, nil })
	e.srv.EnableHTTP2 = true
	e.srv.StartTLS()
	t.Cleanup(func() { e.svc.CloseAll(); e.srv.Close() })
	e.addHost("web1")
	return e
}

func (e *env) addHost(name string) {
	e.t.Helper()
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.10', 'x', 'x')`, name)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// agent is what a host holds after enrollment.
type agent struct {
	key  *ecdsa.PrivateKey
	cert agentproto.Certificate
	http *http.Client
}

func newCSR(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

// enroll posts an enrollment over the server's normal certificate, as the install script does.
func (e *env) enroll(token string) (*agent, int, string) {
	e.t.Helper()
	key, csr := newCSR(e.t)
	body, _ := json.Marshal(agentproto.EnrollRequest{Token: token, CSR: csr, Version: "0.3.0", Arch: "amd64"})
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := plain.Post(e.srv.URL+agentproto.PathEnroll, "application/json", bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, string(raw)
	}
	a := &agent{key: key}
	if err := json.Unmarshal(raw, &a.cert); err != nil {
		e.t.Fatal(err)
	}
	a.http = e.mtlsClient(a)
	return a, resp.StatusCode, string(raw)
}

// mtlsClient connects as agents do after enrollment: server name agents.epiak.invalid, the agent
// CA as the only root, the host's certificate.
func (e *env) mtlsClient(a *agent) *http.Client {
	e.t.Helper()
	keyDER, _ := x509.MarshalPKCS8PrivateKey(a.key)
	pair, err := tls.X509KeyPair([]byte(a.cert.Certificate), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		e.t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(a.cert.CA))
	return &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{
		ServerName: agentproto.ServerName, RootCAs: roots, Certificates: []tls.Certificate{pair}, Time: e.clock.Now,
	}}}
}

func (e *env) token(host string) string {
	e.t.Helper()
	tok, _, err := e.svc.IssueToken(ctx, host, "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (a *agent) post(t *testing.T, url, path string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", url+path, bytes.NewReader(body))
	req.Header.Set(agentproto.HeaderVersion, "0.3.0")
	resp, err := a.http.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestTokenIsSingleUse(t *testing.T) {
	e := newEnv(t)
	tok := e.token("web1")
	a, code, body := e.enroll(tok)
	if code != 200 || a.cert.Host != "web1" {
		t.Fatalf("first enrollment: %d %s", code, body)
	}
	if _, code, body := e.enroll(tok); code != 401 || !strings.Contains(body, agentproto.CodeEnrollmentRefused) {
		t.Errorf("second use: %d %s", code, body)
	}
}

// TestRefusalsLookAlike: unknown, used and expired tokens get the same answer, so the answer
// tells an attacker nothing (FR-001).
func TestRefusalsLookAlike(t *testing.T) {
	e := newEnv(t)
	used := e.token("web1")
	if _, code, _ := e.enroll(used); code != 200 {
		t.Fatal("enrollment failed")
	}
	expired := e.token("web1")
	e.clock.Advance(agentproto.TokenLifetime + time.Second)
	var bodies []string
	for _, tok := range []string{"no-such-token", used, expired} {
		_, code, body := e.enroll(tok)
		if code != 401 {
			t.Errorf("token %q: %d", tok, code)
		}
		bodies = append(bodies, body)
	}
	if bodies[0] != bodies[1] || bodies[1] != bodies[2] {
		t.Errorf("refusals differ: %q", bodies)
	}
}

func TestTokenValidUntilItsHour(t *testing.T) {
	e := newEnv(t)
	tok := e.token("web1")
	e.clock.Advance(agentproto.TokenLifetime - time.Second)
	if _, code, body := e.enroll(tok); code != 200 {
		t.Errorf("just before the hour: %d %s", code, body)
	}
}

// TestConcurrentEnrollmentOneWins: one token used by many at once enrolls exactly one.
func TestConcurrentEnrollmentOneWins(t *testing.T) {
	e := newEnv(t)
	tok := e.token("web1")
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, code, _ := e.enroll(tok)
			codes <- code
		}()
	}
	wg.Wait()
	close(codes)
	won := 0
	for c := range codes {
		if c == 200 {
			won++
		} else if c != 401 {
			t.Errorf("status %d", c)
		}
	}
	if won != 1 {
		t.Errorf("%d enrollments succeeded with one token", won)
	}
}

func TestEnrollRefusesBadRequests(t *testing.T) {
	e := newEnv(t)
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	tok := e.token("web1")
	for name, body := range map[string]string{
		"not json":     "{",
		"bad arch":     `{"token":"` + tok + `","csr":"x","arch":"mips"}`,
		"bad csr":      `{"token":"` + tok + `","csr":"x","arch":"amd64"}`,
		"empty object": `{}`,
	} {
		resp, err := plain.Post(e.srv.URL+agentproto.PathEnroll, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 400 && resp.StatusCode != 401 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// A malformed request does not spend the token.
	if _, code, body := e.enroll(tok); code != 200 {
		t.Errorf("token after malformed requests: %d %s", code, body)
	}
}

// openStream reads the hello and returns the lines that follow.
func openStream(t *testing.T, e *env, a *agent, version string, headers ...string) (agentproto.Hello, *bufio.Scanner, func()) {
	t.Helper()
	cctx, cancel := context.WithCancel(ctx)
	req, _ := http.NewRequestWithContext(cctx, "GET", e.srv.URL+agentproto.PathStream, nil)
	req.Header.Set(agentproto.HeaderVersion, version)
	req.Header.Set(agentproto.HeaderArch, "amd64")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := a.http.Do(req) //nolint:bodyclose // closed by the function returned
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		cancel()
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	var hello agentproto.Hello
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &hello) != nil {
		cancel()
		t.Fatalf("no hello: %v", sc.Err())
	}
	return hello, sc, func() { cancel(); _ = resp.Body.Close() }
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStreamHeartbeatAndWrite(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	hello, sc, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	if !hello.Accepted || hello.ServerVersion != "0.3.0" {
		t.Fatalf("hello %+v", hello)
	}
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })

	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now().Add(1500 * time.Millisecond), Buffer: agentproto.BufferOK})
	if code, body := a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb); code != 204 {
		t.Errorf("heartbeat: %d %s", code, body)
	}
	if code, body := a.post(t, e.srv.URL, agentproto.PathWrite, []byte("batch")); code != 204 {
		t.Errorf("write: %d %s", code, body)
	}
	if code, _ := a.post(t, e.srv.URL, agentproto.PathWrite, []byte("garbage")); code != 400 {
		t.Errorf("malformed write: %d", code)
	}
	e.writer.mu.Lock()
	id := strings.Join(e.writer.identity[0], ",")
	e.writer.mu.Unlock()
	if id != "job,node,instance,web1,host,web1" {
		t.Errorf("identity %q", id)
	}

	ag, err := e.svc.Get(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if !ag.Connected || ag.Arch != "amd64" || ag.Version != "0.3.0" || ag.ClockSkewMS != 1500 || ag.LastSeenAt == nil || ag.Behind {
		t.Errorf("agent %+v", ag)
	}

	if err := e.svc.Send("web1", agentproto.Request{Type: agentproto.TypeRunAction, RunID: 1, Action: "hello"}); err != nil {
		t.Fatal(err)
	}
	if !sc.Scan() {
		t.Fatalf("no request on the stream: %v", sc.Err())
	}
	var req agentproto.Request
	if err := json.Unmarshal(sc.Bytes(), &req); err != nil || req.Action != "hello" {
		t.Errorf("request %s %v", sc.Bytes(), err)
	}
	if err := e.svc.Send("db1", agentproto.Request{Type: agentproto.TypeReload}); !errors.Is(err, ErrOffline) {
		t.Errorf("send to a host without a stream: %v", err)
	}
}

func TestSeriesLimitAnswers429(t *testing.T) {
	e := newEnv(t)
	e.writer.limited = true
	a, _, _ := e.enroll(e.token("web1"))
	if code, body := a.post(t, e.srv.URL, agentproto.PathWrite, []byte("batch")); code != 429 || !strings.Contains(body, "series_limit") {
		t.Errorf("write over the limit: %d %s", code, body)
	}
}

func TestOldAgentRefusedInTheHello(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	hello, _, closeStream := openStream(t, e, a, "0.1.0")
	defer closeStream()
	if hello.Accepted {
		t.Error("an agent two minor versions behind was accepted")
	}
	if e.svc.Connected("web1") {
		t.Error("a refused agent counts as connected")
	}
	prev, _, closePrev := openStream(t, e, a, "0.2.4")
	defer closePrev()
	if !prev.Accepted {
		t.Error("the previous minor version was refused")
	}
}

func TestNoCertificateNoAccess(t *testing.T) {
	e := newEnv(t)
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for _, path := range []string{agentproto.PathHeartbeat, agentproto.PathWrite, agentproto.PathResults, agentproto.PathRenew} {
		resp, err := plain.Post(e.srv.URL+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Errorf("%s without a certificate: %d", path, resp.StatusCode)
		}
	}
}

// TestRemovedHostIsRevokedAtOnce: after the host is deleted the open stream ends, the next
// request on an open connection is refused, and so is the next handshake (FR-021).
func TestRemovedHostIsRevokedAtOnce(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	_, sc, closeStream := openStream(t, e, a, "0.3.0")
	defer closeStream()
	waitFor(t, "connected", func() bool { return e.svc.Connected("web1") })
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM hosts WHERE name = 'web1'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if sc.Scan() {
		t.Errorf("stream still open: %s", sc.Bytes())
	}
	if code, _ := a.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte("{}")); code == 204 {
		t.Error("a request of a removed host was accepted")
	}
	fresh := e.mtlsClient(a)
	if resp, err := fresh.Get(e.srv.URL + agentproto.PathStream); err == nil {
		_ = resp.Body.Close()
		t.Error("a new handshake of a removed host succeeded")
	}
}

// TestRepairReplacesTheCredential: a new install command for an enrolled host enrolls a new key,
// and the old certificate stops working.
func TestRepairReplacesTheCredential(t *testing.T) {
	e := newEnv(t)
	old, _, _ := e.enroll(e.token("web1"))
	next, code, _ := e.enroll(e.token("web1"))
	if code != 200 {
		t.Fatal("repair enrollment failed")
	}
	if code, _ := next.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte("{}")); code != 204 {
		t.Errorf("new credential: %d", code)
	}
	if code, _ := e.mtlsClientPost(old); code == 204 {
		t.Error("the old credential still works")
	}
}

func (e *env) mtlsClientPost(a *agent) (int, string) {
	a.http = e.mtlsClient(a) // a new connection, as a restarted agent would make
	return a.post(e.t, e.srv.URL, agentproto.PathHeartbeat, []byte("{}"))
}

func TestRenew(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	key, csr := newCSR(t)
	body, _ := json.Marshal(agentproto.RenewRequest{CSR: csr})
	code, raw := a.post(t, e.srv.URL, agentproto.PathRenew, body)
	if code != 200 {
		t.Fatalf("renew: %d %s", code, raw)
	}
	renewed := &agent{key: key}
	if err := json.Unmarshal([]byte(raw), &renewed.cert); err != nil {
		t.Fatal(err)
	}
	renewed.http = e.mtlsClient(renewed)
	if code, _ := renewed.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte("{}")); code != 204 {
		t.Errorf("renewed certificate: %d", code)
	}
	if code, _ := e.mtlsClientPost(a); code == 204 {
		t.Error("the certificate before renewal still works")
	}
}

func TestResultsRecordFilesAndGaps(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	from := e.clock.Now().Add(-3 * time.Hour).UTC().Truncate(time.Second)
	body, _ := json.Marshal(agentproto.Results{
		Files: []agentproto.File{{Path: "/etc/epiak/actions.d/x.yaml", State: agentproto.FileIgnored, Reason: "writable by group"}},
		Gaps:  []agentproto.Gap{{From: from, To: from.Add(time.Hour), Samples: 12000}},
	})
	if code, raw := a.post(t, e.srv.URL, agentproto.PathResults, body); code != 204 {
		t.Fatalf("results: %d %s", code, raw)
	}
	ag, err := e.svc.Get(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ag.Files) != 1 || ag.Files[0].Reason != "writable by group" || len(ag.Gaps) != 1 || ag.Gaps[0].Samples != 12000 ||
		!ag.Gaps[0].From.Equal(from) {
		t.Errorf("agent %+v", ag)
	}
	if got := testutil.ToFloat64(e.svc.dropped.WithLabelValues("web1")); got != 12000 {
		t.Errorf("epiak_agent_dropped_samples_total = %v", got)
	}
	if _, err := e.svc.Get(ctx, "nope"); !errors.Is(err, ErrNoHost) {
		t.Errorf("unknown host: %v", err)
	}
	e.addHost("db1")
	if _, err := e.svc.Get(ctx, "db1"); !errors.Is(err, ErrNoAgent) {
		t.Errorf("host without agent: %v", err)
	}
}

func TestFlushWritesContacts(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now(), Buffer: agentproto.BufferBuffering})
	a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb)
	e.svc.flush(ctx)
	var seen sql.NullString
	var buffer string
	if err := e.db.Read().QueryRow(`SELECT last_seen_at, buffer_state FROM agents`).Scan(&seen, &buffer); err != nil {
		t.Fatal(err)
	}
	if !seen.Valid || buffer != "buffering" {
		t.Errorf("stored last_seen %v buffer %q", seen, buffer)
	}
}

type report struct {
	key     string
	failing bool
	at      time.Time
}

// TestLiveness: an agent silent for 60 s is reported failing once, from the moment the 60 s
// passed, and recovered at its next contact, at once; one never heard from counts from the
// server's start.
func TestLiveness(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex // the recovery is reported from the contact's handler
	var got []report
	e.svc.cfg.Report = func(key string, failing bool, _ string, at time.Time) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, report{key, failing, at})
	}
	e.addHost("db1")
	a, _, _ := e.enroll(e.token("web1"))
	e.enroll(e.token("db1")) // enrolled, never heard from again
	heartbeat := func() {
		hb, _ := json.Marshal(agentproto.Heartbeat{Version: "0.3.0", Time: e.clock.Now()})
		if code, _ := a.post(t, e.srv.URL, agentproto.PathHeartbeat, hb); code != 204 {
			t.Fatal("heartbeat refused")
		}
	}
	heartbeat()
	contact := e.clock.Now()
	e.clock.Advance(30 * time.Second)
	e.svc.checkLiveness(ctx)
	if len(got) != 2 || got[0] != (report{"agent:db1", false, e.clock.Now()}) || got[1] != (report{"agent:web1", false, e.clock.Now()}) {
		t.Fatalf("first look: %+v", got)
	}
	got = nil
	e.clock.Advance(31 * time.Second)
	e.svc.checkLiveness(ctx)
	e.svc.checkLiveness(ctx) // nothing changed: nothing reported
	if len(got) != 2 || !got[0].failing || got[0].key != "agent:db1" ||
		got[1] != (report{"agent:web1", true, contact.Add(agentproto.LivenessTimeout)}) {
		t.Fatalf("after 61 s of silence: %+v", got)
	}
	got = nil
	heartbeat() // reported by the contact itself: a host that recovers just after finds it back
	mu.Lock()
	if len(got) != 1 || got[0] != (report{"agent:web1", false, e.clock.Now()}) {
		t.Fatalf("after contact: %+v", got)
	}
	mu.Unlock()
	e.svc.checkLiveness(ctx)
	if len(got) != 1 {
		t.Fatalf("reported again by the liveness check: %+v", got)
	}
	nodes, err := e.svc.Nodes(ctx)
	if err != nil || len(nodes) != 2 || nodes[1].Key != "agent:web1" || nodes[1].Parents[0] != "host:web1" {
		t.Errorf("nodes %+v %v", nodes, err)
	}
}

// TestEnrollmentIsAContact: an agent enrolled long after the server started is not reported silent
// while its host finishes installing; its 60 s count from the enrollment (lab, Raspberry Pi).
func TestEnrollmentIsAContact(t *testing.T) {
	e := newEnv(t)
	var got []report
	e.svc.cfg.Report = func(key string, failing bool, _ string, at time.Time) { got = append(got, report{key, failing, at}) }
	e.clock.Advance(10 * time.Minute)
	e.enroll(e.token("web1"))
	e.clock.Advance(30 * time.Second)
	e.svc.checkLiveness(ctx)
	if len(got) != 1 || got[0].failing {
		t.Fatalf("30 s after enrolling: %+v", got)
	}
	got = nil
	e.clock.Advance(31 * time.Second)
	e.svc.checkLiveness(ctx)
	if len(got) != 1 || !got[0].failing {
		t.Fatalf("61 s after enrolling, never connected: %+v", got)
	}
}

// TestRenewSurvivesALostResponse: when the answer to a renewal never arrives, the agent still has
// only its old certificate, and it must keep working until the new one is used once.
func TestRenewSurvivesALostResponse(t *testing.T) {
	e := newEnv(t)
	a, _, _ := e.enroll(e.token("web1"))
	key, csr := newCSR(t)
	body, _ := json.Marshal(agentproto.RenewRequest{CSR: csr})
	code, raw := a.post(t, e.srv.URL, agentproto.PathRenew, body)
	if code != 200 {
		t.Fatalf("renew: %d %s", code, raw)
	}
	// The response is dropped: only the old certificate is in hand, and it still works,
	// on a new connection each time, even to renew again.
	for i := 0; i < 2; i++ {
		if code, _ := e.mtlsClientPost(a); code != 204 {
			t.Fatalf("old certificate after a lost renewal answer, try %d: %d", i, code)
		}
	}
	// The first use of the new certificate ends the old one's life.
	renewed := &agent{key: key}
	if err := json.Unmarshal([]byte(raw), &renewed.cert); err != nil {
		t.Fatal(err)
	}
	renewed.http = e.mtlsClient(renewed)
	if code, _ := renewed.post(t, e.srv.URL, agentproto.PathHeartbeat, []byte("{}")); code != 204 {
		t.Fatalf("new certificate: %d", code)
	}
	if code, _ := e.mtlsClientPost(a); code == 204 {
		t.Error("the old certificate still works after the new one was used")
	}
	// A repair (new enrollment) leaves no previous certificate behind.
	b, _, _ := e.enroll(e.token("web1"))
	if code, _ := e.mtlsClientPost(b); code != 204 {
		t.Fatalf("re-enrolled certificate: %d", code)
	}
	if code, _ := e.mtlsClientPost(renewed); code == 204 {
		t.Error("the certificate before a repair still works")
	}
}

// lockedBuffer is a log that the handlers of several requests write at once.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// TestOneHostFromTwoAddressesIsLogged: a host's open stream taken over from another address, as two
// clones of a machine holding the agent's key do to each other, is logged once an hour (#702).
func TestOneHostFromTwoAddressesIsLogged(t *testing.T) {
	if l, err := net.Listen("tcp", "127.0.0.2:0"); err != nil {
		t.Skip("no second loopback address here:", err)
	} else {
		_ = l.Close()
	}
	e := newEnv(t)
	var log lockedBuffer
	e.svc.cfg.Log = slog.New(slog.NewTextHandler(&log, nil))
	a, _, _ := e.enroll(e.token("web1"))
	clone := *a
	clone.http = e.mtlsClient(a)
	clone.http.Transport.(*http.Transport).DialContext = (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}}).DialContext
	for i, ag := range []*agent{a, &clone, a, &clone} {
		if i == 3 {
			e.clock.Advance(time.Hour)
		}
		_, _, closeStream := openStream(t, e, ag, "0.3.0")
		defer closeStream()
	}
	if n := log.count("two machines may hold its key"); n != 2 {
		t.Errorf("%d warnings for a host taken over three times, once after an hour; want 2", n)
	}
}
