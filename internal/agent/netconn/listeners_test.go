// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package netconn

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agentproto"
)

const zero6 = "00000000000000000000000000000000"

func sockLine(local, remote, state string, inode int) string {
	return fmt.Sprintf("   0: %s %s %s 00000000:00000000 00:00000000 00000000     0        0 %d 1\n", local, remote, state, inode)
}

type tree struct {
	t    *testing.T
	root string
}

func newTree(t *testing.T) *tree {
	t.Helper()
	r := t.TempDir()
	if err := os.MkdirAll(filepath.Join(r, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &tree{t, r}
}

func (tr *tree) table(name string, lines ...string) {
	tr.t.Helper()
	if err := os.WriteFile(filepath.Join(tr.root, "net", name), []byte(header+strings.Join(lines, "")), 0o644); err != nil {
		tr.t.Fatal(err)
	}
}

// proc makes a process holding the sockets named by inode.
func (tr *tree) proc(pid int, comm string, inodes ...int) {
	tr.t.Helper()
	dir := filepath.Join(tr.root, fmt.Sprint(pid))
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644); err != nil {
		tr.t.Fatal(err)
	}
	for i, n := range inodes {
		if err := os.Symlink(fmt.Sprintf("socket:[%d]", n), filepath.Join(dir, "fd", fmt.Sprint(i+3))); err != nil {
			tr.t.Fatal(err)
		}
	}
}

func (tr *tree) listeners() *Listeners { return NewListeners(ListenerOptions{Proc: tr.root}) }

func pending(t *testing.T, l *Listeners) *agentproto.ListenerReport {
	t.Helper()
	return l.Latest.Pending()
}

func byPort(r *agentproto.ListenerReport, proto string, port int) *agentproto.Listener {
	for i := range r.Listeners {
		if r.Listeners[i].Proto == proto && r.Listeners[i].Port == port {
			return &r.Listeners[i]
		}
	}
	return nil
}

func TestListenersReadTCPAndUDPAndTheirOwners(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp",
		sockLine("00000000:0050", "00000000:0000", "0A", 101), // 0.0.0.0:80
		sockLine("0100007F:1538", "00000000:0000", "0A", 102), // 127.0.0.1:5432
		sockLine("0A0200C0:0016", "00000000:0000", "0A", 103), // 192.0.2.10:22
		sockLine("0A0200C0:0016", "077100CB:D000", "01", 104), // an established connection: not a listener
	)
	tr.table("tcp6", sockLine(zero6+":0050", zero6+":0000", "0A", 105)) // [::]:80
	tr.table("udp",
		sockLine("0100007F:0035", "00000000:0000", "07", 106), // 127.0.0.1:53 bound
		sockLine("0A0200C0:9C40", "00000000:0000", "07", 107), // ephemeral UDP: only once it stays
		sockLine("0A0200C0:0044", "056433C6:0043", "01", 108), // connected UDP: not a listener
	)
	tr.proc(10, "nginx", 101, 105)
	tr.proc(11, "postgres", 102)
	tr.proc(12, "sshd", 103)
	tr.proc(13, "resolved", 106)
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	r := pending(t, l)
	if r == nil || len(r.Listeners) != 5 {
		t.Fatalf("report %+v, want 5 listeners (3 tcp v4, 1 tcp v6, 1 udp)", r)
	}
	for _, w := range []struct {
		proto string
		port  int
		addr  string
		proc  string
	}{{"tcp", 80, "0.0.0.0", "nginx"}, {"tcp", 22, "192.0.2.10", "sshd"}, {"tcp", 5432, "127.0.0.1", "postgres"}, {"udp", 53, "127.0.0.1", "resolved"}} {
		got := byPort(r, w.proto, w.port)
		if got == nil || got.Addr != w.addr || got.Process != w.proc {
			t.Errorf("%s/%d: %+v, want %s owned by %s", w.proto, w.port, got, w.addr, w.proc)
		}
	}
	var v6 bool
	for _, x := range r.Listeners {
		v6 = v6 || (x.Addr == "::" && x.Port == 80)
	}
	if !v6 {
		t.Errorf("the IPv6 wildcard listener is missing: %+v", r.Listeners)
	}
	if byPort(r, "udp", 40000) != nil {
		t.Error("an ephemeral UDP socket was reported in its first round")
	}
}

// A UDP socket in the outgoing range that stays (WireGuard's 51820 is in Linux's default range) is
// reported like a TCP one, after the same rounds, marked ephemeral; a client's, which comes and
// goes, never is. A listener that leaves the range is reported as not ephemeral.
func TestEphemeralUDPThatStaysIsReported(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rounds int
		want   bool
	}{{"one round", 1, false}, {"two rounds", confirmRounds - 1, false}, {"stays", confirmRounds, true}} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTree(t)
			tr.table("tcp")
			tr.table("udp", sockLine("00000000:CA6C", "00000000:0000", "07", 301)) // 0.0.0.0:51820
			l := tr.listeners()
			for i := 0; i < tc.rounds; i++ {
				if err := l.Round(); err != nil {
					t.Fatal(err)
				}
			}
			got := byPort(pending(t, l), "udp", 51820)
			if (got != nil) != tc.want || got != nil && !got.Ephemeral {
				t.Errorf("after %d rounds: %+v, want reported %v and ephemeral", tc.rounds, got, tc.want)
			}
		})
	}
	tr := newTree(t)
	tr.table("tcp")
	tr.table("udp", sockLine("00000000:CA6C", "00000000:0000", "07", 301))
	l := tr.listeners()
	for i := 0; i < confirmRounds; i++ {
		_ = l.Round()
	}
	rng := filepath.Join(tr.root, "sys", "net", "ipv4")
	if err := os.MkdirAll(rng, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rng, "ip_local_port_range"), []byte("32768 50000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = l.Round()
	if got := byPort(pending(t, l), "udp", 51820); got == nil || got.Ephemeral {
		t.Errorf("out of the range now: %+v, want reported and not ephemeral", got)
	}
}

// The list is sent once when it changes, not every round; the owner is looked up for new listeners
// only, never again for one that has it.
func TestListenersChangeOnlyWhenTheListChanges(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:0050", "00000000:0000", "0A", 101))
	tr.table("udp")
	tr.proc(10, "nginx", 101)
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	first := pending(t, l)
	l.Latest.MarkSent(first)
	// The process is gone from /proc: a later round must not look for it again, and must not
	// lose the name it has.
	if err := os.RemoveAll(filepath.Join(tr.root, "10")); err != nil {
		t.Fatal(err)
	}
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	if p := pending(t, l); p != nil {
		t.Fatalf("an unchanged list is pending again: %+v", p)
	}
	tr.table("tcp", sockLine("00000000:0050", "00000000:0000", "0A", 101), sockLine("00000000:1F90", "00000000:0000", "0A", 109))
	tr.proc(14, "app", 109)
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	p := pending(t, l)
	if p == nil || len(p.Listeners) != 2 || byPort(p, "tcp", 80).Process != "nginx" || byPort(p, "tcp", 8080).Process != "app" {
		t.Fatalf("after a new listener: %+v", p)
	}
	// A closed one leaves the list, and a listener that comes back is new again.
	tr.table("tcp", sockLine("00000000:1F90", "00000000:0000", "0A", 109))
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	if p := pending(t, l); p == nil || len(p.Listeners) != 1 {
		t.Fatalf("after one closed: %+v", p)
	}
}

// A listener on an ephemeral port is reported only after it stays for a few rounds.
func TestEphemeralListenersNeedToStay(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:9C40", "00000000:0000", "0A", 201)) // 40000
	tr.table("udp")
	l := tr.listeners()
	for i := 1; i < confirmRounds; i++ {
		if err := l.Round(); err != nil {
			t.Fatal(err)
		}
		if r := pending(t, l); r == nil || len(r.Listeners) != 0 {
			t.Fatalf("round %d reported %+v, want an empty list", i, r)
		}
	}
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	r := pending(t, l)
	if r == nil || len(r.Listeners) != 1 || !r.Listeners[0].Ephemeral || r.Listeners[0].Port != 40000 {
		t.Fatalf("after staying: %+v", r)
	}
	// One that comes and goes between rounds never counts.
	tr.table("tcp")
	_ = l.Round()
	tr.table("tcp", sockLine("00000000:9C40", "00000000:0000", "0A", 201))
	_ = l.Round()
	if r := pending(t, l); r == nil || len(r.Listeners) != 0 {
		t.Errorf("a listener that left and came back was reported at once: %+v", r)
	}
}

// Sockets sharing an address and port (nginx's reuseport, unbound's threads) are one listener
// that stays: on an ephemeral port it is reported after confirmRounds rounds, not never.
func TestListenersSharingAPortAreOne(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:9C40", "00000000:0000", "0A", 201), sockLine("00000000:9C40", "00000000:0000", "0A", 202))
	tr.table("udp")
	l := tr.listeners()
	for i := 1; i <= confirmRounds; i++ {
		if err := l.Round(); err != nil {
			t.Fatal(err)
		}
		r := pending(t, l)
		if want := i >= confirmRounds; r == nil || (byPort(r, "tcp", 40000) != nil) != want {
			t.Fatalf("round %d reported %+v, want the listener: %v", i, r, want)
		}
	}
	if r := pending(t, l); len(r.Listeners) != 1 {
		t.Errorf("one address and port listed %d times", len(r.Listeners))
	}
}

// An unreadable table is unknown: the pending list is not replaced by an empty one.
func TestUnreadableTableIsUnknownNotEmpty(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:0050", "00000000:0000", "0A", 101))
	tr.table("udp")
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	l.Latest.MarkSent(pending(t, l))
	if err := os.Remove(filepath.Join(tr.root, "net", "tcp")); err != nil {
		t.Fatal(err)
	}
	if err := l.Round(); err == nil {
		t.Fatal("a missing IPv4 table was read as no sockets")
	}
	if p := pending(t, l); p != nil {
		t.Errorf("a list was queued for an unreadable table: %+v", p)
	}
	// The IPv6 tables are optional: a kernel without IPv6 has none.
	tr.table("tcp", sockLine("00000000:0050", "00000000:0000", "0A", 101))
	if err := l.Round(); err != nil {
		t.Errorf("no IPv6 tables is not an error: %v", err)
	}
}

// Process names are text any process can choose: cut and cleaned.
func TestOwnerNameIsCleaned(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:0050", "00000000:0000", "0A", 101))
	tr.table("udp")
	tr.proc(10, "evil\x1b[31m name with spaces and a very long tail that goes on", 101)
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	got := byPort(pending(t, l), "tcp", 80).Process
	if len(got) > maxProcName || strings.ContainsAny(got, "\x1b [") {
		t.Errorf("process name %q was not cleaned", got)
	}
}

// The collector says how the sockets could be read, and its own series register beside the
// system collector's, which describes the same epiak_system_source.
func TestCollectorSaysHowItRead(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp")
	tr.table("udp")
	l := tr.listeners()
	reg := prometheus.NewRegistry()
	if err := reg.Register(l.Collector()); err != nil {
		t.Fatal(err)
	}
	mfs, err := reg.Gather()
	if err != nil || len(mfs) != 1 || mfs[0].GetName() != "epiak_system_source" {
		t.Fatalf("%v %v", mfs, err)
	}
	lbl := map[string]string{}
	for _, p := range mfs[0].Metric[0].Label {
		lbl[p.GetName()] = p.GetValue()
	}
	if lbl["source"] != "listeners" || lbl["state"] != "ok" {
		t.Errorf("labels %v", lbl)
	}
	_ = os.Remove(filepath.Join(tr.root, "net", "tcp"))
	mfs, _ = reg.Gather()
	if mfs[0].Metric[0].Label[1].GetValue() != "error" {
		t.Errorf("an unreadable table says %v", mfs[0].Metric[0].Label)
	}
	l.Report(context.Background(), func(context.Context, *agentproto.ListenerReport) error { return nil })
}

// With socket activation systemd (process 1) holds the listening socket next to the program it
// starts. The program is the owner; systemd is the owner only of a socket nothing else holds.
func TestSocketActivationNamesTheProgramNotSystemd(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp",
		sockLine("00000000:006F", "00000000:0000", "0A", 201), // 111, held by systemd and rpcbind
		sockLine("00000000:2382", "00000000:0000", "0A", 202), // 9090, held by systemd only: not started
		sockLine("00000000:0016", "00000000:0000", "0A", 203), // 22, held by sshd only
	)
	tr.table("udp")
	tr.proc(1, "systemd", 201, 202)
	tr.proc(2, "(agetty)", 201, 202, 203) // systemd's child before it executes: holds what it inherited
	tr.proc(677, "rpcbind", 201)
	tr.proc(1133, "sshd", 203)
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	r := pending(t, l)
	for port, want := range map[int]string{111: "rpcbind", 9090: "systemd", 22: "sshd"} {
		if got := byPort(r, "tcp", port); got == nil || got.Process != want {
			t.Errorf("tcp/%d: %+v, want owned by %s", port, got, want)
		}
	}
}

// A holder that ended during the walk (its comm cannot be read) does not erase what is known, and
// when the walk ends before it reaches the program, process 1's name is what stays.
func TestOwnerWalkKeepsInitWhenLaterHoldersFail(t *testing.T) {
	build := func() *tree {
		tr := newTree(t)
		tr.table("tcp", sockLine("00000000:006F", "00000000:0000", "0A", 201))
		tr.table("udp")
		tr.proc(1, "systemd", 201)
		tr.proc(677, "rpcbind", 201)
		return tr
	}
	t.Run("the later holder's comm is gone", func(t *testing.T) {
		tr := build()
		if err := os.Remove(filepath.Join(tr.root, "677", "comm")); err != nil {
			t.Fatal(err)
		}
		l := tr.listeners()
		if err := l.Round(); err != nil {
			t.Fatal(err)
		}
		if got := byPort(pending(t, l), "tcp", 111); got == nil || got.Process != "systemd" {
			t.Errorf("tcp/111: %+v, want systemd kept", got)
		}
	})
	t.Run("the walk ends before the program", func(t *testing.T) {
		old := maxPIDs
		maxPIDs = 1
		defer func() { maxPIDs = old }()
		tr := build()
		l := tr.listeners()
		if err := l.Round(); err != nil {
			t.Fatal(err)
		}
		if got := byPort(pending(t, l), "tcp", 111); got == nil || got.Process != "systemd" {
			t.Errorf("tcp/111: %+v, want systemd as the fallback", got)
		}
	})
}

// A holder whose name cannot be read (its comm opens but not reads: it ended meanwhile) is not an
// owner, and does not replace systemd.
func TestOwnerWalkIgnoresAHolderWhoseNameCannotBeRead(t *testing.T) {
	tr := newTree(t)
	tr.table("tcp", sockLine("00000000:006F", "00000000:0000", "0A", 201))
	tr.table("udp")
	tr.proc(1, "systemd", 201)
	tr.proc(677, "rpcbind", 201)
	if err := os.Remove(filepath.Join(tr.root, "677", "comm")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tr.root, "677", "comm"), 0o755); err != nil { // opens, cannot be read
		t.Fatal(err)
	}
	tr.proc(678, "   ", 201) // a name that cleans to nothing
	l := tr.listeners()
	if err := l.Round(); err != nil {
		t.Fatal(err)
	}
	if got := byPort(pending(t, l), "tcp", 111); got == nil || got.Process != "systemd" {
		t.Errorf("tcp/111: %+v, want systemd kept", got)
	}
}
