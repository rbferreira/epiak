// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
)

// Spec 020: the two flags of a host.

func setFlags(t *testing.T, s *Store, name string, disabled, stoppedNormal bool) Host {
	t.Helper()
	h := host(t, s, name)
	h.Disabled, h.StoppedNormal = disabled, stoppedNormal
	got, err := s.UpdateHost(ctx, h)
	if err != nil {
		t.Fatalf("update %s: %v", name, err)
	}
	return got
}

func TestDisabledHostIsNotRunAndItsNodesSayWhoOwnsThem(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	if _, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "site", Type: TypeHTTP, Params: Params{URL: "https://web1.example.com/"},
		Severity: High, ConfirmS: 60, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	mustHost(t, s, "db1")
	run, err := s.Enabled(ctx)
	if err != nil || len(run) != 3 {
		t.Fatalf("enabled: %d %v", len(run), err)
	}
	h := setFlags(t, s, "web1", true, false)
	if !h.Disabled || h.StoppedNormal {
		t.Fatalf("flags: %+v", h)
	}
	run, _ = s.Enabled(ctx)
	if len(run) != 1 || run[0].Host != "db1" {
		t.Fatalf("a disabled host's checks must not run: %+v", run)
	}
	// Its checks are still there, still enabled in themselves.
	if cs, _ := s.ListChecks(ctx, "web1"); len(cs) != 2 || !cs[0].Enabled {
		t.Fatalf("checks: %+v", cs)
	}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		switch n.Key {
		case "host:web1":
			if !n.Disabled || n.Host != "web1" {
				t.Errorf("web1 node: %+v", n)
			}
		case "host:db1":
			if n.Disabled || n.Host != "db1" {
				t.Errorf("db1 node: %+v", n)
			}
		default:
			if n.Disabled || n.Host != "web1" {
				t.Errorf("%s: %+v, want owned by web1 and not itself marked", n.Key, n)
			}
		}
	}
	if d, _ := s.DisabledHosts(ctx); !d["web1"] || d["db1"] {
		t.Errorf("DisabledHosts: %v", d)
	}
	// An unrelated change keeps both flags: the screens send the whole host back.
	h = host(t, s, "web1")
	h.Labels = map[string]string{"team": "ops"}
	if got, err := s.UpdateHost(ctx, h); err != nil || !got.Disabled {
		t.Fatalf("after a label change: %+v %v", got, err)
	}
	setFlags(t, s, "web1", false, false)
	if run, _ = s.Enabled(ctx); len(run) != 3 {
		t.Fatalf("enabled again: %d", len(run))
	}
}

func TestSetDisabledTx(t *testing.T) {
	s := newStore(t)
	h := mustHost(t, s, "web1")
	err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.SetDisabledTx(ctx, tx, "web1", true) })
	if err != nil {
		t.Fatal(err)
	}
	got := host(t, s, "web1")
	if !got.Disabled || got.Version != h.Version+1 {
		t.Fatalf("%+v", got)
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error { return s.SetDisabledTx(ctx, tx, "nope", true) })
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown host: %v", err)
	}
}

// What a reader may do to a disabled host, and what it never does.
func TestSyncProxmoxKeepsADisabledHostDisabled(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, web)
	setFlags(t, s, "web", true, true)
	before := host(t, s, "web")

	// Read again, the guest stopped and moved to another address: the reader may update the address
	// (and, below, the parent), never the flags, and never makes a second host.
	moved := web
	moved.Address, moved.Running = "192.0.2.150", false
	ch := syncLab(t, s, pve1, moved)
	if !slices.Equal(ch.Readdr, []string{"web"}) || len(ch.Added) != 0 {
		t.Fatalf("changes: %+v", ch)
	}
	after := host(t, s, "web")
	if !after.Disabled || !after.StoppedNormal || after.Address != "192.0.2.150" || after.Version <= before.Version {
		t.Fatalf("after: %+v", after)
	}
	if !ch.StoppedOK["lxc/101"] {
		t.Errorf("StoppedOK: %v", ch.StoppedOK)
	}
	// The guest moves to another node: the dependency follows, the flags stay.
	moved.Node = "node/pve2"
	syncLab(t, s, pve1, pve2, moved)
	after = host(t, s, "web")
	if !after.Disabled || !slices.Equal(after.DependsOn, []string{"pve2"}) {
		t.Fatalf("after the move: %+v", after)
	}
	// Running again: still disabled.
	moved.Running = true
	syncLab(t, s, pve1, pve2, moved)
	hs, _ := s.ListHosts(ctx)
	n := 0
	for _, h := range hs {
		if h.Proxmox != nil && h.Proxmox.ID == "lxc/101" {
			n++
			if !h.Disabled {
				t.Errorf("re-enabled by a read: %+v", h)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d hosts for the guest, want 1", n)
	}
	// Left the cluster for good: the host the reader made leaves too.
	if ch := syncLab(t, s, pve1, pve2); !slices.Equal(ch.Removed, []string{"web"}) {
		t.Fatalf("removed %v", ch.Removed)
	}
}

// The reason for the whole feature: a deleted reader host comes back; a disabled one does not.
func TestSyncProxmoxRecreatesADeletedHostButNotADisabledOne(t *testing.T) {
	s := newStore(t)
	addCluster(t, s, "lab")
	syncLab(t, s, pve1, web)
	h := host(t, s, "web")
	if _, err := s.DeleteHost(ctx, "web", h.Version); err != nil {
		t.Fatal(err)
	}
	if ch := syncLab(t, s, pve1, web); !slices.Equal(ch.Added, []string{"web"}) {
		t.Fatalf("a deleted host comes back: %+v", ch)
	}
	setFlags(t, s, "web", true, false)
	if ch := syncLab(t, s, pve1, web); !ch.Empty() {
		t.Fatalf("a disabled host is read, not recreated: %+v", ch)
	}
}

func TestSyncCoolifyKeepsADisabledHostDisabled(t *testing.T) {
	s := newStore(t)
	addInstance(t, s, "lab")
	syncCool(t, s, srvB, appWeb)
	setFlags(t, s, "web", true, true)
	exited := appWeb
	exited.Alive = false
	ch := syncCool(t, s, srvB, exited)
	if len(ch.Added) != 0 || !ch.StoppedOK["application/w"] {
		t.Fatalf("changes: %+v", ch)
	}
	if h := host(t, s, "web"); !h.Disabled || !h.StoppedNormal {
		t.Fatalf("web: %+v", h)
	}
}
