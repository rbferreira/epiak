// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/locales"
)

func TestParseConfig(t *testing.T) {
	env := map[string]string{"EPIAK_DATA_DIR": "/srv/epiak", "EPIAK_ADMIN_PASSWORD": "from-env-pass"}
	getenv := func(k string) string { return env[k] }

	c, err := parseConfig(nil, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.dataDir != "/srv/epiak" || c.listen != ":8443" || c.adminPassword != "from-env-pass" || c.insecureHTTP || c.agentsDir != "" {
		t.Errorf("defaults and env: %+v", c)
	}
	c, err = parseConfig([]string{"--data-dir", "/tmp/x", "--listen", "127.0.0.1:9000", "--insecure-http"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.dataDir != "/tmp/x" || c.listen != "127.0.0.1:9000" || !c.insecureHTTP {
		t.Errorf("flags override env: %+v", c)
	}
	env["EPIAK_AGENTS_DIR"] = "/usr/share/epiak/agents"
	if c, _ = parseConfig(nil, getenv); c.agentsDir != "/usr/share/epiak/agents" {
		t.Errorf("agents dir from env: %q", c.agentsDir)
	}
	if _, err := parseConfig([]string{"stray"}, getenv); err == nil {
		t.Error("stray argument accepted")
	}
	env["EPIAK_TRUSTED_PROXIES"] = "192.0.2.10, 198.51.100.0/24,2001:db8::/32"
	if c, err = parseConfig(nil, getenv); err != nil || len(c.trustedProxies) != 3 || c.trustedProxies[0].String() != "192.0.2.10/32" {
		t.Errorf("trusted proxies: %v %v", c.trustedProxies, err)
	}
	env["EPIAK_TRUSTED_PROXIES"] = "proxy.example.com"
	if _, err := parseConfig(nil, getenv); err == nil {
		t.Error("a name accepted as a trusted proxy")
	}
	delete(env, "EPIAK_TRUSTED_PROXIES")
	env["EPIAK_TWO_FACTOR"] = "off"
	if c, err = parseConfig(nil, getenv); err != nil || c.twoFactor != "off" {
		t.Errorf("two-factor policy: %q %v", c.twoFactor, err)
	}
	env["EPIAK_TWO_FACTOR"] = "sometimes"
	if _, err := parseConfig(nil, getenv); err == nil {
		t.Error("an unknown two-factor policy accepted")
	}
}

func TestCheckDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := checkDataDir(dir); err != nil {
		t.Fatalf("new directory: %v", err)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permission bits do not stop root or Windows")
	}
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := checkDataDir(ro); err == nil {
		t.Error("read-only directory accepted")
	}
}

// TestRunServesHTTPSAndStopsCleanly starts the whole server on a free port, checks that it
// answers over TLS, cancels it, and checks the clean-stop marker is gone.
func TestRunServesHTTPSAndStopsCleanly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cfg := config{dataDir: t.TempDir(), listen: addr}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), clock.Real()) }()

	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{
		// The certificate is self-signed; this test checks that TLS is served, not who signed it.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	var resp *http.Response
	for range 600 { // a minute: under the race detector on a small machine the start takes many seconds
		resp, err = client.Get("https://" + addr + "/api/v1/nope") // an unknown API route; other addresses are the UI
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("server never answered: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || resp.TLS == nil {
		t.Errorf("status %d, tls %v", resp.StatusCode, resp.TLS != nil)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("run did not stop")
	}
	if _, err := os.Stat(filepath.Join(cfg.dataDir, "running")); !os.IsNotExist(err) {
		t.Errorf("clean-stop marker still present: %v", err)
	}
}

// TestRunRefusesABusyPort (#662): a port already taken ends the start before anything starts or is
// queued: no database, and no crash marker that would make the next start "restarted unexpectedly".
func TestRunRefusesABusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	dir := t.TempDir()
	err = run(context.Background(), config{dataDir: dir, listen: busy.Addr().String()}, slog.New(slog.NewTextHandler(io.Discard, nil)), clock.Real())
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("run on a busy port: %v", err)
	}
	for _, name := range []string{"running", "epiak.db"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", name, err)
		}
	}
}

// TestRunStoppedDuringStart (#665): a stop asked for while Epiak is still starting is an ordered,
// clean stop once the start is done, not a failure that leaves the crash marker.
func TestRunStoppedDuringStart(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	cfg := config{dataDir: t.TempDir(), listen: addr}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // asked for before the first step
	if err := run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), clock.Real()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.dataDir, "running")); !os.IsNotExist(err) {
		t.Errorf("clean-stop marker still present: %v", err)
	}
}

func TestParseReauthWindow(t *testing.T) {
	for v, ok := range map[string]bool{"10s": true, "5m": true, "10m": true, "9s": false, "11m": false, "soon": false} {
		_, err := parseConfig([]string{"--reauth-window", v}, func(string) string { return "" })
		if (err == nil) != ok {
			t.Errorf("%s: %v", v, err)
		}
	}
}

func TestOpenBlockWiring(t *testing.T) {
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	r := &notify.Renderer{Catalog: cat}
	loc := time.FixedZone("UTC-3", -3*3600)
	alex := "alex"
	t1 := time.Date(2026, 12, 20, 1, 54, 0, 0, time.UTC) // 2026-12-19 22:54 -03
	t2 := time.Date(2026, 12, 20, 2, 10, 0, 0, time.UTC) // 2026-12-19 23:10 -03
	open := []incident.Snapshot{
		{ID: 691, Root: "threshold:1/web1", RootName: "@linux_security_updates|web1", Severity: inventory.Info, OpenedAt: t2},
		{ID: 690, Root: "threshold:1/pve1", RootName: "@linux_security_updates|pve1", Severity: inventory.Info, OpenedAt: t1, AcknowledgedBy: &alex},
		{ID: 688, Root: "host:web1", RootName: "web1", Severity: inventory.Critical, OpenedAt: t2},
		{ID: 689, Root: "host:pve1", RootName: "pve1", Severity: inventory.High, OpenedAt: t1},
	}

	pt := openBlock(open, r, "pt-BR", loc)
	lines := strings.Split(pt, "\n")
	if len(lines) != 7 {
		t.Fatalf("got %d lines:\n%s", len(lines), pt)
	}
	wantLines := []string{
		"- incident 688 · critical · since 2026-12-19 23:10 · O host web1 está fora do ar",
		"- incident 689 · high · since 2026-12-19 22:54 · O host pve1 está fora do ar",
		"- incident 690 · info · since 2026-12-19 22:54 · O host pve1 tem atualizações de segurança pendentes · seen or taken by alex",
		"- incident 691 · info · since 2026-12-19 23:10 · O host web1 tem atualizações de segurança pendentes",
	}
	for i, want := range wantLines {
		if lines[3+i] != want {
			t.Errorf("line %d:\ngot:  %q\nwant: %q", i, lines[3+i], want)
		}
	}

	en := openBlock(open[:1], r, "en", loc)
	if !strings.Contains(en, "The host web1 has security updates waiting") {
		t.Errorf("en title: %s", en)
	}
	if empty := openBlock(nil, r, "en", loc); empty != "# Open right now\n\nNo incident is open right now." {
		t.Errorf("empty: %q", empty)
	}
}
