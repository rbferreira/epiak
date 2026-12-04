// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package collect

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/rbferreira/epiak/internal/agent/netconn"
	"github.com/rbferreira/epiak/internal/agent/system"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// Every collector the agent announces registers in one registry and gathers: the real agent does
// exactly that when the package names them all. Two collectors describing the same series made a
// whole package fail to apply on every host while each passed its own test (found on a real
// machine); this is the test that sees it.
func TestEveryAnnouncedCollectorRegistersTogether(t *testing.T) {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"tcp", "udp"} {
		if err := os.WriteFile(filepath.Join(proc, "net", n), []byte("  sl local_address rem_address st\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{})
	if err != nil {
		t.Fatal(err)
	}
	sys := system.New(system.Options{Root: t.TempDir(), Kmsg: "-"})
	c.SetSystem(sys.System(), sys.Updates())
	c.SetPorts(netconn.NewListeners(netconn.ListenerOptions{Proc: proc}).Collector(),
		system.NewFirewall(system.FirewallOptions{Root: t.TempDir()}).Collector())
	p := agentproto.Package{ID: "linux", Version: 7, Collectors: Known(), Keep: []agentproto.KeepRule{{Name: "epiak_.*"}}}
	if err := c.Apply(p); err != nil {
		t.Fatalf("a package naming every announced collector was refused: %v", err)
	}
	mfs, err := c.Gather()
	if err != nil {
		t.Fatalf("gathering with every collector: %v", err)
	}
	sources := map[string]string{}
	for _, mf := range mfs {
		if mf.GetName() != "epiak_system_source" {
			continue
		}
		for _, m := range mf.GetMetric() {
			var src, state string
			for _, l := range m.GetLabel() {
				switch l.GetName() {
				case "source":
					src = l.GetValue()
				case "state":
					state = l.GetValue()
				}
			}
			sources[src] = state
		}
	}
	for _, want := range []string{"taint", "reboot_required", "updates", "listeners", "firewall"} {
		if _, ok := sources[want]; !ok {
			t.Errorf("no epiak_system_source for %s in %v", want, sources)
		}
	}
	if sources["listeners"] != "ok" || sources["firewall"] != "unsupported" {
		t.Errorf("sources %v: listeners should read, and a root with no firewall and no systemd is unsupported", sources)
	}
}

// An agent from before part 2 does not announce the collectors, so a server's package loses them
// and it keeps the rest; and a package that names them to an agent that has none given skips them.
func TestPortsCollectorsAreSkippedWhereNotKnown(t *testing.T) {
	linux := agentproto.Package{ID: "linux", Version: 7, Collectors: []string{"cpu", Listeners, Firewall}}
	if got := linux.For(agentproto.ParseCollectors("cpu,system")).Collectors; len(got) != 1 || got[0] != "cpu" {
		t.Errorf("an agent that does not announce them got %v", got)
	}
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(linux); err != nil {
		t.Fatalf("collectors that were not given are refused instead of skipped: %v", err)
	}
}

// A package may name updates without system: epiak_system_source is described only by the system
// collector, so updates alone must still gather, source line included.
func TestUpdatesWithoutSystemStillGathers(t *testing.T) {
	c, err := New(slog.New(slog.DiscardHandler), Paths{Proc: "testdata/proc", Sys: "testdata/sys", Root: "testdata", Textfile: "testdata/textfile"}, fakeUnits{})
	if err != nil {
		t.Fatal(err)
	}
	sys := system.New(system.Options{Root: t.TempDir(), Kmsg: "-"})
	c.SetSystem(sys.System(), sys.Updates())
	if err := c.Apply(agentproto.Package{ID: "p", Version: 1, Collectors: []string{Updates}}); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	reg := c.reg
	c.mu.Unlock()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gathering updates without system: %v", err)
	}
	found := false
	for _, mf := range mfs {
		found = found || mf.GetName() == "epiak_system_source"
	}
	if !found {
		t.Error("no epiak_system_source for updates")
	}
}
