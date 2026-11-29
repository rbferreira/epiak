// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/plugin/plugintest"
	"github.com/rbferreira/epiak/internal/secrets"
)

// pluginSource is the API the example plugin reads; a scenario changes what it answers.
type pluginSource struct {
	mu       sync.Mutex
	scenario string
}

func (s *pluginSource) set(name string) {
	s.mu.Lock()
	s.scenario = name
	s.mu.Unlock()
}

func (s *pluginSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sc := s.scenario
	s.mu.Unlock()
	if sc == "down" {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	server, vm, app := "running", "running", "running"
	switch sc {
	case "app-fails":
		app = "failed"
	case "server-fails": // what runs on it fails with it
		server, vm, app = "failed", "failed", "failed"
	}
	_, _ = fmt.Fprintf(w, `{"items":[
		{"id":"srv-b","type":"server","name":"node-b","status":%q,"address":"192.0.2.12"},
		{"id":"vm-1","type":"vm","name":"web","status":%q,"host":"srv-b"},
		{"id":"app-1","type":"app","name":"shop","status":%q,"host":"srv-b"}]}`, server, vm, app)
}

// TestPluginEndToEnd runs the real host, with the example plugin built from the kit, through the
// seams the Proxmox VE and Coolify readers use (spec 067): objects become hosts, an existing host is
// adopted, a failing object is one incident with its dependents impacted, and a plugin that fails is
// an incident of its own.
func TestPluginEndToEnd(t *testing.T) {
	wasm := plugintest.Example(t)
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
	clk := clock.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	inv := inventory.New(d, clk, sealer)
	eng := incident.New(d, clk, log, nopNotifier{}, noMaintenance{})
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	src := &pluginSource{scenario: "healthy"}
	ts := httptest.NewServer(src)
	t.Cleanup(ts.Close)

	store := plugin.NewStore(d, clk, sealer, filepath.Join(dir, "plugins"), log)
	cfg, err := store.Install(ctx, wasm, nil, "lab", plugin.SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings = map[string]any{"url": ts.URL}
	cfg.ApprovedHosts = []string{plugin.CanonicalHost(ts.URL)}
	cfg.Acknowledged, cfg.Active = true, true
	if _, err := store.Update(ctx, cfg, map[string]string{"token": "t"}); err != nil {
		t.Fatal(err)
	}
	// A host Epiak already has for the server, without a ping: the plugin decides its state.
	if _, err := inv.CreateHost(ctx, inventory.Host{Name: "node-b", Address: "192.0.2.12"}, false); err != nil {
		t.Fatal(err)
	}

	var reads atomic.Int64
	m := plugin.NewManager(store, clk, log, plugin.Hooks{
		Sync: pluginSync(inv, &pveStopped{}, audit.New(d, clk), eng.Report, func() {}, log),
		Report: func(key string, failing bool, reason string, at time.Time) {
			eng.Report(key, failing, reason, at)
			reads.Add(1) // the last thing a read does
		}})
	reload := func() {
		t.Helper()
		nodes, err := inv.Nodes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, inventory.Node{Key: plugin.Key("lab"), Name: "lab", Severity: inventory.High,
			ConfirmS: inventory.DefaultConfirmS, Flapping: true, Reminders: true})
		releaseAfterReads(nodes, map[string]int64{plugin.Key("lab"): 120})
		if err := eng.Reload(ctx, nodes, incident.DefaultSettings); err != nil {
			t.Fatal(err)
		}
	}
	waitReads := func(n int64) {
		t.Helper()
		for i := 0; i < 3000 && reads.Load() < n; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if reads.Load() < n {
			t.Fatalf("waiting for read %d, have %d", n, reads.Load())
		}
	}
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)

	waitReads(1)
	reload()
	next := int64(1)
	step := func(scenario string) {
		t.Helper()
		src.set(scenario)
		next++
		clk.Advance(time.Minute)
		waitReads(next)
		eng.Tick(ctx)
	}
	roots := func() []string {
		var out []string
		for _, i := range eng.Open() {
			out = append(out, i.Root)
		}
		slices.Sort(out)
		return out
	}

	// Hosts: the server adopted, the others created and depending on it.
	h, err := inv.GetHost(ctx, "node-b")
	if err != nil || h.Plugin == nil || h.Plugin.Created || h.Plugin.ID != "srv-b" || h.Plugin.Plugin != "lab" {
		t.Fatalf("node-b was not adopted: %+v %v", h.Plugin, err)
	}
	if h.Owner() != "plugin" {
		t.Fatalf("a host a plugin reads takes its name from it: owner %q", h.Owner())
	}
	shop, err := inv.GetHost(ctx, "shop")
	if err != nil || shop.Plugin == nil || !shop.Plugin.Created || !slices.Equal(shop.DependsOn, []string{"node-b"}) {
		t.Fatalf("shop: %+v %v", shop, err)
	}
	if on, _ := inv.HostedOn(ctx, "shop"); !slices.Equal(on, []string{"node-b"}) {
		t.Fatalf("shop runs on %v", on)
	}
	if all, _ := inv.ListHosts(ctx); len(all) != 3 {
		t.Fatalf("%d hosts, want node-b, web and shop", len(all))
	}
	if got, err := store.Get(ctx, "lab"); err != nil || got.SecretsSet[0] != "token" {
		t.Fatalf("%+v %v", got, err)
	}

	step("healthy")
	step("healthy")
	if r := roots(); len(r) != 0 {
		t.Fatalf("healthy: incidents %v", r)
	}

	// An application fails: one incident once it has lasted; recovering closes it.
	step("app-fails")
	step("app-fails")
	if r := roots(); !slices.Equal(r, []string{"host:shop"}) {
		t.Fatalf("an app failed: incidents %v", r)
	}
	step("healthy")
	if r := roots(); len(r) != 0 {
		t.Fatalf("recovered: incidents %v", r)
	}

	// The server fails: one incident, its two objects impacted, not three.
	step("server-fails")
	step("server-fails")
	if r := roots(); !slices.Equal(r, []string{"host:node-b"}) {
		t.Fatalf("a server failed: incidents %v", r)
	}
	if n := eng.Open()[0].ImpactedCount; n != 2 {
		t.Errorf("impacted %d, want its 2 objects", n)
	}
	step("healthy")
	step("healthy")
	step("healthy")
	if r := roots(); len(r) != 0 {
		t.Fatalf("server back: incidents %v", r)
	}

	// The plugin itself fails (the API it reads is down): an incident of its own, and no host is
	// reported.
	for range 3 {
		step("down")
	}
	if r := roots(); !slices.Equal(r, []string{"plugin:lab"}) {
		t.Fatalf("the source is down: incidents %v", r)
	}
	if st := m.Status("lab"); st.Health != "down" || st.LastError == "" {
		t.Fatalf("status %+v", st)
	}
	for range 3 {
		step("healthy")
	}
	if r := roots(); len(r) != 0 {
		t.Fatalf("the source is back: incidents %v", r)
	}
	if st := m.Status("lab"); st.Health != "up" || st.Objects != 3 {
		t.Fatalf("status %+v", st)
	}

	// Removing the plugin removes the hosts it created and only unlinks the one it adopted.
	ch, err := inv.SyncPlugin(ctx, "lab", nil)
	if err != nil || !slices.Equal(ch.Removed, []string{"shop", "web"}) || !slices.Equal(ch.Unlinked, []string{"node-b"}) {
		t.Fatalf("%+v %v", ch, err)
	}
	if h, _ := inv.GetHost(ctx, "node-b"); h.Plugin != nil || len(h.DependsOn) != 0 {
		t.Fatalf("node-b after removal: %+v", h)
	}
}
