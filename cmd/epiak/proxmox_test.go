// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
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

	// A token that lost its rights reads the node and no guest: nothing is deleted (#364).
	empty := *snap
	empty.Guests = nil
	if err := sync(ctx, "lab", &empty); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"win11", "dns", "web"} {
		if _, err := inv.GetHost(ctx, h); err != nil {
			t.Errorf("%s after a read without guests: %v", h, err)
		}
	}
	// A token that lost its rights on the nodes reads guests and no node: the node stays too.
	noNodes := *snap
	noNodes.Nodes = nil
	if err := sync(ctx, "lab", &noNodes); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.GetHost(ctx, "pve1"); err != nil {
		t.Errorf("the node after a read without nodes: %v", err)
	}
	// A read that has guests again but not one of them removes that one, after three such reads.
	fewer := *snap
	fewer.Guests = snap.Guests[1:]
	for i := range leaveAfter {
		if err := sync(ctx, "lab", &fewer); err != nil {
			t.Fatal(err)
		}
		// While it waits to be let go it is quiet: a guest destroyed on purpose must not alert.
		if _, err := inv.GetHost(ctx, "win11"); err == nil && !stopped.Active("host:win11", at) {
			t.Errorf("read %d without win11: the host stays and is not quiet", i+1)
		}
	}
	if _, err := inv.GetHost(ctx, "win11"); err == nil {
		t.Error("a guest gone from a full read was kept")
	}
}

func TestEmptied(t *testing.T) {
	known := map[string]string{"node/pve1": "pve1", "qemu/102": "win11"}
	for _, c := range []struct {
		machines, others int
		want             bool
	}{{1, 1, false}, {1, 0, true}, {0, 1, true}, {2, 3, false}} {
		if got := emptied(known, "node/", c.machines, c.others); got != c.want {
			t.Errorf("emptied(%d nodes, %d guests) = %v", c.machines, c.others, got)
		}
	}
	if emptied(map[string]string{"node/pve1": "pve1"}, "node/", 1, 0) {
		t.Error("a cluster with no guest yet reads no guest: that is not a loss")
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

// Spec 101, FR-013 and acceptance 7: a guest not set to start at boot, stopped after its node
// restarted, is a guest that is off normally, on any day; one set to start at boot is a loss; one
// stopped by hand while its node keeps running is heard as today.
func TestGuestLeftOffByItsNodeRestart(t *testing.T) {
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
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(at)
	inv := inventory.New(database, clk, sealer)
	if err := database.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES ('lab', 'https://192.0.2.10:8006', 'epiak@pve!monitor', x'00', '', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	snap := &proxmox.Snapshot{At: at,
		Cluster: proxmox.Cluster{NodeIPs: map[string]string{"pve1": "192.0.2.1"}},
		Nodes:   []proxmox.Resource{{ID: "node/pve1", Type: "node", Node: "pve1", Status: "online", Uptime: (10 * day).Seconds()}},
		Guests: []proxmox.Resource{
			{ID: "lxc/101", Type: "lxc", Node: "pve1", Name: "lab1", Status: "running"},
			{ID: "lxc/102", Type: "lxc", Node: "pve1", Name: "dns", Status: "running"},
			{ID: "lxc/103", Type: "lxc", Node: "pve1", Name: "notes", Status: "running"},
			{ID: "lxc/104", Type: "lxc", Node: "pve1", Name: "media1", Status: "running"},
		},
		Slow: &proxmox.Slow{At: at, OnBoot: map[string]bool{"lxc/101": false, "lxc/102": true, "lxc/103": false}}, // media1's was not read
	}
	reports := map[string]string{}
	report := func(key string, failing bool, reason string, _ time.Time) {
		reports[key] = "ok"
		if failing {
			reports[key] = reason
		}
	}
	var left []string
	stopped := &pveStopped{knownSince: at.Add(-time.Hour), leftOff: func(h string) { left = append(left, h) }}
	sync := proxmoxSync(inv, &pveHosts{inv: inv}, stopped, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	read := func(after time.Duration, uptime time.Duration, status map[string]string) {
		t.Helper()
		snap.At = at.Add(after)
		snap.Nodes[0].Uptime = uptime.Seconds()
		for i, g := range snap.Guests {
			if st, ok := status[g.Name]; ok {
				snap.Guests[i].Status = st
			}
		}
		if err := sync(ctx, "lab", snap); err != nil {
			t.Fatal(err)
		}
	}
	read(0, 10*day, nil) // all run: the reader has seen them

	// notes is stopped by hand while pve1 keeps running: heard as today.
	read(time.Hour, 10*day+time.Hour, map[string]string{"notes": "stopped"})
	if reports["host:notes"] != "@proxmox_stopped_ran" || stopped.Active("host:notes", snap.At) || len(left) != 0 {
		t.Errorf("stopped by hand: %q, maintenance %v, left off %v", reports["host:notes"], stopped.Active("host:notes", snap.At), left)
	}

	// pve1 restarts (by hand, Epiak running): lab1 does not start at boot and stays off normally;
	// dns starts at boot and is a loss; media1's setting was not read, so today's rule applies.
	read(2*time.Hour, time.Minute, map[string]string{"lab1": "stopped", "dns": "stopped", "media1": "stopped"})
	if reports["host:lab1"] != "ok" || !stopped.Active("host:lab1", snap.At) || strings.Join(left, ",") != "lab1,notes" {
		t.Errorf("left off by its node's restart: %q, maintenance %v, left off %v", reports["host:lab1"], stopped.Active("host:lab1", snap.At), left)
	}
	if reports["host:dns"] != "@proxmox_stopped" || reports["host:media1"] != "@proxmox_stopped_ran" {
		t.Errorf("dns %q, media1 %q", reports["host:dns"], reports["host:media1"])
	}
	// notes was stopped before the node restarted, and does not start at boot: off normally now,
	// and named with lab1.
	if reports["host:notes"] != "ok" {
		t.Errorf("notes after the restart: %q", reports["host:notes"])
	}

	// Later reads keep it off normally, and it is named once.
	read(2*time.Hour+time.Minute, 2*time.Minute, nil)
	if reports["host:lab1"] != "ok" || !stopped.Active("host:lab1", snap.At) || strings.Join(left, ",") != "lab1,notes" {
		t.Errorf("the read after: %q, maintenance %v, left off %v", reports["host:lab1"], stopped.Active("host:lab1", snap.At), left)
	}

	// Epiak restarts for a release hours later, the node still up since its restart: lab1 is still
	// off normally (what a new run knows is kept in the inventory, not in memory).
	release := &pveStopped{knownSince: at.Add(5 * time.Hour)}
	sync = proxmoxSync(inv, &pveHosts{inv: inv}, release, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	read(5*time.Hour+time.Minute, 3*time.Hour, nil)
	if reports["host:lab1"] != "ok" || !release.Active("host:lab1", snap.At) {
		t.Errorf("after a restart of Epiak: %q, maintenance %v", reports["host:lab1"], release.Active("host:lab1", snap.At))
	}

	// lab1 is started again, then a power cut: Epiak and pve1 come back together. A new run knows
	// only when the previous one was last alive; the node started after that.
	read(6*time.Hour, 4*time.Hour, map[string]string{"lab1": "running"})
	after := &pveStopped{knownSince: at.Add(7 * time.Hour)}
	sync = proxmoxSync(inv, &pveHosts{inv: inv}, after, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	read(7*time.Hour+7*time.Minute, 5*time.Minute, map[string]string{"lab1": "stopped"})
	if reports["host:lab1"] != "ok" || !after.Active("host:lab1", snap.At) {
		t.Errorf("after an outage: %q", reports["host:lab1"])
	}

	// lab1 runs again and is stopped while Epiak is away, the node up all along: heard as today.
	read(8*time.Hour, time.Hour, map[string]string{"lab1": "running"})
	again := &pveStopped{knownSince: at.Add(9 * time.Hour)}
	sync = proxmoxSync(inv, &pveHosts{inv: inv}, again, audit.New(database, clk), report, func() {},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	read(9*time.Hour+7*time.Minute, 2*time.Hour+7*time.Minute, map[string]string{"lab1": "stopped"})
	if reports["host:lab1"] != "@proxmox_stopped_ran" {
		t.Errorf("stopped while Epiak was away, the node kept running: %q", reports["host:lab1"])
	}
}
