// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"github.com/rbferreira/epiak/bench/coolifysim/sim"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/store"
)

type nopNotifier struct{}

func (nopNotifier) Enqueue(context.Context, *sql.Tx, string, incident.Snapshot) error { return nil }
func (nopNotifier) Committed()                                                        {}

type noMaintenance struct{}

func (noMaintenance) Active(string, time.Time) bool { return false }

type nullSink struct{}

func (nullSink) Appender(context.Context) store.Appender { return nullApp{} }

type nullApp struct{}

func (nullApp) Append(uint64, labels.Labels, int64, float64) (uint64, error) { return 0, nil }
func (nullApp) Commit() error                                                { return nil }
func (nullApp) Rollback() error                                              { return nil }

// TestCoolifyEndToEnd runs the real reader against the simulator through the scenarios (spec 012,
// SC-002): an application that exits opens one incident and recovering closes it, one never seen
// running stays quiet, an unreachable server is one incident for everything on it, and an API that
// does not answer is the instance's own.
func TestCoolifyEndToEnd(t *testing.T) {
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
	clk := clock.NewFake(time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	inv := inventory.New(d, clk, sealer)
	eng := incident.New(d, clk, log, nopNotifier{}, noMaintenance{})
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s := sim.New()
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	st := coolify.NewStore(d, clk, sealer)
	if _, err := st.Create(ctx, coolify.InstanceConfig{Name: "lab", URL: ts.URL, IntervalS: 60, Enabled: true}, sim.Token); err != nil {
		t.Fatal(err)
	}
	// A host Epiak already has for a Coolify server, without a ping: Coolify decides its state.
	if _, err := inv.CreateHost(ctx, inventory.Host{Name: "node-b", Address: "192.0.2.12"}, false); err != nil {
		t.Fatal(err)
	}

	hosts := &coolHosts{inv: inv}
	var reads atomic.Int64
	m := coolify.NewManager(st, nullSink{}, clk, log, coolify.Hooks{HostOf: hosts.hostOf,
		Sync: coolifySync(inv, hosts, audit.New(d, clk), eng.Report, func() {}, log),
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
		nodes = append(nodes, inventory.Node{Key: coolify.Key("lab"), Name: "lab", Severity: inventory.High,
			ConfirmS: inventory.DefaultConfirmS, Flapping: true, Reminders: true})
		releaseAfterReads(nodes, map[string]int64{coolify.Key("lab"): 120})
		if err := eng.Reload(ctx, nodes, incident.DefaultSettings); err != nil {
			t.Fatal(err)
		}
		if err := hosts.refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	waitReads := func(n int64) {
		t.Helper()
		for i := 0; i < 1000 && reads.Load() < n; i++ {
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

	// The first read creates and adopts the hosts; the engine learns them, and the next reads count.
	waitReads(1)
	reload()
	next := int64(1)
	step := func(scenario string) {
		t.Helper()
		if err := s.Scenario(scenario); err != nil {
			t.Fatal(err)
		}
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

	h, err := inv.GetHost(ctx, "node-b")
	if err != nil || h.Coolify == nil || h.Coolify.Created || h.Coolify.ID != "server/srv-b" {
		t.Fatalf("node-b was not adopted: %+v %v", h.Coolify, err)
	}
	web, err := inv.GetHost(ctx, "shop-web")
	if err != nil || web.Coolify == nil || !web.Coolify.Created || !slices.Equal(web.DependsOn, []string{"node-b"}) {
		t.Fatalf("shop-web: %+v %v", web, err)
	}
	if all, _ := inv.ListHosts(ctx); len(all) != 3+8+0 { // 3 servers, 8 resources (the unknown type is not one); node-b is one of the 3
		t.Fatalf("%d hosts", len(all))
	}

	step(sim.Healthy)
	step(sim.Healthy)
	if r := roots(); len(r) != 0 {
		t.Fatalf("healthy, and old-demo never ran: incidents %v", r)
	}

	// An application exits, and one incident opens once it has lasted.
	step(sim.AppExits)
	step(sim.AppExits)
	if r := roots(); !slices.Equal(r, []string{"host:shop-web"}) {
		t.Fatalf("an app exited: incidents %v", r)
	}
	if got := eng.Open()[0].Reason; got != "@coolify_status|exited:unhealthy" {
		t.Errorf("reason %q", got)
	}
	step(sim.Healthy)
	if r := roots(); len(r) != 0 {
		t.Fatalf("recovered: incidents %v", r)
	}

	// A server Coolify cannot reach: one incident, with its resources impacted, not five.
	step(sim.ServerUnreachable)
	step(sim.ServerUnreachable)
	if r := roots(); !slices.Equal(r, []string{"host:node-b"}) {
		t.Fatalf("a server unreachable: incidents %v", r)
	}
	if n := eng.Open()[0].ImpactedCount; n != 3 {
		t.Errorf("impacted %d, want its 3 resources", n)
	}
	step(sim.Healthy)
	step(sim.Healthy)
	step(sim.Healthy)
	if r := roots(); len(r) != 0 {
		t.Fatalf("server back: incidents %v", r)
	}

	// An API that does not answer is the instance's incident, and no host is reported.
	for range 3 {
		step(sim.APIDown)
	}
	if r := roots(); !slices.Equal(r, []string{"coolify:lab"}) {
		t.Fatalf("API down: incidents %v", r)
	}
	for range 3 {
		step(sim.Healthy)
	}
	if r := roots(); len(r) != 0 {
		t.Fatalf("API back: incidents %v", r)
	}
	if n := s.NonGET(); len(n) != 0 {
		t.Fatalf("the reader sent %v", n)
	}
}
