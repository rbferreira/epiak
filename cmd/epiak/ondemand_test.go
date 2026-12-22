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
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Spec 020: "stopped is normal" for a machine that starts on demand. A guest that ran and stops
// opens an incident (T041) unless its host says stopped is normal; running, it is monitored as ever.
func TestStoppedIsNormalForAnOnDemandGuest(t *testing.T) {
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
	at := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(at)
	inv := inventory.New(database, clk, sealer)
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES ('lab', 'https://192.0.2.10:8006', 'epiak@pve!monitor', x'00', '', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	snap := &proxmox.Snapshot{At: at,
		Cluster: proxmox.Cluster{NodeIPs: map[string]string{"pve1": "192.0.2.1"}},
		Nodes:   []proxmox.Resource{{ID: "node/pve1", Type: "node", Node: "pve1", Status: "online"}},
		Guests: []proxmox.Resource{
			{ID: "qemu/102", Type: "qemu", Node: "pve1", Name: "demand", Status: "running"},
			{ID: "qemu/103", Type: "qemu", Node: "pve1", Name: "plain", Status: "running"},
		},
		Slow: &proxmox.Slow{At: at, OnBoot: map[string]bool{}},
	}
	reports := map[string]string{}
	report := func(key string, failing bool, reason string, _ time.Time) {
		if failing {
			reports[key] = reason
		} else {
			reports[key] = "ok"
		}
	}
	stopped := &pveStopped{}
	sync := proxmoxSync(inv, &pveHosts{inv: inv}, stopped, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := sync(ctx, "lab", snap); err != nil { // both run: the reader has seen them
		t.Fatal(err)
	}
	h, err := inv.GetHost(ctx, "demand")
	if err != nil {
		t.Fatal(err)
	}
	h.StoppedNormal = true
	if _, err := inv.UpdateHost(ctx, h); err != nil {
		t.Fatal(err)
	}

	snap.Guests[0].Status, snap.Guests[1].Status = "stopped", "stopped"
	if err := sync(ctx, "lab", snap); err != nil {
		t.Fatal(err)
	}
	if reports["host:plain"] != "@proxmox_stopped_ran" {
		t.Errorf("plain: %q", reports["host:plain"])
	}
	if !stopped.Muted("host:demand", at) || stopped.Muted("host:plain", at) {
		t.Errorf("muted: demand %v, plain %v", stopped.Muted("host:demand", at), stopped.Muted("host:plain", at))
	}
	if !stopped.Active("host:demand", at) {
		t.Error("a stopped on-demand guest is shown in maintenance")
	}
	// #254: the reader stops reading (a renewed certificate): the guest stays on demand until a
	// read finds it running, however long that takes.
	if !stopped.Muted("host:demand", at.Add(8*time.Hour)) || !stopped.Active("host:demand", at.Add(8*time.Hour)) {
		t.Error("an on-demand guest let go while its reader could not read")
	}
	if reports["host:demand"] != "ok" {
		t.Errorf("demand: the reader reported %q for a guest that is stopped on purpose", reports["host:demand"])
	}

	// It starts: no longer muted at the next read.
	snap.Guests[0].Status = "running"
	if err := sync(ctx, "lab", snap); err != nil {
		t.Fatal(err)
	}
	if stopped.Muted("host:demand", at) || stopped.Active("host:demand", at) {
		t.Error("a running guest is monitored as usual")
	}
}

// #254: a plugin's machine on demand (a UniFi AP started by hand) is muted while the plugin does not
// find it up, as an on-demand Proxmox guest is; up again, it is monitored as ever.
func TestOnDemandPluginMachineIsMuted(t *testing.T) {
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
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(at)
	inv := inventory.New(database, clk, sealer)
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, sha256, describe, created_at, updated_at)
			VALUES ('unifi', '1', '', '{}', '', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reports := map[string]string{}
	report := func(key string, failing bool, reason string, _ time.Time) {
		if failing {
			reports[key] = reason
		} else {
			reports[key] = "ok"
		}
	}
	stopped := &pveStopped{}
	sync := pluginSync(inv, stopped, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap := &plugin.Snapshot{At: at, Objects: []plugin.Object{
		{ID: "ap/1", Kind: plugin.KindDevice, Name: "demand", State: plugin.StateUp},
		{ID: "ap/2", Kind: plugin.KindDevice, Name: "plain", State: plugin.StateUp},
	}}
	if _, err := sync(ctx, "unifi", snap); err != nil {
		t.Fatal(err)
	}
	h, err := inv.GetHost(ctx, "demand")
	if err != nil {
		t.Fatal(err)
	}
	h.StoppedNormal = true
	if _, err := inv.UpdateHost(ctx, h); err != nil {
		t.Fatal(err)
	}

	snap.Objects[0].State, snap.Objects[1].State = plugin.StateDown, plugin.StateDown
	if _, err := sync(ctx, "unifi", snap); err != nil {
		t.Fatal(err)
	}
	if reports["host:plain"] != "@plugin_object_down" || reports["host:demand"] != "ok" {
		t.Errorf("reports: plain %q, demand %q", reports["host:plain"], reports["host:demand"])
	}
	if !stopped.Muted("host:demand", at) || stopped.Muted("host:plain", at) {
		t.Errorf("muted: demand %v, plain %v", stopped.Muted("host:demand", at), stopped.Muted("host:plain", at))
	}

	snap.Objects[0].State = plugin.StateUp
	if _, err := sync(ctx, "unifi", snap); err != nil {
		t.Fatal(err)
	}
	if stopped.Muted("host:demand", at) {
		t.Error("a machine the plugin finds up is monitored as usual")
	}
}

// A read that cannot tell the state of an object (unknown: a device mid-upgrade, a guest read late)
// does not clear a failure: the report of the last read that could tell stands.
func TestUnknownPluginObjectKeepsItsFailure(t *testing.T) {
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
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(at)
	inv := inventory.New(database, clk, sealer)
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, sha256, describe, created_at, updated_at)
			VALUES ('unifi', '1', '', '{}', '', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reports := map[string]string{}
	report := func(key string, failing bool, reason string, _ time.Time) {
		if failing {
			reports[key] = reason
		} else {
			reports[key] = "ok"
		}
	}
	sync := pluginSync(inv, &pveStopped{}, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap := &plugin.Snapshot{At: at, Objects: []plugin.Object{{ID: "ap/1", Kind: plugin.KindDevice, Name: "plain", State: plugin.StateDown}}}
	for _, state := range []string{plugin.StateDown, plugin.StateUnknown} {
		snap.Objects[0].State = state
		if _, err := sync(ctx, "unifi", snap); err != nil {
			t.Fatal(err)
		}
		if reports["host:plain"] != "@plugin_object_down" {
			t.Fatalf("after %s: report %q, want the failure to stand", state, reports["host:plain"])
		}
	}
	snap.Objects[0].State = plugin.StateUp
	if _, err := sync(ctx, "unifi", snap); err != nil {
		t.Fatal(err)
	}
	if reports["host:plain"] != "ok" {
		t.Fatalf("up: report %q", reports["host:plain"])
	}
}

// #259: a read vouches that a machine runs for a few minutes only; a reader that went silent says
// nothing, so an on-demand host that stops answering is taken as off.
func TestReadVouchesForARunningMachineBriefly(t *testing.T) {
	var stopped pveStopped
	at := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	stopped.set("lab", at, nil, nil, map[string]bool{"host:demand": true})
	if !stopped.Running("host:demand", at.Add(time.Minute)) || stopped.Running("host:other", at) {
		t.Fatal("a fresh read must vouch for what it saw running, and only that")
	}
	if stopped.Running("host:demand", at.Add(runningFor)) {
		t.Fatal("an old read vouched for a machine")
	}
}

// #364 for plugins: a discovery without a single object, while the inventory still follows some,
// changes nothing; the hosts the plugin made stay.
func TestEmptyPluginDiscoveryDeletesNothing(t *testing.T) {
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
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(at)
	inv := inventory.New(database, clk, sealer)
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, sha256, describe, created_at, updated_at)
			VALUES ('unifi', '1', '', '{}', '', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sync := pluginSync(inv, &pveStopped{}, audit.New(database, clk), func(string, bool, string, time.Time) {}, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	snap := &plugin.Snapshot{At: at, Objects: []plugin.Object{{ID: "ap/1", Kind: plugin.KindDevice, Name: "ap1", State: plugin.StateUp}}}
	if _, err := sync(ctx, "unifi", snap); err != nil {
		t.Fatal(err)
	}
	if _, err := sync(ctx, "unifi", &plugin.Snapshot{At: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.GetHost(ctx, "ap1"); err != nil {
		t.Fatalf("an empty discovery deleted the host: %v", err)
	}
}
