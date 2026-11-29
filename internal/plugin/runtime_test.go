// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/plugin/plugintest"
)

// The tests need real modules. They are built from the sources in testdata when the test runs, with
// the standard toolchain, and skipped with a message where it is not available; no binary is
// committed (spec 067).

// build compiles the fixture in dir (relative to this package) to a WASI reactor module.
func build(t *testing.T, dir string) []byte {
	t.Helper()
	return plugintest.Fixture(t, filepath.Base(dir))
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)) }

func load(t *testing.T, wasm []byte, lim Limits) *Module {
	t.Helper()
	m, err := Load(context.Background(), "behave", wasm, lim, quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

func behave(t *testing.T) []byte { return build(t, "testdata/behave") }

func TestInspectAndDiscover(t *testing.T) {
	wasm := behave(t)
	d, err := Inspect(context.Background(), wasm, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "behave" || d.ABI != ABI || len(d.Settings) != 3 || len(d.Hosts) != 1 || d.Hosts[0] != "url" {
		t.Fatalf("describe: %+v", d)
	}
	m := load(t, wasm, DefaultLimits())
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "ok"}, Env{})
	if err != nil || len(objs) != 1 || objs[0].Name != "ok" || objs[0].State != StateUp {
		t.Fatalf("discover: %+v %v", objs, err)
	}
}

func TestSecretsReachThePlugin(t *testing.T) {
	m := load(t, behave(t), DefaultLimits())
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "token", "token": "s3cret"}, Env{})
	if err != nil || objs[0].Labels["token"] != "s3cret" {
		t.Fatalf("%+v %v", objs, err)
	}
}

// ADR-0017 Confirmation: a plugin over its memory ceiling is stopped and the server goes on.
func TestMemoryCeilingStopsThePluginAndTheServerGoesOn(t *testing.T) {
	lim := DefaultLimits()
	lim.MemoryMiB = 32
	m := load(t, behave(t), lim)
	_, err := m.Discover(context.Background(), map[string]any{"mode": "hog"}, Env{})
	if !errors.Is(err, ErrMemory) {
		t.Fatalf("a plugin that allocates without end: %v", err)
	}
	if code, _ := FailureCode(err); code != FailMemory {
		t.Fatalf("code %q", code)
	}
	// The same module, next call: nothing was left behind.
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "ok"}, Env{})
	if err != nil || len(objs) != 1 {
		t.Fatalf("after the stop: %+v %v", objs, err)
	}
}

// ADR-0017 Confirmation: a plugin over its time limit is stopped and the server goes on.
func TestTimeLimitStopsThePluginAndTheServerGoesOn(t *testing.T) {
	lim := DefaultLimits()
	lim.TimeoutS = 1
	m := load(t, behave(t), lim)
	start := time.Now()
	_, err := m.Discover(context.Background(), map[string]any{"mode": "spin"}, Env{})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("a plugin that never returns: %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("stopped after %v, the limit is 1 s", d)
	}
	if _, err := m.Discover(context.Background(), map[string]any{"mode": "ok"}, Env{}); err != nil {
		t.Fatalf("after the stop: %v", err)
	}
}

func TestPanicAndReportedErrors(t *testing.T) {
	m := load(t, behave(t), DefaultLimits())
	_, err := m.Discover(context.Background(), map[string]any{"mode": "panic"}, Env{})
	var ce *CallError
	if !errors.As(err, &ce) || ce.Code != "panic" || !strings.Contains(ce.Message, "boom") {
		t.Fatalf("panic: %v", err)
	}
	_, err = m.Discover(context.Background(), map[string]any{"mode": "error"}, Env{})
	if code, detail := FailureCode(err); code != "unauthorized" || detail != "the token was refused" {
		t.Fatalf("reported error: %v", err)
	}
}

// The module has no environment, no arguments and no files.
func TestNothingOfTheHostIsVisible(t *testing.T) {
	t.Setenv("EPIAK_PLUGIN_TEST_SECRET", "x")
	m := load(t, behave(t), DefaultLimits())
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "env"}, Env{})
	if err != nil {
		t.Fatal(err)
	}
	l := objs[0].Labels
	if l["environ"] != "0" || l["file"] != "false" {
		t.Fatalf("the module sees the host: %v", l)
	}
}

// stdout, stderr and the plugin's log are capped per call.
func TestOutputIsCapped(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m, err := Load(context.Background(), "behave", behave(t), DefaultLimits(), log)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.Discover(context.Background(), map[string]any{"mode": "chatter"}, Env{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "truncated=true") {
		t.Fatal("800 KB of output was not truncated")
	}
	if buf.Len() > 3*outputCap {
		t.Fatalf("the log got %d bytes from one call", buf.Len())
	}
}

func approving(srv *httptest.Server) Env { return Env{Approved: []string{CanonicalHost(srv.URL)}} }

func TestHTTPApprovedAndRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.UserAgent(), "Epiak/") {
			t.Errorf("user agent %q", r.UserAgent())
		}
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()
	m := load(t, behave(t), DefaultLimits())
	settings := map[string]any{"mode": "http", "url": srv.URL}

	objs, err := m.Discover(context.Background(), settings, approving(srv))
	if err != nil || objs[0].Name != "status-200" || objs[0].Labels["bytes"] != "5" {
		t.Fatalf("approved host: %+v %v", objs, err)
	}
	// Not approved: refused before a connection is opened.
	hits := 0
	spy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer spy.Close()
	_, err = m.Discover(context.Background(), map[string]any{"mode": "http", "url": spy.URL}, approving(srv))
	var ce *CallError
	if !errors.As(err, &ce) || ce.Code != HTTPRefusedHost {
		t.Fatalf("unapproved host: %v", err)
	}
	if hits != 0 {
		t.Fatalf("the server got %d requests; the host was not approved", hits)
	}
	// Nothing approved at all.
	if _, err = m.Discover(context.Background(), settings, Env{}); err == nil {
		t.Fatal("a plugin with no approved host reached the network")
	}
}

func TestHTTPRedirectOnlyToApprovedHosts(t *testing.T) {
	hits := 0
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer elsewhere.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("fine")) }))
	defer good.Close()
	redirect := func(to string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, to, http.StatusFound)
		}))
	}
	toBad, toGood := redirect(elsewhere.URL), redirect(good.URL)
	defer toBad.Close()
	defer toGood.Close()
	m := load(t, behave(t), DefaultLimits())

	_, err := m.Discover(context.Background(), map[string]any{"mode": "http", "url": toBad.URL},
		Env{Approved: []string{CanonicalHost(toBad.URL)}})
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("a redirect to a host that is not approved: %v", err)
	}
	if hits != 0 {
		t.Fatal("the redirect was followed")
	}
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "http", "url": toGood.URL},
		Env{Approved: []string{CanonicalHost(toGood.URL), CanonicalHost(good.URL)}})
	if err != nil || objs[0].Name != "status-200" {
		t.Fatalf("a redirect between approved hosts: %+v %v", objs, err)
	}
}

// ADR-0017 Confirmation: an answer over the cap is cut and the call fails, whatever the plugin does.
func TestHTTPAnswerOverTheCapFailsTheCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), 2<<20))
	}))
	defer srv.Close()
	lim := DefaultLimits()
	lim.HTTPCapMiB = 1
	m := load(t, behave(t), lim)
	for _, mode := range []string{"http", "http-swallow"} {
		_, err := m.Discover(context.Background(), map[string]any{"mode": mode, "url": srv.URL}, approving(srv))
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("mode %s: %v", mode, err)
		}
	}
	// Under the cap, the same call works.
	lim.HTTPCapMiB = 4
	m2 := load(t, behave(t), lim)
	if _, err := m2.Discover(context.Background(), map[string]any{"mode": "http", "url": srv.URL}, approving(srv)); err != nil {
		t.Fatalf("under the cap: %v", err)
	}
}

// ADR-0017 Confirmation: a module with no epiak_abi, or built with an Extism kit, is refused with
// the reason.
func TestModulesThatAreNotPluginsAreRefused(t *testing.T) {
	cases := []struct {
		name string
		wasm func(t *testing.T) []byte
		code string
		has  string
	}{
		{"no epiak_abi", func(t *testing.T) []byte { return build(t, "testdata/noabi") }, CodeNoABI, "epiak_abi"},
		{"extism", func(t *testing.T) []byte { return build(t, "testdata/extism") }, CodeExtism, "Extism"},
		{"not wasm", func(*testing.T) []byte { return []byte("#!/bin/sh\necho hi\n") }, CodeNotAPlugin, "WebAssembly"},
		{"empty", func(*testing.T) []byte { return nil }, CodeNotAPlugin, ""},
		{"too large", func(*testing.T) []byte { return make([]byte, MaxModuleBytes+1) }, CodeTooLarge, "MiB"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Inspect(context.Background(), c.wasm(t), quiet())
			var re *RefusedError
			if !errors.As(err, &re) {
				t.Fatalf("not refused: %v", err)
			}
			if re.Code != c.code || !strings.Contains(re.Reason, c.has) {
				t.Fatalf("got %s: %s", re.Code, re.Reason)
			}
		})
	}
}

// ADR-0017 Confirmation: a plugin without `test` is tested through `discover`.
func TestPluginWithoutTestIsTestedThroughDiscover(t *testing.T) {
	for name, dir := range map[string]string{"no export": "testdata/notest", "kit without Test": "testdata/behave"} {
		t.Run(name, func(t *testing.T) {
			m := load(t, build(t, dir), DefaultLimits())
			if name == "no export" && m.HasTest() {
				t.Fatal("the fixture exports test")
			}
			res := m.Test(context.Background(), map[string]any{"mode": "ok"}, Env{})
			if !res.OK || !res.UsedDiscover || len(res.Objects) != 1 || res.Error != nil {
				t.Fatalf("%+v", res)
			}
		})
	}
	// ... and shows the error when discover fails.
	m := load(t, behave(t), DefaultLimits())
	res := m.Test(context.Background(), map[string]any{"mode": "error"}, Env{})
	if res.OK || res.Error == nil || res.Error.Code != "unauthorized" || !res.UsedDiscover {
		t.Fatalf("%+v", res)
	}
}

func TestLimitsCheck(t *testing.T) {
	if _, ok := DefaultLimits().Check(); !ok {
		t.Fatal("the defaults are out of range")
	}
	for field, mod := range map[string]func(*Limits){
		"memory_mib":   func(l *Limits) { l.MemoryMiB = 257 },
		"timeout_s":    func(l *Limits) { l.TimeoutS = 0 },
		"interval_s":   func(l *Limits) { l.IntervalS = 5 },
		"http_cap_mib": func(l *Limits) { l.HTTPCapMiB = 17 },
	} {
		l := DefaultLimits()
		mod(&l)
		if got, ok := l.Check(); ok || got != field {
			t.Errorf("%s: %q %v", field, got, ok)
		}
	}
	d := DefaultLimits()
	if d.MemoryMiB != 64 || d.TimeoutS != 30 || d.IntervalS != 60 || d.HTTPCapMiB != 4 {
		t.Fatalf("the ADR's defaults changed: %+v", d)
	}
}

func TestCanonicalHost(t *testing.T) {
	for in, want := range map[string]string{
		"https://PVE.example.com:8006/api2": "pve.example.com:8006",
		"https://pve.example.com":           "pve.example.com:443",
		"http://pve.example.com/x":          "pve.example.com:80",
		"ftp://x.example.com":               "",
		"not a url":                         "",
	} {
		if got := CanonicalHost(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"pve.example.com:8006":          "pve.example.com:8006",
		"PVE.example.com":               "pve.example.com:443",
		"https://pve.example.com:8443/": "pve.example.com:8443",
		"":                              "",
	} {
		if got := NormalizeApproved(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
