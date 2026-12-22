// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

func absenceInventory(t *testing.T, insert string) (*inventory.Store, *audit.Log) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC))
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, insert)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return inventory.New(database, clk, sealer), audit.New(database, clk)
}

// A guest that one read lacks, as when it is restored over, keeps its host and checks: the host
// goes only after three reads in a row without it, and a read that has it starts the count again.
func TestProxmoxHostWaitsForThreeReadsWithoutItsGuest(t *testing.T) {
	ctx := context.Background()
	inv, au := absenceInventory(t, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
		VALUES ('lab', 'https://192.0.2.10:8006', 'epiak@pve!monitor', x'00', '', '')`)
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	read := func(guests ...proxmox.Resource) *proxmox.Snapshot {
		return &proxmox.Snapshot{At: at,
			Cluster: proxmox.Cluster{NodeIPs: map[string]string{"pve1": "192.0.2.1"}},
			Nodes:   []proxmox.Resource{{ID: "node/pve1", Type: "node", Node: "pve1", Status: "online"}},
			Guests:  guests}
	}
	web := proxmox.Resource{ID: "lxc/104", Type: "lxc", Node: "pve1", Name: "web", Status: "running"}
	dns := proxmox.Resource{ID: "lxc/103", Type: "lxc", Node: "pve1", Name: "dns", Status: "running"}
	sync := proxmoxSync(inv, &pveHosts{inv: inv}, &pveStopped{}, au, func(string, bool, string, time.Time) {}, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	run := func(s *proxmox.Snapshot) {
		t.Helper()
		if err := sync(ctx, "lab", s); err != nil {
			t.Fatal(err)
		}
	}
	has := func(name string) bool { _, err := inv.GetHost(ctx, name); return err == nil }

	run(read(web, dns))
	run(read(dns))
	run(read(dns))
	if !has("web") {
		t.Fatal("web was removed after two reads without it")
	}
	run(read(web, dns)) // back: the count starts again
	run(read(dns))
	run(read(dns))
	if !has("web") {
		t.Fatal("web was removed though a read had it between the absences")
	}
	run(read(dns))
	if has("web") {
		t.Fatal("web was kept after three reads in a row without it")
	}
	if !has("dns") {
		t.Fatal("dns was removed with it")
	}
}

// A Coolify read that skipped entries it did not understand is not believed about what is missing.
func TestCoolifyHostStaysWhileAReadSkipsEntries(t *testing.T) {
	ctx := context.Background()
	inv, au := absenceInventory(t, `INSERT INTO coolify_instances (name, url, secret, created_at, updated_at)
		VALUES ('lab', 'http://192.0.2.10:8000', x'00', '', '')`)
	srv := coolify.Server{UUID: "s1", Name: "node-b", IP: "192.0.2.12"}
	app := coolify.Resource{UUID: "a1", Name: "web", Kind: coolify.KindApplication, State: "running", ServerUUID: "s1"}
	svc := coolify.Resource{UUID: "v1", Name: "cache", Kind: coolify.KindService, State: "running", ServerUUID: "s1"}
	read := func(skipped int, rs ...coolify.Resource) *coolify.Snapshot {
		return &coolify.Snapshot{At: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			Servers: []coolify.Server{srv}, Resources: rs, Skipped: skipped}
	}
	sync := coolifySync(inv, &coolHosts{inv: inv}, au, func(string, bool, string, time.Time) {}, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	run := func(s *coolify.Snapshot) {
		t.Helper()
		if err := sync(ctx, "lab", s); err != nil {
			t.Fatal(err)
		}
	}
	has := func(name string) bool { _, err := inv.GetHost(ctx, name); return err == nil }

	run(read(0, app, svc))
	for range 6 {
		run(read(1, app))
	}
	if !has("cache") {
		t.Fatal("cache was removed by reads that skipped entries")
	}
	run(read(0, app))
	run(read(0, app))
	if !has("cache") {
		t.Fatal("cache was removed after two clean reads without it")
	}
	run(read(0, app))
	if has("cache") {
		t.Fatal("cache was kept after three clean reads without it")
	}
}

// A resource Coolify says is starting, as during a deploy, is neither failing nor recovered.
func TestCoolifyStartingIsNeitherFailingNorBack(t *testing.T) {
	ctx := context.Background()
	inv, au := absenceInventory(t, `INSERT INTO coolify_instances (name, url, secret, created_at, updated_at)
		VALUES ('lab', 'http://192.0.2.10:8000', x'00', '', '')`)
	reports := map[string][]bool{}
	sync := coolifySync(inv, &coolHosts{inv: inv}, au, func(key string, failing bool, _ string, _ time.Time) {
		reports[key] = append(reports[key], failing)
	}, func() {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := coolify.Server{UUID: "s1", Name: "node-b", IP: "192.0.2.12"}
	read := func(state string) {
		t.Helper()
		app := coolify.Resource{UUID: "a1", Name: "web", Kind: coolify.KindApplication, State: state, ServerUUID: "s1"}
		if err := sync(ctx, "lab", &coolify.Snapshot{At: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			Servers: []coolify.Server{srv}, Resources: []coolify.Resource{app}}); err != nil {
			t.Fatal(err)
		}
	}
	read("running")
	read("starting")
	read("starting")
	if got := reports["host:web"]; len(got) != 1 || got[0] {
		t.Fatalf("reports %v: starting should say nothing", got)
	}
	read("exited")
	if got := reports["host:web"]; len(got) != 2 || !got[1] {
		t.Fatalf("reports %v: exited after it ran is a failure", got)
	}
}
