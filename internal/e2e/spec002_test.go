// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/locales"
)

// bot is a fake Telegram Bot API that records what Epiak sends.
type bot struct {
	mu    sync.Mutex
	calls []string
	next  int64
}

func (b *bot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	b.mu.Lock()
	defer b.mu.Unlock()
	if method == "getUpdates" {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		return
	}
	call := method
	if rp, ok := in["reply_parameters"]; ok && rp != nil {
		call += ":reply"
	}
	text, _ := in["text"].(string)
	first, _, _ := strings.Cut(text, "\n")
	b.calls = append(b.calls, call+" "+first)
	b.next++
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": b.next}})
}

func (b *bot) sent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

type spec002 struct {
	t      *testing.T
	clk    *clock.Fake
	inv    *inventory.Store
	win    *inventory.Windows
	engine *incident.Engine
	notify *notify.Service
	bot    *bot
}

func newSpec002(t *testing.T) *spec002 {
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
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 10, 14, 3, 0, 0, 0, time.UTC))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := &bot{}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	inv := inventory.New(d, clk, sealer)
	win := inventory.NewWindows(inv, func() *time.Location { return time.UTC })
	chans := notify.NewStore(d, clk, sealer)
	svc := &notify.Service{Store: chans, DB: d, Clock: clk, Log: log, TelegramAPI: srv.URL,
		Renderer: &notify.Renderer{Catalog: cat, Version: "test", Location: func() *time.Location { return time.UTC },
			BaseURL: func() string { return "https://epiak.example.com" }}}
	eng := incident.New(d, clk, log, svc, win)
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := chans.Create(ctx, notify.Channel{Name: "ops", Kind: notify.Telegram, ChatID: "4242", Language: "en", Enabled: true},
		"123456:abcdefghijklmnopqrstuvwxyz0123"); err != nil {
		t.Fatal(err)
	}
	return &spec002{t: t, clk: clk, inv: inv, win: win, engine: eng, notify: svc, bot: b}
}

func (s *spec002) reload() {
	s.t.Helper()
	nodes, err := s.inv.Nodes(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.engine.Reload(context.Background(), nodes, incident.DefaultSettings); err != nil {
		s.t.Fatal(err)
	}
}

// run reports keys as failing or not every 10 s for d, ticking the engine and delivering what is
// due, as the running server would.
func (s *spec002) run(d time.Duration, failing bool, keys ...string) {
	s.t.Helper()
	ctx := context.Background()
	for elapsed := time.Duration(0); elapsed < d; elapsed += 10 * time.Second {
		s.clk.Advance(10 * time.Second)
		for _, k := range keys {
			s.engine.Report(k, failing, "no reply to ping", s.clk.Now())
		}
		s.engine.Tick(ctx)
		chans, _ := s.notify.Store.Enabled(ctx)
		for _, ch := range chans {
			if _, err := s.notify.Drain(ctx, ch); err != nil {
				s.t.Fatal(err)
			}
		}
	}
}

// TestHostOutageIsOneConversation is SC-002 end to end: a host with 3 checks and 7 dependent
// hosts goes down and comes back: one incident, one opening message, one edit and one reply.
func TestHostOutageIsOneConversation(t *testing.T) {
	s := newSpec002(t)
	ctx := context.Background()
	if _, err := s.inv.CreateHost(ctx, inventory.Host{Name: "pve1", Address: "192.0.2.1"}, true); err != nil {
		t.Fatal(err)
	}
	keys := []string{"host:pve1"}
	for i := 1; i <= 3; i++ {
		c, err := s.inv.CreateCheck(ctx, inventory.Check{Host: "pve1", Name: fmt.Sprintf("svc%d", i), Type: inventory.TypeTCP,
			Params: inventory.Params{Port: 8000 + i}, ConfirmS: 60, Flapping: true, Reminders: true, Enabled: true}, "")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, c.Key())
	}
	for i := 1; i <= 7; i++ {
		if _, err := s.inv.CreateHost(ctx, inventory.Host{Name: fmt.Sprintf("guest%d", i), Address: fmt.Sprintf("192.0.2.%d", 10+i),
			DependsOn: []string{"pve1"}}, true); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, fmt.Sprintf("host:guest%d", i))
	}
	s.reload()
	s.run(30*time.Second, false, keys...)
	s.run(3*time.Minute, true, keys...)
	open := s.engine.Open()
	if len(open) != 1 || open[0].ImpactedCount != 10 {
		t.Fatalf("open incidents: %+v", open)
	}
	if got := s.bot.sent(); len(got) != 1 || got[0] != "sendMessage 🔴 The host pve1 is down · +10 affected" {
		t.Fatalf("after the outage: %q", got)
	}
	s.run(time.Minute, false, keys...)
	got := s.bot.sent()
	if len(got) != 3 || !strings.HasPrefix(got[1], "editMessageText ✅ The host pve1 answers again") ||
		!strings.HasPrefix(got[2], "sendMessage:reply ✅ The host pve1 answers again") {
		t.Fatalf("after the recovery: %q", got)
	}
	if open := s.engine.Open(); len(open) != 0 {
		t.Errorf("still open: %+v", open)
	}
}

// TestMaintenanceIsSilent walks Story 4 end to end: nothing is sent during the window; a problem
// still there when it ends is sent once.
func TestMaintenanceIsSilent(t *testing.T) {
	s := newSpec002(t)
	ctx := context.Background()
	if _, err := s.inv.CreateHost(ctx, inventory.Host{Name: "pve1", Address: "192.0.2.1"}, true); err != nil {
		t.Fatal(err)
	}
	s.reload()
	m, err := s.win.Create(ctx, inventory.Window{Object: "host:pve1", Kind: inventory.MaintSwitch, CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s.run(5*time.Minute, true, "host:pve1")
	if got := s.bot.sent(); len(got) != 0 {
		t.Fatalf("sent during maintenance: %q", got)
	}
	end := s.clk.Now()
	m.EndsAt = &end
	if _, err := s.win.Update(ctx, m); err != nil {
		t.Fatal(err)
	}
	s.run(30*time.Second, true, "host:pve1")
	if got := s.bot.sent(); len(got) != 1 || !strings.HasPrefix(got[0], "sendMessage 🔴 The host pve1 is down") {
		t.Fatalf("after the window: %q", got)
	}
}
