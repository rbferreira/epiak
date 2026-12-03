// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package e2e

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/internal/agent/collect"
	"github.com/rbferreira/epiak/internal/agent/conn"
	"github.com/rbferreira/epiak/internal/agent/remotewrite"
	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/tlscert"
)

// agentServer is the server side of spec 003 on a real TLS listener.
type agentServer struct {
	db     *db.DB
	store  *store.Store
	agents *agentsrv.Service
	srv    *httptest.Server
	pin    string
}

func newAgentServer(t *testing.T) *agentServer {
	t.Helper()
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
	clk := clock.Real()
	ca, err := agentca.Open(ctx, d, sealer, clk)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Config{RawDir: filepath.Join(dir, "tsdb"), ArchiveDir: filepath.Join(dir, "rollups"), Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	log := slog.New(slog.DiscardHandler)
	svc := agentsrv.New(agentsrv.Config{DB: d, CA: ca, Clock: clk, Log: log, Version: "0.3.0", Writer: st,
		SeriesLimit: func(context.Context) int { return 10000 }})
	certPEM, keyPEM, err := tlscert.SelfSigned([]string{"127.0.0.1"}, clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	normal, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(normal.Certificate[0])
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	mux := http.NewServeMux()
	svc.Register(mux.Handle)
	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = svc.TLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{normal}}, func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &normal, nil })
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(func() { svc.CloseAll(); srv.Close() })
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('web1', '192.0.2.10', 'x', 'x')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return &agentServer{db: d, store: st, agents: svc, srv: srv, pin: "sha256//" + base64.StdEncoding.EncodeToString(sum[:])}
}

type connected chan struct{}

func (c connected) Connected() {
	select {
	case c <- struct{}{}:
	default:
	}
}
func (connected) Request(agentproto.Request) {}

// listening returns the inodes of the TCP sockets in state LISTEN.
func listening(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, f := range []string{"/proc/self/net/tcp", "/proc/self/net/tcp6"} {
		file, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(file)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) > 9 && fields[3] == "0A" {
				out[fields[9]] = true
			}
		}
		_ = file.Close()
	}
	return out
}

// TestAgentStory1 is User Story 1 of spec 003 in one process: enroll with the token of an install
// command, connect over mutual TLS, send the Essential metrics, and find them under the host of
// the certificate, with no socket opened for listening.
func TestAgentStory1(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newAgentServer(t)
	token, _, err := s.agents.IssueToken(ctx, "web1", "admin")
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()

	if _, err := conn.Enroll(ctx, s.srv.URL, token, "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", state, "0.3.0", "amd64"); err == nil {
		t.Fatal("enrolled with a wrong pin")
	}
	host, err := conn.Enroll(ctx, s.srv.URL, token, s.pin, state, "0.3.0", "amd64")
	if err != nil || host != "web1" {
		t.Fatalf("enroll: %q %v", host, err)
	}
	if _, err := conn.Enroll(ctx, s.srv.URL, token, s.pin, t.TempDir(), "0.3.0", "amd64"); !errors.Is(err, conn.ErrEnrollmentRefused) {
		t.Errorf("second use of the token: %v", err)
	}

	before := listening(t)
	client, err := conn.Open(conn.Config{ServerURL: s.srv.URL, StateDir: state, Version: "0.3.0", Arch: "amd64",
		Log: slog.New(slog.DiscardHandler), HeartbeatInterval: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	up := make(connected, 1)
	done := make(chan struct{})
	go func() { defer close(done); client.Run(ctx, up) }()
	select {
	case <-up:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent did not connect")
	}
	if !s.agents.Connected("web1") {
		t.Error("the server does not see the agent")
	}
	for inode := range listening(t) {
		if !before[inode] {
			t.Errorf("a listening socket appeared while the agent ran (inode %s)", inode)
		}
	}

	col, err := collect.New(slog.New(slog.DiscardHandler), collect.Paths{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	mfs, err := col.Gather()
	if err != nil {
		t.Fatal(err)
	}
	series := remotewrite.FromFamilies(mfs)
	// A series claiming another host is stored under the certificate's host.
	series = append(series, remotewrite.Series{Labels: []remotewrite.Label{{Name: "__name__", Value: "spoof"}, {Name: "host", Value: "db1"}}, Value: 1})
	now := time.Now()
	if err := client.Write(ctx, remotewrite.Encode(series, now.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	q, err := s.store.Queryable().Querier(now.Add(-time.Minute).UnixMilli(), now.Add(time.Minute).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	for _, name := range []string{"node_memory_MemAvailable_bytes", "node_load1", "spoof"} {
		set := q.Select(ctx, false, nil, labels.MustNewMatcher(labels.MatchEqual, "__name__", name))
		n := 0
		for set.Next() {
			l := set.At().Labels()
			if l.Get("host") != "web1" || l.Get("instance") != "web1" || l.Get("job") != "node" {
				t.Errorf("%s stored as %s", name, l)
			}
			n++
		}
		if n == 0 {
			t.Errorf("%s not stored", name)
		}
	}
	ag, err := s.agents.Get(ctx, "web1")
	if err != nil || !ag.Connected || ag.Arch != "amd64" || ag.Version != "0.3.0" {
		t.Errorf("agent view %+v %v", ag, err)
	}
	cancel()
	<-done
}

// TestAgentSilentVersusHostDown is User Story 3 with the incident engine of spec 002: a silent
// agent on a host that answers opens its own incident; when the host is down too, only the host's
// incident is sent, with the agent among the impacted.
func TestAgentSilentVersusHostDown(t *testing.T) {
	s := newSpec002(t)
	ctx := context.Background()
	if _, err := s.inv.CreateHost(ctx, inventory.Host{Name: "web1", Address: "192.0.2.10"}, true); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.inv.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.engine.Reload(ctx, append(nodes, agentsrv.Node("web1")), incident.DefaultSettings); err != nil {
		t.Fatal(err)
	}
	host, agent := "host:web1", agentsrv.Key("web1")
	s.run(30*time.Second, false, host, agent)

	// The agent stops; the host still answers.
	s.run(90*time.Second, true, agent)
	open := s.engine.Open()
	if len(open) != 1 || open[0].Root != agent {
		t.Fatalf("open incidents: %+v", open)
	}
	if got := s.bot.sent(); len(got) != 1 || !strings.Contains(got[0], "The agent of web1 stopped sending data") {
		t.Fatalf("messages: %q", got)
	}
	s.run(20*time.Second, false, agent)
	if open := s.engine.Open(); len(open) != 0 {
		t.Fatalf("still open after the agent came back: %+v", open)
	}

	// The host goes down, taking its agent with it: one incident, the host's.
	before := len(s.bot.sent())
	s.run(3*time.Minute, true, host, agent)
	open = s.engine.Open()
	if len(open) != 1 || open[0].Root != host || open[0].ImpactedCount != 1 {
		t.Fatalf("open incidents: %+v", open)
	}
	sent := s.bot.sent()[before:]
	if len(sent) != 1 || !strings.Contains(sent[0], "web1 is down") {
		t.Errorf("messages: %q", sent)
	}
}

// TestAgentResendsServicesAfterReconnecting: the server keeps an agent's services in memory, so a
// restarted server knew none until the agent's next hourly heartbeat, and the host page lost its
// suggestion for up to an hour (found 2026-10-26). The agent sends them after every accepted stream.
func TestAgentResendsServicesAfterReconnecting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newAgentServer(t)
	token, _, err := s.agents.IssueToken(ctx, "web1", "admin")
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if _, err := conn.Enroll(ctx, s.srv.URL, token, s.pin, state, "0.3.0", "amd64"); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	client, err := conn.Open(conn.Config{ServerURL: s.srv.URL, StateDir: state, Version: "0.3.0", Arch: "amd64",
		Log: slog.New(slog.DiscardHandler), HeartbeatInterval: 100 * time.Millisecond, MaxBackoff: 200 * time.Millisecond,
		Services: func() []string { asked.Add(1); return []string{"pveproxy"} }})
	if err != nil {
		t.Fatal(err)
	}
	up := make(connected, 4)
	done := make(chan struct{})
	go func() { defer close(done); client.Run(ctx, up) }()
	wait := func(cond func() bool, what string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	wait(func() bool { return asked.Load() >= 1 }, "no services with the first heartbeat")
	time.Sleep(400 * time.Millisecond) // a few plain heartbeats
	before := asked.Load()
	s.agents.CloseAll() // as a restart of the server does
	wait(func() bool { return asked.Load() > before }, "services not sent again after reconnecting")
	ag, err := s.agents.Get(ctx, "web1")
	if err != nil || len(ag.Services) != 1 || ag.Services[0] != "pveproxy" {
		t.Errorf("services %v %v", ag.Services, err)
	}
	cancel()
	<-done
}
