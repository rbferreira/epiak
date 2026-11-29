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
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// A guest already stopped when the reader met it, and not starting at boot, is in maintenance; one
// stopped though it starts at boot, or that ran and stopped, is a problem (spec 005, R10, T041).
func TestStoppedGuestsOnPurposeAreInMaintenance(t *testing.T) {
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
	at := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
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
			{ID: "qemu/102", Type: "qemu", Node: "pve1", Name: "win11", Status: "stopped"},
			{ID: "lxc/103", Type: "lxc", Node: "pve1", Name: "dns", Status: "stopped"},
			{ID: "lxc/104", Type: "lxc", Node: "pve1", Name: "web", Status: "running"},
		},
		Slow: &proxmox.Slow{At: at, OnBoot: map[string]bool{"lxc/103": true, "lxc/104": true}},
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
	if err := sync(ctx, "lab", snap); err != nil {
		t.Fatal(err)
	}

	if !stopped.Active("host:win11", at) || reports["host:win11"] != "ok" {
		t.Errorf("win11, stopped on purpose: maintenance %v, reported %q", stopped.Active("host:win11", at), reports["host:win11"])
	}
	if stopped.Active("host:dns", at) || reports["host:dns"] != "@proxmox_stopped" {
		t.Errorf("dns starts at boot: maintenance %v, reported %q", stopped.Active("host:dns", at), reports["host:dns"])
	}
	if stopped.Active("host:web", at) {
		t.Error("a running guest is not in maintenance")
	}
	if stopped.Active("host:win11", at.Add(stoppedFor)) {
		t.Error("a read no newer one followed holds the guest in maintenance forever")
	}
	if !(maintenances{stopped}).Active("host:win11", at) {
		t.Error("the engine's maintenance does not include the stopped guests")
	}

	// Started: out of maintenance at the next read.
	snap.Guests[0].Status = "running"
	if err := sync(ctx, "lab", snap); err != nil {
		t.Fatal(err)
	}
	if stopped.Active("host:win11", at) {
		t.Error("win11 runs and is still in maintenance")
	}

	// Stopped after running, by mistake or not: heard, not in maintenance (T041).
	snap.Guests[0].Status = "stopped"
	if err := sync(ctx, "lab", snap); err != nil {
		t.Fatal(err)
	}
	if stopped.Active("host:win11", at) || reports["host:win11"] != "@proxmox_stopped_ran" {
		t.Errorf("win11 ran and stopped: maintenance %v, reported %q", stopped.Active("host:win11", at), reports["host:win11"])
	}
}

// A guest whose state comes from the cluster waits two reads after its node is back; a guest with
// a ping, and the node itself, keep their own times (T043).
func TestClusterMembersWaitTwoReadsAfterTheirNode(t *testing.T) {
	nodes := []inventory.Node{
		{Key: "host:pve1"},
		{Key: "host:dns", Parents: []string{"host:pve1", proxmox.Key("lab")}},
		{Key: "host:web", Parents: []string{"host:pve1"}, ConfirmS: 60},
	}
	releaseAfterReads(nodes, map[string]int64{proxmox.Key("lab"): 120})
	if nodes[1].ReleaseS != 120 || nodes[0].ReleaseS != 0 || nodes[2].ReleaseS != 0 {
		t.Errorf("release times: %+v", nodes)
	}
}
