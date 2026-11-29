// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"slices"
	"testing"
)

func addPlugin(t *testing.T, s *Store, name string) {
	t.Helper()
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, sha256, describe, created_at, updated_at)
			VALUES (?, '1', '', '{}', '', '')`, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func syncPlug(t *testing.T, s *Store, members ...PluginMember) PluginChanges {
	t.Helper()
	ch, err := s.SyncPlugin(ctx, "lab", members)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return ch
}

var (
	plugNode  = PluginMember{ID: "n1", Kind: "node", Name: "node-b", Address: "192.0.2.12", Up: true}
	plugOwn   = PluginMember{ID: "n2", Kind: "node", Name: "local", Up: true} // no address
	plugGuest = PluginMember{ID: "g1", Kind: "guest", Name: "Web", Parent: "n1", Up: true}
	plugApp   = PluginMember{ID: "a1", Kind: "application", Name: "shop", Parent: "g1"}
)

func TestSyncPluginCreatesHosts(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	ch := syncPlug(t, s, plugNode, plugOwn, plugGuest, plugApp)
	if want := []string{"local", "node-b", "shop", "web"}; !slices.Equal(ch.Added, want) {
		t.Fatalf("added %v, want %v", ch.Added, want)
	}
	b := host(t, s, "node-b")
	if b.Address != "192.0.2.12" || b.HostCheck == nil || b.Plugin == nil || *b.Plugin != (PluginLink{Plugin: "lab", ID: "n1", Created: true}) {
		t.Fatalf("node-b: %+v", b)
	}
	if l := host(t, s, "local"); l.HostCheck != nil || l.Address != "local" {
		t.Fatalf("a machine with no address has no ping and its name as address: %+v", l)
	}
	w := host(t, s, "web")
	if w.HostCheck != nil || w.Address != "web" || !slices.Equal(w.DependsOn, []string{"node-b"}) {
		t.Fatalf("web: %+v", w)
	}
	// An application depends on the guest it runs on, so impact flows down the chain.
	if a := host(t, s, "shop"); !slices.Equal(a.DependsOn, []string{"web"}) || a.RunsOn != "web" {
		t.Fatalf("shop: %+v", a)
	}
	// State comes from the plugin for the hosts no ping decides.
	if want := []string{"a1", "g1", "n2"}; !slices.Equal(ch.ClusterState, want) {
		t.Fatalf("cluster state %v, want %v", ch.ClusterState, want)
	}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Key == "host:web" && (!slices.Contains(n.Parents, "plugin:lab") || !slices.Contains(n.Parents, "host:node-b")) {
			t.Fatalf("web node: %+v", n)
		}
		if n.Key == "host:node-b" && slices.Contains(n.Parents, "plugin:lab") {
			t.Fatalf("a host with a ping is decided by it, not by the plugin: %+v", n)
		}
	}
	if ch = syncPlug(t, s, plugNode, plugOwn, plugGuest, plugApp); !ch.Empty() {
		t.Fatalf("a second discovery changed %+v", ch)
	}
}

func TestSyncPluginAdoptsAMachineByNameAndAddressNeverAGuest(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	for _, h := range []Host{{Name: "node-b", Address: "192.0.2.12"}, {Name: "box", Address: "192.0.2.50"}, {Name: "web", Address: "192.0.2.60"}} {
		if _, err := s.CreateHost(ctx, h, false); err != nil {
			t.Fatal(err)
		}
	}
	// Spec 069: the same address and another name is not enough, and neither is the same name and
	// another address.
	byAddress := PluginMember{ID: "n3", Kind: "node", Name: "other-name", Address: "192.0.2.50", Up: true}
	byName := PluginMember{ID: "n4", Kind: "node", Name: "box", Address: "192.0.2.51", Up: true}
	ch := syncPlug(t, s, plugNode, byAddress, byName, plugGuest)
	if want := []string{"node-b"}; !slices.Equal(ch.Adopted, want) {
		t.Fatalf("adopted %v, want %v", ch.Adopted, want)
	}
	if b := host(t, s, "node-b"); b.Plugin == nil || b.Plugin.Created || b.Address != "192.0.2.12" {
		t.Fatalf("an adopted host keeps what it had: %+v", b)
	}
	if b := host(t, s, "box"); b.Plugin != nil {
		t.Fatalf("box adopted on less than name and address: %+v", b)
	}
	// A guest never adopts: its name is another host's, so it gets another.
	if w := host(t, s, "web"); w.Plugin != nil {
		t.Fatalf("web adopted a guest: %+v", w)
	}
	if g := host(t, s, "web-guest"); g.Plugin == nil || !g.Plugin.Created {
		t.Fatalf("the guest has no host of its own: %+v", g)
	}
	// What leaves the plugin: the created host goes, the adopted one only loses the link.
	ch = syncPlug(t, s)
	if !slices.Equal(ch.Removed, []string{"box-node", "other-name", "web-guest"}) || !slices.Equal(ch.Unlinked, []string{"node-b"}) {
		t.Fatalf("%+v", ch)
	}
	if b := host(t, s, "node-b"); b.Plugin != nil || len(b.DependsOn) != 0 {
		t.Fatalf("node-b: %+v", b)
	}
}

func TestSyncPluginFollowsMovesAndAddresses(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	other := PluginMember{ID: "n9", Kind: "node", Name: "node-c", Address: "192.0.2.13", Up: true}
	syncPlug(t, s, plugNode, other, plugGuest)
	moved := plugGuest
	moved.Parent = "n9"
	ch := syncPlug(t, s, plugNode, other, moved)
	if !slices.Equal(ch.Moved, []string{"web: node-b → node-c"}) {
		t.Fatalf("moved %v", ch.Moved)
	}
	if w := host(t, s, "web"); !slices.Equal(w.DependsOn, []string{"node-c"}) {
		t.Fatalf("web: %+v", w)
	}
	// A machine that gains an address gets its host readdressed and a ping.
	noAddr := PluginMember{ID: "n2", Kind: "node", Name: "late", Up: true}
	syncPlug(t, s, plugNode, other, moved, noAddr)
	noAddr.Address = "192.0.2.77"
	ch = syncPlug(t, s, plugNode, other, moved, noAddr)
	if !slices.Equal(ch.Readdr, []string{"late"}) {
		t.Fatalf("readdressed %v", ch.Readdr)
	}
	if l := host(t, s, "late"); l.Address != "192.0.2.77" || l.HostCheck == nil {
		t.Fatalf("late: %+v", l)
	}
}

func TestSyncPluginRefusesACycle(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	a := PluginMember{ID: "a", Kind: "guest", Name: "a", Parent: "b"}
	b := PluginMember{ID: "b", Kind: "guest", Name: "b", Parent: "a"}
	ch := syncPlug(t, s, a, b)
	if len(ch.Problems) != 1 {
		t.Fatalf("a cycle must be reported, not stored: %+v", ch)
	}
}

func TestSyncPluginUnknownPlugin(t *testing.T) {
	s := newStore(t)
	if _, err := s.SyncPlugin(ctx, "nope", nil); err == nil {
		t.Fatal("a plugin that is not installed was synced")
	}
}
