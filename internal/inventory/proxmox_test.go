// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func addCluster(t *testing.T, s *Store, name string) {
	t.Helper()
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
			VALUES (?, 'https://192.0.2.10:8006', 'epiak@pve!monitor', x'00', '', '')`, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func syncLab(t *testing.T, s *Store, members ...ProxmoxMember) ProxmoxChanges {
	t.Helper()
	ch, err := s.SyncProxmox(ctx, "lab", members)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return ch
}

func host(t *testing.T, s *Store, name string) Host {
	t.Helper()
	h, err := s.GetHost(ctx, name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return h
}

var (
	pve1  = ProxmoxMember{ID: "node/pve1", Name: "pve1", Address: "192.0.2.1", Running: true}
	pve2  = ProxmoxMember{ID: "node/pve2", Name: "pve2", Address: "192.0.2.2", Running: true}
	web   = ProxmoxMember{ID: "lxc/101", Name: "Web", Address: "192.0.2.101", Node: "node/pve1", Running: true}
	quiet = ProxmoxMember{ID: "qemu/102", Name: "Win11 Pro", Node: "node/pve1"} // no address: the cluster's state
)

func TestSyncProxmoxCreatesHosts(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	ch := syncLab(t, s, pve1, web, quiet)
	if want := []string{"pve1", "web", "win11-pro"}; !slices.Equal(ch.Added, want) {
		t.Fatalf("added %v, want %v", ch.Added, want)
	}
	w := host(t, s, "web")
	if w.Address != "192.0.2.101" || w.HostCheck == nil || !slices.Equal(w.DependsOn, []string{"pve1"}) {
		t.Fatalf("web: %+v", w)
	}
	if w.Proxmox == nil || *w.Proxmox != (ProxmoxLink{Cluster: "lab", ID: "lxc/101", Created: true}) {
		t.Fatalf("web link: %+v", w.Proxmox)
	}
	q := host(t, s, "win11-pro")
	if q.HostCheck != nil || q.Address != "win11-pro" {
		t.Fatalf("a guest without an address has no ping and its name as address: %+v", q)
	}
	if !slices.Equal(ch.ClusterState, []string{"qemu/102"}) || ch.Hosts["lxc/101"] != "web" {
		t.Fatalf("cluster state %v, hosts %v", ch.ClusterState, ch.Hosts)
	}
	// Its state comes from the reader: a dead API is one incident, the reader's.
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Key == "host:win11-pro" && !slices.Contains(n.Parents, "proxmox:lab") {
			t.Fatalf("parents %v, want the reader among them", n.Parents)
		}
		if n.Key == "host:web" && slices.Contains(n.Parents, "proxmox:lab") {
			t.Fatalf("a pinged guest keeps its own state: parents %v", n.Parents)
		}
	}
	// A second read with nothing new changes nothing, not even versions.
	if ch := syncLab(t, s, pve1, web, quiet); !ch.Empty() {
		t.Fatalf("second read changed %+v", ch)
	}
	if host(t, s, "web").Version != w.Version {
		t.Fatal("version moved without a change")
	}
}

// The first read of a cluster creates its hosts without reading the whole dependency graph for
// each: once, for the guests' dependency on their node (#498).
func TestSyncProxmoxLoadsTheGraphOnce(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	members := []ProxmoxMember{pve1}
	for i := range 20 {
		members = append(members, ProxmoxMember{ID: fmt.Sprintf("lxc/%d", 200+i), Name: fmt.Sprintf("ct%d", i),
			Address: fmt.Sprintf("192.0.2.%d", 100+i), Node: "node/pve1", Running: true})
	}
	before := depGraphLoads.Load()
	if ch := syncLab(t, s, members...); len(ch.Added) != 21 {
		t.Fatalf("added %v", ch.Added)
	}
	if n := depGraphLoads.Load() - before; n != 1 {
		t.Errorf("the graph was loaded %d times for 21 hosts, want once", n)
	}
	if h := host(t, s, "ct7"); !slices.Equal(h.DependsOn, []string{"pve1"}) {
		t.Errorf("ct7 depends on %v", h.DependsOn)
	}
}

func TestSyncProxmoxAdoptsByNameOrAddress(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	// Added by hand on 2026-10-17: the node by its name, the VM by its address under another name.
	if _, err := s.CreateHost(ctx, Host{Name: "pve1", Address: "192.0.2.1"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateHost(ctx, Host{Name: "coolify", Address: "192.0.2.212", Labels: map[string]string{"team": "ops"}}, true); err != nil {
		t.Fatal(err)
	}
	vm := ProxmoxMember{ID: "qemu/104", Name: "Cooolify", Address: "192.0.2.212", Node: "node/pve1"}
	ch := syncLab(t, s, pve1, vm)
	if !slices.Equal(ch.Adopted, []string{"coolify", "pve1"}) || len(ch.Added) != 0 {
		t.Fatalf("adopted %v, added %v", ch.Adopted, ch.Added)
	}
	c := host(t, s, "coolify")
	if c.Proxmox == nil || c.Proxmox.Created || c.Labels["team"] != "ops" || c.HostCheck == nil {
		t.Fatalf("an adopted host keeps what it had: %+v", c)
	}
	if !slices.Equal(c.DependsOn, []string{"pve1"}) {
		t.Fatalf("depends on %v", c.DependsOn)
	}
	// It leaves the cluster: an adopted host stays, unlinked.
	ch = syncLab(t, s, pve1)
	if !slices.Equal(ch.Unlinked, []string{"coolify"}) || host(t, s, "coolify").Proxmox != nil {
		t.Fatalf("unlinked %v", ch.Unlinked)
	}
}

func TestSyncProxmoxFollowsAMigration(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, pve2, web)
	mustHost(t, s, "nas")
	w := host(t, s, "web")
	w.DependsOn = append(w.DependsOn, "nas") // the administrator's
	if _, err := s.UpdateHost(ctx, w); err != nil {
		t.Fatal(err)
	}
	moved := web
	moved.Node = "node/pve2"
	ch := syncLab(t, s, pve1, pve2, moved)
	if !slices.Equal(ch.Moved, []string{"web: pve1 → pve2"}) {
		t.Fatalf("moved %v", ch.Moved)
	}
	if got := host(t, s, "web").DependsOn; !slices.Equal(got, []string{"nas", "pve2"}) {
		t.Fatalf("depends on %v, want the administrator's nas kept and pve1 replaced", got)
	}
}

func TestSyncProxmoxRemovesWhatItCreated(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, web, quiet)
	ch := syncLab(t, s, pve1, web)
	if !slices.Equal(ch.Removed, []string{"win11-pro"}) {
		t.Fatalf("removed %v", ch.Removed)
	}
	if _, err := s.GetHost(ctx, "win11-pro"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want it gone", err)
	}
}

func TestSyncProxmoxNames(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	// A host of its own, linked to nothing, with another address.
	if _, err := s.CreateHost(ctx, Host{Name: "db", Address: "192.0.2.50"}, true); err != nil {
		t.Fatal(err)
	}
	a := ProxmoxMember{ID: "lxc/104", Name: "app", Address: "192.0.2.104", Node: "node/pve1", Running: true}
	b := ProxmoxMember{ID: "lxc/105", Name: "app", Address: "192.0.2.105", Node: "node/pve1", Running: true}
	ch := syncLab(t, s, pve1, a, b)
	if !slices.Equal(ch.Added, []string{"app-104", "app-105", "pve1"}) {
		t.Fatalf("added %v", ch.Added)
	}
	// A member whose name is a free host's is adopted, even with another address: names win.
	dbm := ProxmoxMember{ID: "lxc/106", Name: "DB", Address: "192.0.2.106", Node: "node/pve1"}
	if ch := syncLab(t, s, pve1, a, b, dbm); !slices.Equal(ch.Adopted, []string{"db"}) {
		t.Fatalf("adopted %v", ch.Adopted)
	}
	// A new guest with the address changed keeps its host and takes the address.
	a.Address = "192.0.2.204"
	if ch := syncLab(t, s, pve1, a, b, dbm); !slices.Equal(ch.Readdr, []string{"app-104"}) || host(t, s, "app-104").Address != "192.0.2.204" {
		t.Fatalf("readdressed %v", ch.Readdr)
	}
	if got := ProxmoxHostName("  ", "qemu/9161"); got != "qemu-9161" {
		t.Fatalf("an empty name: %q", got)
	}
}

// A guest stopped on purpose, with an address in its configuration, is not pinged: it would be
// "down" from its first minute. It is pinged once it runs (found adding the lab cluster, 2026-10-26).
func TestSyncProxmoxDoesNotPingAStoppedGuest(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	portal := ProxmoxMember{ID: "lxc/110", Name: "captive-portal", Address: "192.0.2.17", Node: "node/pve1"}
	ch := syncLab(t, s, pve1, portal)
	if h := host(t, s, "captive-portal"); h.HostCheck != nil || h.Address != "192.0.2.17" {
		t.Fatalf("stopped: %+v", h)
	}
	if !slices.Contains(ch.ClusterState, "lxc/110") {
		t.Fatalf("its state comes from the cluster: %v", ch.ClusterState)
	}
	portal.Running = true
	syncLab(t, s, pve1, portal)
	if h := host(t, s, "captive-portal"); h.HostCheck == nil {
		t.Fatalf("running, not pinged: %+v", h)
	}
}

// The reader remembers the guests it has seen running, across reads (T041).
func TestSyncProxmoxRemembersGuestsThatRan(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	if ch := syncLab(t, s, pve1, quiet); ch.Ran["qemu/102"] {
		t.Fatal("a guest never seen running counts as having run")
	}
	running := quiet
	running.Running = true
	if ch := syncLab(t, s, pve1, running); !ch.Ran["qemu/102"] {
		t.Fatal("a running guest is not marked as having run")
	}
	if ch := syncLab(t, s, pve1, quiet); !ch.Ran["qemu/102"] {
		t.Fatal("stopped again, the guest forgot it ran")
	}
}

func TestHostingChainWalksUp(t *testing.T) {
	parents := map[string]string{"app": "vm", "vm": "node", "loop-a": "loop-b", "loop-b": "loop-a", "self": "self"}
	for name, want := range map[string][]string{
		"app":    {"vm", "node"},
		"vm":     {"node"},
		"node":   nil,
		"nobody": nil,
		"loop-a": {"loop-b"},
		"self":   nil,
	} {
		if got := hostingChain(parents, name); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestHostedOnReadsTheProxmoxLinks(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, web, quiet)
	if got, err := s.HostedOn(ctx, "web"); err != nil || !slices.Equal(got, []string{"pve1"}) {
		t.Errorf("web: %v %v", got, err)
	}
	// What runs on a guest is one level further: a host that depends on the guest is not hosted by
	// it unless a reader said so, so only the guest's own chain counts here.
	if got, err := s.HostedOn(ctx, "pve1"); err != nil || len(got) != 0 {
		t.Errorf("a node runs on nothing: %v %v", got, err)
	}
	if got, err := s.HostedOn(ctx, "nobody"); err != nil || len(got) != 0 {
		t.Errorf("unknown: %v %v", got, err)
	}
}

// A host a reader removed takes its windows with it, and once the cache is read again a new host of
// the same name does not start in maintenance (the monitoring does the reading after every sync).
func TestReaderRemovalDropsWindowsFromTheCache(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, web)
	m := NewWindows(s, func() *time.Location { return time.UTC })
	if _, err := m.Create(ctx, Window{Object: "host:web", Kind: MaintSwitch, CreatedBy: "alexander"}); err != nil {
		t.Fatal(err)
	}
	if !m.Active("host:web", s.clock.Now()) {
		t.Fatal("the switch is not on")
	}
	syncLab(t, s, pve1) // the guest is gone
	syncLab(t, s, pve1, web)
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Active("host:web", s.clock.Now()) {
		t.Fatal("a new host of the same name starts in maintenance")
	}
}
