// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The open itself refuses a link on the way: not a file, not a directory, whichever way the
// kernel is asked (openat2, and the walk of components for a kernel without it).
func TestBeneathNeverFollowsALink(t *testing.T) {
	for _, openat2 := range []bool{true, false} {
		t.Run(fmt.Sprint("openat2=", openat2), func(t *testing.T) {
			old := useOpenat2
			useOpenat2 = openat2
			defer func() { useOpenat2 = old }()
			w := newFWTree(t)
			outside := t.TempDir()
			w.write("etc/real/a.nft", "x\n")
			if err := os.WriteFile(filepath.Join(outside, "s.nft"), []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			must := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.Symlink(outside, filepath.Join(w.root, "etc/linkdir")))
			must(os.Symlink(filepath.Join(w.root, "etc/real"), filepath.Join(w.root, "etc/inside")))
			must(os.Symlink("real/a.nft", filepath.Join(w.root, "etc/alias.nft")))
			b, err := openBeneath(filepath.Join(w.root, "etc"))
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			for rel, ok := range map[string]bool{"real/a.nft": true, "alias.nft": false, "linkdir/s.nft": false, "inside/a.nft": false,
				"../x": false, "real/../real/a.nft": false, "real": false, "missing.nft": false} {
				fd, err := b.openFile(rel)
				if (err == nil) != ok {
					t.Errorf("%s: err %v, want ok=%v", rel, err, ok)
				}
				if fd != nil {
					_ = fd.Close()
				}
			}
			// the directory a swap would have turned into a link
			if d, err := b.openDir("linkdir"); err == nil {
				_ = d.Close()
				t.Error("a directory that is a link was opened")
			}
			if d, err := b.openDir("real"); err != nil {
				t.Errorf("a real directory: %v", err)
			} else {
				_ = d.Close()
			}
		})
	}
}

// /etc may itself be a link: it is followed once, as the base, and what is below it is not.
func TestIncludesWorkWhenEtcIsALink(t *testing.T) {
	w := newFWTree(t)
	w.write("data/etc/custom.nft", "tcp dport 22 accept\n")
	w.write("data/etc/nftables.conf", "include \"/etc/custom.nft\"\n")
	if err := os.Symlink(filepath.Join(w.root, "data/etc"), filepath.Join(w.root, "etc")); err != nil {
		t.Fatal(err)
	}
	f := w.fw()
	f.Round(context.Background())
	if file(f.Latest.Pending(), "/etc/custom.nft") == nil {
		t.Errorf("the include below a /etc that is a link was not read: %+v", f.Latest.Pending())
	}
}

// What the walk cannot follow is marked by the include's own path or wildcard, and a file that was
// in the last report and is not in this one for that reason is not a loss.
func TestFirewallCutsAreMarkedByTheIncludeNotItsDirectory(t *testing.T) {
	w := newFWTree(t)
	rule := "tcp dport 22 accept\n"
	// nftables.conf -> a1 -> a2 -> a3 -> a4, whose include of a5 is past the depth: a5 is marked
	w.write("etc/nftables.conf", rule+"include \"/etc/a1.nft\"\n")
	for i := 1; i <= incDepth+1; i++ {
		w.write(fmt.Sprintf("etc/a%d.nft", i), rule+fmt.Sprintf("include \"/etc/a%d.nft\"\n", i+1))
	}
	w.write(fmt.Sprintf("etc/a%d.nft", incDepth+2), rule)
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	deep := fmt.Sprintf("/etc/a%d.nft", incDepth+1)
	if file(r, deep) != nil {
		t.Errorf("%s was followed beyond the depth", deep)
	}
	if !r.Cut(deep) {
		t.Errorf("the include not followed is not marked: %v", r.Truncated)
	}
	if r.Cut("/etc/nftables.conf") || r.Cut("/etc/a1.nft") {
		t.Errorf("a file that was read is taken for cut: %v", r.Truncated)
	}
	prev := &agentproto.FirewallReport{Files: []agentproto.FirewallFile{{Path: deep, Rules: 1}}}
	if takesAway(prev, r) {
		t.Error("a file that is deeper than what is followed was taken for lost")
	}
}

// The room of the report runs out: the files that did not fit are marked one by one, and a file
// the agent reads by name in the same directory is still compared.
func TestFirewallRoomExhaustedDoesNotExemptNftablesConf(t *testing.T) {
	w := newFWTree(t)
	rule := "tcp dport 22 accept\n"
	for i := 0; i < 70; i++ {
		w.write(fmt.Sprintf("etc/many/r%02d.nft", i), rule)
	}
	w.write("etc/extra.nft", rule)
	w.write("etc/nftables.conf", rule+"include \"/etc/many/*.nft\"\ninclude \"/etc/extra.nft\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if len(r.Files) > agentproto.MaxFirewallFiles {
		t.Fatalf("%d files", len(r.Files))
	}
	if r.Cut("/etc/nftables.conf") {
		t.Errorf("nftables.conf, read by name, is exempt: %v", r.Truncated)
	}
	emptied := &agentproto.FirewallReport{Files: []agentproto.FirewallFile{{Path: "/etc/nftables.conf", Rules: 0}}, Truncated: r.Truncated}
	if !takesAway(r, emptied) {
		t.Error("nftables.conf emptied was not reported as a loss")
	}
}

// Work is bounded: too many statements make the round unknown, not an unbounded walk, and the
// report is left as it was.
func TestFirewallIncludeWalkIsBounded(t *testing.T) {
	w := newFWTree(t)
	w.write("etc/nftables.conf", strings.Repeat("include "+`"/etc/many/*.nft"`+"\n", incStmts+1))
	f := w.fw()
	start := time.Now()
	if _, _, err := f.nftIncludes(); !errors.Is(err, errIncludeIncomplete) {
		t.Errorf("too many statements: err %v", err)
	}
	f.Round(context.Background())
	if f.Latest.Pending() != nil {
		t.Error("an unlistable include walk replaced the report")
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the walk took long")
	}
}

// A directory that cannot be listed to the end is not a complete listing: its target is marked.
func TestFirewallIncludeGlobReadErrorIsMarked(t *testing.T) {
	w := newFWTree(t)
	w.write("etc/notadir", "x\n") // a file where the include expects a directory
	w.write("etc/nftables.conf", "include \"/etc/notadir/*.nft\"\ninclude \"/etc/missing/*.nft\"\n")
	_, marks, err := w.fw().nftIncludes()
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0] != "/etc/notadir/*.nft" {
		t.Errorf("marks %v, want only the directory that could not be read", marks)
	}
}

// An include that names a directory, stopped by a limit, must not act as a cut of that directory:
// ufw's own files are read by name there and their loss is still reported.
func TestIncludeMarkIsNeverADirectoryCut(t *testing.T) {
	m := includeMark("/etc/ufw")
	r := &agentproto.FirewallReport{Truncated: []string{m}}
	if r.Cut("/etc/ufw/ufw.conf") || r.Cut("/etc/ufw/user.rules") {
		t.Errorf("the mark %q exempts the directory", m)
	}
	if !r.Cut("/etc/ufw") {
		t.Errorf("the mark %q does not name its own path", m)
	}
	// and a directory cut a v0.1.0 agent sends still works
	legacy := &agentproto.FirewallReport{Truncated: []string{"/etc/pve/firewall"}}
	if !legacy.Cut("/etc/pve/firewall/100.fw") {
		t.Error("a directory cut no longer exempts its files")
	}
}

// More marks than the server keeps do not fail the round: they are collapsed, and a file read by
// name is still compared.
func TestFirewallManyMarksDegradeInsteadOfFailing(t *testing.T) {
	w := newFWTree(t)
	var conf strings.Builder
	conf.WriteString("tcp dport 22 accept\n")
	for i := 0; i < 100; i++ {
		w.write(fmt.Sprintf("etc/d%02d/r.nft", i), "tcp dport 22 accept\n")
		fmt.Fprintf(&conf, "include \"/etc/d%02d/r.nft\"\n", i)
	}
	w.write("etc/nftables.conf", conf.String())
	f := w.fw()
	if state := f.Round(context.Background()); state != StateOK {
		t.Fatalf("state %q", state)
	}
	r := f.Latest.Pending()
	if r == nil || len(r.Truncated) > incMarks {
		t.Fatalf("report %+v, want at most %d marks", r, incMarks)
	}
	if r.Cut("/etc/nftables.conf") || r.Cut("/etc/sysconfig/nftables.conf") {
		t.Errorf("a file read by name is exempt: %v", r.Truncated)
	}
	if !r.Cut("/etc/d99/r.nft") {
		t.Errorf("a file that was not followed is not covered: %v", r.Truncated)
	}
}

// A loss that grows by one included file a round (an administrator editing in steps) is still
// handed on after two weakened rounds, though each reads differently.
func TestFirewallSteppedLossIsHandedOn(t *testing.T) {
	w := newFWTree(t)
	w.units["nftables.service"] = [2]string{"loaded", "active"}
	var conf strings.Builder
	for _, n := range []string{"a", "b", "c"} {
		w.write("etc/"+n+".nft", "tcp dport 22 accept\n")
		fmt.Fprintf(&conf, "include \"/etc/%s.nft\"\n", n)
	}
	w.write("etc/nftables.conf", conf.String())
	f := w.fw()
	f.Round(context.Background())
	f.Latest.MarkSent(f.Latest.Pending())
	_ = os.Remove(filepath.Join(w.root, "etc/a.nft"))
	f.Round(context.Background()) // weakened once: held
	if f.Latest.Pending() != nil {
		t.Fatal("the first weakened round was handed on")
	}
	_ = os.Remove(filepath.Join(w.root, "etc/b.nft"))
	f.Round(context.Background()) // weakened again, differently
	r := f.Latest.Pending()
	if r == nil || file(r, "/etc/a.nft") != nil || file(r, "/etc/b.nft") != nil {
		t.Errorf("the stepped loss was never handed on: %+v", r)
	}
}
