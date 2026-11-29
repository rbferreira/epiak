// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package heartbeat

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/settings"
)

var ctx = context.Background()

// fixture is a sender over a real settings store, a fake clock and a test server that counts pings
// and answers with status.
type fixture struct {
	t      *testing.T
	clk    *clock.Fake
	store  *settings.Store
	sender *Sender
	hits   atomic.Int64
	status atomic.Int64
	alive  bool
	logs   *bytes.Buffer
	srv    *httptest.Server
}

func newFixture(t *testing.T) *fixture {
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
	f := &fixture{t: t, alive: true, logs: &bytes.Buffer{}}
	f.clk = clock.NewFake(time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC))
	f.store = settings.New(d, f.clk, sealer, filepath.Join(dir, "backups"))
	f.status.Store(http.StatusOK)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("User-Agent") != "Epiak" {
			t.Errorf("request %s, user agent %q", r.Method, r.Header.Get("User-Agent"))
		}
		w.WriteHeader(int(f.status.Load()))
	}))
	t.Cleanup(f.srv.Close)
	f.sender = &Sender{Store: f.store, Clock: f.clk, Alive: func(time.Time) bool { return f.alive },
		Log: slog.New(slog.NewTextHandler(f.logs, nil))}
	return f
}

// enable saves the heartbeat on, at interval seconds, to the test server's path ping/SECRET.
func (f *fixture) enable(interval int64) string {
	f.t.Helper()
	s, err := f.store.Get(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	s.HeartbeatEnabled, s.HeartbeatURL, s.HeartbeatIntervalS = true, f.srv.URL+"/ping/SECRET-TOKEN", interval
	if _, err := f.store.Update(ctx, s); err != nil {
		f.t.Fatal(err)
	}
	return s.HeartbeatURL
}

func TestOffSendsNothing(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 60; i++ {
		f.sender.Tick(ctx)
		f.clk.Advance(10 * time.Second)
	}
	if n := f.hits.Load(); n != 0 {
		t.Errorf("pings while off: %d", n)
	}
	st, err := f.sender.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Enabled || st.Configured || st.LastAt != nil {
		t.Errorf("status while off: %+v", st)
	}
}

func TestPingsEveryIntervalWhileAlive(t *testing.T) {
	f := newFixture(t)
	f.enable(60)
	f.sender.Tick(ctx) // the first ping follows the save at once
	if n := f.hits.Load(); n != 1 {
		t.Fatalf("first ping: %d", n)
	}
	f.clk.Advance(30 * time.Second)
	f.sender.Tick(ctx)
	if n := f.hits.Load(); n != 1 {
		t.Errorf("ping before the interval: %d", n)
	}
	f.clk.Advance(30 * time.Second)
	f.sender.Tick(ctx)
	if n := f.hits.Load(); n != 2 {
		t.Errorf("ping at the interval: %d", n)
	}
	st, _ := f.sender.Status(ctx)
	if st.LastOK == nil || !*st.LastOK || st.LastStatus == nil || *st.LastStatus != 200 || st.LastError != "" {
		t.Errorf("status after success: %+v", st)
	}
}

func TestSilentWhenEngineNotAlive(t *testing.T) {
	f := newFixture(t)
	f.enable(60)
	f.alive = false
	for i := 0; i < 10; i++ {
		f.clk.Advance(time.Minute)
		f.sender.Tick(ctx)
	}
	if n := f.hits.Load(); n != 0 {
		t.Fatalf("pings while the engine is not running: %d", n)
	}
	f.alive = true
	f.sender.Tick(ctx) // due at once when the engine comes back
	if n := f.hits.Load(); n != 1 {
		t.Errorf("ping after recovery: %d", n)
	}
}

func TestFailureIsShownAndLoggedWithoutTheAddress(t *testing.T) {
	f := newFixture(t)
	f.enable(60)
	f.status.Store(http.StatusInternalServerError)
	f.sender.Tick(ctx)
	st, _ := f.sender.Status(ctx)
	if st.LastOK == nil || *st.LastOK || st.LastStatus == nil || *st.LastStatus != 500 || st.LastError != "HTTP Internal Server Error" {
		t.Errorf("status after HTTP 500: %+v", st)
	}
	if !strings.Contains(f.logs.String(), "heartbeat failed") {
		t.Errorf("no log line for the failure: %s", f.logs.String())
	}
	if strings.Contains(f.logs.String(), "SECRET-TOKEN") {
		t.Errorf("the address reached the log: %s", f.logs.String())
	}
}

func TestRefusedConnectionIsAFailure(t *testing.T) {
	f := newFixture(t)
	f.enable(60)
	f.srv.Close()
	res := f.sender.Send(ctx, f.srv.URL+"/ping/SECRET-TOKEN")
	if res.OK || res.Status != 0 || res.Error == "" {
		t.Fatalf("result: %+v", res)
	}
	if strings.Contains(res.Error, "SECRET-TOKEN") || strings.Contains(res.Error, f.srv.URL) {
		t.Errorf("the error names the address: %q", res.Error)
	}
	st, _ := f.sender.Status(ctx)
	if st.LastOK == nil || *st.LastOK || st.LastStatus != nil {
		t.Errorf("status after refusal: %+v", st)
	}
}

func TestSendNowWorksWhileOff(t *testing.T) {
	f := newFixture(t)
	res := f.sender.Send(ctx, f.srv.URL+"/ping/SECRET-TOKEN")
	if !res.OK || res.Status != http.StatusOK || f.hits.Load() != 1 {
		t.Errorf("send now: %+v, pings %d", res, f.hits.Load())
	}
	st, _ := f.sender.Status(ctx)
	if st.Enabled || st.Configured || st.LastOK == nil || !*st.LastOK {
		t.Errorf("status: %+v", st)
	}
}

func TestHostOf(t *testing.T) {
	if got := hostOf("https://me:pw@hc.example.test:8443/ping/abc?x=1"); got != "https://hc.example.test:8443" {
		t.Errorf("hostOf: %q", got)
	}
}
