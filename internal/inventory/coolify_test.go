// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"slices"
	"testing"
)

func addInstance(t *testing.T, s *Store, name string) {
	t.Helper()
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO coolify_instances (name, url, secret, created_at, updated_at)
			VALUES (?, 'http://192.0.2.10:8000', x'00', '', '')`, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func syncCool(t *testing.T, s *Store, members ...CoolifyMember) CoolifyChanges {
	t.Helper()
	ch, err := s.SyncCoolify(ctx, "lab", members)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return ch
}

var (
	srvB   = CoolifyMember{ID: "server/b", Name: "node-b", Address: "192.0.2.12", Alive: true}
	srvOwn = CoolifyMember{ID: "server/own", Name: "local", Alive: true} // Coolify's own host: no usable address
	appWeb = CoolifyMember{ID: "application/w", Name: "Web", Server: "server/b", Alive: true}
	appOld = CoolifyMember{ID: "application/o", Name: "old", Server: "server/b"}
)

func TestSyncCoolifyCreatesHosts(t *testing.T) {
	s := newStore(t)
	addInstance(t, s, "lab")
	ch := syncCool(t, s, srvB, srvOwn, appWeb, appOld)
	if want := []string{"local", "node-b", "old", "web"}; !slices.Equal(ch.Added, want) {
		t.Fatalf("added %v, want %v", ch.Added, want)
	}
	b := host(t, s, "node-b")
	if b.Address != "192.0.2.12" || b.HostCheck == nil || b.Coolify == nil || *b.Coolify != (CoolifyLink{Instance: "lab", ID: "server/b", Created: true}) {
		t.Fatalf("node-b: %+v", b)
	}
	if l := host(t, s, "local"); l.HostCheck != nil || l.Address != "local" {
		t.Fatalf("a server with no usable address has no ping and its name as address: %+v", l)
	}
	w := host(t, s, "web")
	if w.HostCheck != nil || w.Address != "web" || !slices.Equal(w.DependsOn, []string{"node-b"}) {
		t.Fatalf("web: %+v", w)
	}
	// State comes from Coolify for the hosts no ping decides; the ones seen alive are marked.
	if want := []string{"application/o", "application/w", "server/own"}; !slices.Equal(ch.ClusterState, want) {
		t.Fatalf("cluster state %v, want %v", ch.ClusterState, want)
	}
	if !ch.Ran["application/w"] || ch.Ran["application/o"] {
		t.Fatalf("ran %v: old never ran", ch.Ran)
	}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Key == "host:web" && (!slices.Contains(n.Parents, "coolify:lab") || !slices.Contains(n.Parents, "host:node-b") || n.ConfirmS != DefaultConfirmS) {
			t.Fatalf("web node: %+v", n)
		}
		if n.Key == "host:node-b" && slices.Contains(n.Parents, "coolify:lab") {
			t.Fatalf("a host with a ping is decided by it, not by the reader: %+v", n)
		}
	}
	// A second read changes nothing; ran stays.
	ch = syncCool(t, s, srvB, srvOwn, appWeb, appOld)
	if !ch.Empty() {
		t.Fatalf("second read changed %+v", ch)
	}
	appOld.Alive = false
	appWeb2 := appWeb
	appWeb2.Alive = false
	if ch = syncCool(t, s, srvB, srvOwn, appWeb2, appOld); !ch.Ran["application/w"] {
		t.Fatalf("it ran, and stopped: %v", ch.Ran)
	}
}

// A server that is a host Epiak has, by name or by address, is that host; a resource named like a
// host is not (spec 012, FR-005).
func TestSyncCoolifyAdoptsServersNeverResources(t *testing.T) {
	s := newStore(t)
	addInstance(t, s, "lab")
	for _, h := range []Host{{Name: "node-b", Address: "192.0.2.12"}, {Name: "mine", Address: "192.0.2.13"}, {Name: "web", Address: "192.0.2.50"}} {
		if _, err := s.CreateHost(ctx, h, true); err != nil {
			t.Fatal(err)
		}
	}
	byAddr := CoolifyMember{ID: "server/c", Name: "other-name", Address: "192.0.2.13", Alive: true}
	ch := syncCool(t, s, srvB, byAddr, appWeb)
	if want := []string{"mine", "node-b"}; !slices.Equal(ch.Adopted, want) {
		t.Fatalf("adopted %v, want %v", ch.Adopted, want)
	}
	if want := []string{"web-application"}; !slices.Equal(ch.Added, want) {
		t.Fatalf("added %v: the application is not the host web", ch.Added)
	}
	if w := host(t, s, "web"); w.Coolify != nil || w.Address != "192.0.2.50" {
		t.Fatalf("the host web was touched: %+v", w)
	}
	b := host(t, s, "node-b")
	if b.Coolify == nil || b.Coolify.Created || b.HostCheck == nil {
		t.Fatalf("an adopted server keeps its checks: %+v", b)
	}
	if h := host(t, s, "web-application"); !slices.Equal(h.DependsOn, []string{"node-b"}) {
		t.Fatalf("web-application: %+v", h)
	}
	// Two resources with one name are both suffixed.
	a1 := CoolifyMember{ID: "application/aaaaaaaa11", Name: "api", Server: "server/b", Alive: true}
	a2 := CoolifyMember{ID: "service/bbbbbbbb22", Name: "api", Server: "server/b", Alive: true}
	ch = syncCool(t, s, srvB, byAddr, appWeb, a1, a2)
	if want := []string{"api-aaaaaaaa", "api-bbbbbbbb"}; !slices.Equal(ch.Added, want) {
		t.Fatalf("added %v, want %v", ch.Added, want)
	}
}

// A resource that moves to another server follows it; one that leaves is removed with the host the
// reader made; a server that leaves is unlinked, its host kept.
func TestSyncCoolifyFollowsTheInstance(t *testing.T) {
	s := newStore(t)
	addInstance(t, s, "lab")
	if _, err := s.CreateHost(ctx, Host{Name: "node-b", Address: "192.0.2.12"}, true); err != nil {
		t.Fatal(err)
	}
	srvC := CoolifyMember{ID: "server/c", Name: "node-c", Address: "192.0.2.13", Alive: true}
	syncCool(t, s, srvB, srvC, appWeb)
	moved := appWeb
	moved.Server = "server/c"
	ch := syncCool(t, s, srvB, srvC, moved)
	if want := []string{"web: node-b → node-c"}; !slices.Equal(ch.Moved, want) {
		t.Fatalf("moved %v, want %v", ch.Moved, want)
	}
	if w := host(t, s, "web"); !slices.Equal(w.DependsOn, []string{"node-c"}) {
		t.Fatalf("web depends on %v", w.DependsOn)
	}
	ch = syncCool(t, s, srvB, srvC)
	if !slices.Equal(ch.Removed, []string{"web"}) {
		t.Fatalf("removed %v", ch.Removed)
	}
	ch = syncCool(t, s, srvC)
	if !slices.Equal(ch.Unlinked, []string{"node-b"}) {
		t.Fatalf("unlinked %v", ch.Unlinked)
	}
	if b := host(t, s, "node-b"); b.Coolify != nil || b.HostCheck == nil {
		t.Fatalf("node-b after leaving: %+v", b)
	}
	// The map the reader labels series with.
	hosts, err := s.CoolifyHosts(ctx)
	if err != nil || hosts["lab"]["server/c"] != "node-c" || len(hosts["lab"]) != 1 {
		t.Fatalf("hosts %v %v", hosts, err)
	}
}

func TestPreviewCoolifyChangesNothing(t *testing.T) {
	s := newStore(t)
	if _, err := s.CreateHost(ctx, Host{Name: "node-b", Address: "192.0.2.12"}, true); err != nil {
		t.Fatal(err)
	}
	ch, err := s.PreviewCoolify(ctx, "new", []CoolifyMember{srvB, appWeb})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ch.Adopted, []string{"node-b"}) || !slices.Equal(ch.Added, []string{"web"}) {
		t.Fatalf("preview %+v", ch)
	}
	if hs, _ := s.ListHosts(ctx); len(hs) != 1 || hs[0].Coolify != nil {
		t.Fatalf("the preview changed the hosts: %+v", hs)
	}
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT count(*) FROM coolify_instances`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the preview left an instance behind: %d %v", n, err)
	}
}

func TestUsableAddress(t *testing.T) {
	for in, want := range map[string]string{"192.0.2.1": "192.0.2.1", "host.docker.internal": "", "localhost": "", "127.0.0.1": "",
		"::1": "", "0.0.0.0": "", "": "", " srv.example.com ": "srv.example.com"} {
		if got := usableAddress(in); got != want {
			t.Errorf("usableAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

// A host Proxmox VE made and a Coolify server adopted is read by both: when the guest leaves the
// cluster the host stays, for Coolify still reads it.
func TestProxmoxKeepsAHostCoolifyReads(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	addInstance(t, s, "lab")
	syncLab(t, s, pve1, web)
	if ch := syncCool(t, s, CoolifyMember{ID: "server/w", Name: "Web", Address: "192.0.2.101", Alive: true}); !slices.Equal(ch.Adopted, []string{"web"}) {
		t.Fatalf("coolify did not adopt the guest's host: %+v", ch)
	}
	if ch := syncLab(t, s, pve1); len(ch.Removed) != 0 {
		t.Fatalf("proxmox removed %v while coolify reads it", ch.Removed)
	}
	if h := host(t, s, "web"); h.Proxmox != nil || h.Coolify == nil {
		t.Fatalf("web: proxmox %+v coolify %+v", h.Proxmox, h.Coolify)
	}
}
