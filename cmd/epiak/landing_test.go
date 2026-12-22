// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/targets"
)

// TestLandingSoonAsksOncePerDelay: however often the checks say a landing changed, the engine is
// reloaded once per delay, and not at all before it.
func TestLandingSoonAsksOncePerDelay(t *testing.T) {
	old := landingDelay
	landingDelay = 50 * time.Millisecond
	t.Cleanup(func() { landingDelay = old })
	m := &monitoring{kick: make(chan struct{}, 1)}
	for range 5 {
		m.landingSoon()
	}
	select {
	case <-m.kick:
		t.Fatal("asked for an apply before the delay")
	default:
	}
	select {
	case <-m.kick:
	case <-time.After(2 * time.Second):
		t.Fatal("never asked for an apply")
	}
	time.Sleep(3 * landingDelay)
	select {
	case <-m.kick:
		t.Fatal("asked more than once for five changes")
	default:
	}
	// A later change is served again.
	m.landingSoon()
	select {
	case <-m.kick:
	case <-time.After(2 * time.Second):
		t.Fatal("a later change was not served")
	}
}

// monEnv is the monitoring's view of a fresh installation: the stores nodes reads, an engine, and
// two Proxmox VE clusters read through the address of one of their nodes.
type monEnv struct {
	db  *db.DB
	clk *clock.Fake
	inv *inventory.Store
	m   *monitoring
	eng *incident.Engine
}

func newMonEnv(t *testing.T) *monEnv {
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
	clk := clock.NewFake(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC))
	e := &monEnv{db: d, clk: clk, inv: inventory.New(d, clk, sealer)}
	e.m = &monitoring{inv: e.inv, targets: targets.New(d, clk, sealer), channels: notify.NewStore(d, clk, sealer),
		clusters: proxmox.NewStore(d, clk, sealer)}
	e.eng = incident.New(d, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), nopNotifier{}, noMaintenance{})
	if err := e.eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *monEnv) parents(t *testing.T, nodes []inventory.Node, key string) []string {
	t.Helper()
	for _, n := range nodes {
		if n.Key == key {
			return n.Parents
		}
	}
	t.Fatalf("no node %s", key)
	return nil
}

// A cluster's reader reads through the address of one node. When that node restarts with notice,
// the reader's failure is the restart's, held as the node's own: no "cluster unreachable", and the
// guests whose state comes from the reader are not listed under it (#650). A node whose own state
// comes from the reader does not become its parent: that would be a cycle.
func TestAReaderDependsOnTheNodeOfItsAddress(t *testing.T) {
	ctx := context.Background()
	e := newMonEnv(t)
	for _, c := range []proxmox.ClusterConfig{
		{Name: "lab", URL: "https://192.0.2.1:8006", TokenID: "epiak@pve!monitor", Enabled: true},
		{Name: "far", URL: "https://192.0.2.2:8006", TokenID: "epiak@pve!monitor", Enabled: true},
	} {
		if _, err := e.m.clusters.Create(ctx, c, "secret"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.inv.CreateHost(ctx, inventory.Host{Name: "pve1", Address: "192.0.2.1"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inv.CreateHost(ctx, inventory.Host{Name: "pve2", Address: "192.0.2.2"}, false); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Write(ctx, func(tx *sql.Tx) error { // pve2 has no ping: the far cluster's reader decides its state
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET proxmox_cluster_id = (SELECT id FROM proxmox_clusters WHERE name = 'far'),
			proxmox_id = 'node/pve2' WHERE name = 'pve2'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	nodes, err := e.m.nodes(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := e.parents(t, nodes, proxmox.Key("lab")); !slices.Contains(p, "host:pve1") {
		t.Errorf("the lab reader's parents are %v, want host:pve1 among them", p)
	}
	if p := e.parents(t, nodes, proxmox.Key("far")); slices.Contains(p, "host:pve2") {
		t.Errorf("the far reader's parents are %v: pve2 depends on it", p)
	}

	if err := e.eng.Reload(ctx, nodes, incident.DefaultSettings); err != nil {
		t.Fatal(err)
	}
	report := func(failing bool) {
		for _, k := range []string{"host:pve1", proxmox.Key("lab")} {
			e.eng.Report(k, failing, "test reason", e.clk.Now())
		}
		e.eng.Tick(ctx)
	}
	report(false)
	if !e.eng.Leaving("pve1", agentproto.LeaveReboot, e.clk.Now()) {
		t.Fatal("no restart window opened")
	}
	for range 18 { // three minutes away, under the ten a reboot may take
		e.clk.Advance(10 * time.Second)
		report(true)
	}
	if got, err := incident.List(ctx, e.db, incident.Filter{State: "all"}); err != nil || len(got) != 0 {
		t.Errorf("incidents during the node's restart: %+v %v", got, err)
	}
}
