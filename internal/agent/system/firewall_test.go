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
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

type fwTree struct {
	t     *testing.T
	root  string
	units map[string][2]string // unit -> load, active
	err   error
}

func newFWTree(t *testing.T) *fwTree {
	return &fwTree{t: t, root: t.TempDir(), units: map[string][2]string{}}
}

func (w *fwTree) write(rel, content string) {
	w.t.Helper()
	p := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *fwTree) fw() *Firewall {
	return NewFirewall(FirewallOptions{Root: w.root, UnitState: func(_ context.Context, unit string) (string, string, error) {
		if w.err != nil {
			return "", "", w.err
		}
		if st, ok := w.units[unit]; ok {
			return st[0], st[1], nil
		}
		return "not-found", "", nil
	}})
}

func file(r *agentproto.FirewallReport, path string) *agentproto.FirewallFile {
	for i := range r.Files {
		if r.Files[i].Path == path {
			return &r.Files[i]
		}
	}
	return nil
}

const userRules = "*filter\n:ufw-user-input - [0:0]\n### RULES ###\n### tuple ### allow tcp 22 0.0.0.0/0 any 0.0.0.0/0 in\n-A ufw-user-input -p tcp --dport 22 -j ACCEPT\n\n### tuple ### allow tcp 80 0.0.0.0/0 any 0.0.0.0/0 in\n-A ufw-user-input -p tcp --dport 80 -j ACCEPT\nCOMMIT\n"

func TestFirewallReportsHashesAndCountsNeverContents(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	w.units["nftables.service"] = [2]string{"loaded", "inactive"}
	w.write("etc/ufw/user.rules", userRules)
	w.write("etc/ufw/ufw.conf", "# a comment\nENABLED=yes\nLOGLEVEL=low\n")
	w.write("etc/nftables.conf", "table inet filter {\n  chain input {\n    type filter hook input priority 0; policy drop;\n    tcp dport 22 accept\n    ct state established accept\n  }\n}\n")
	w.write("etc/iptables/rules.v4", "*filter\n-A INPUT -p tcp --dport 22 -j ACCEPT\n-A INPUT -j DROP\nCOMMIT\n")
	w.write("etc/firewalld/zones/public.xml", "<zone>\n  <service name=\"ssh\"/>\n  <port protocol=\"tcp\" port=\"8080\"/>\n</zone>\n")
	w.write("etc/pve/firewall/cluster.fw", "[OPTIONS]\nenable: 1\n\n[RULES]\nIN ACCEPT -p tcp -dport 22\nIN DROP\n")
	f := w.fw()
	if st := f.Round(context.Background()); st != StateOK {
		t.Fatalf("state %q", st)
	}
	r := f.Latest.Pending()
	if r == nil {
		t.Fatal("nothing pending")
	}
	if len(r.Services) != 2 || r.Services[0].Name != "ufw" || r.Services[0].State != "active" || r.Services[1].State != "inactive" {
		t.Errorf("services %+v", r.Services)
	}
	if !r.Systemd || len(r.Truncated) != 0 {
		t.Errorf("systemd answered and nothing was cut: %+v", r)
	}
	if r.Services[0].Enabled == nil || !*r.Services[0].Enabled {
		t.Errorf("ufw's switch is not read: %+v", r.Services[0])
	}
	// nftables.conf: two rules and the base chain's "policy drop".
	for path, rules := range map[string]int{"/etc/ufw/user.rules": 2, "/etc/nftables.conf": 3, "/etc/iptables/rules.v4": 2,
		"/etc/firewalld/zones/public.xml": 2, "/etc/pve/firewall/cluster.fw": 2, "/etc/ufw/ufw.conf": 0} {
		got := file(r, path)
		if got == nil || got.Rules != rules || len(got.Hash) != 16 {
			t.Errorf("%s: %+v, want %d rules and a 16 digit hash", path, got, rules)
		}
	}
	raw := ""
	for _, x := range r.Files {
		raw += x.Path + x.Hash
	}
	if strings.Contains(raw, "dport") || strings.Contains(raw, "ACCEPT") {
		t.Error("the report carries contents")
	}
}

func TestFirewallChangeIsAChangeOfHashOrCount(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	w.write("etc/ufw/user.rules", userRules)
	f := w.fw()
	f.Round(context.Background())
	first := f.Latest.Pending()
	f.Latest.MarkSent(first)
	f.Round(context.Background())
	if f.Latest.Pending() != nil {
		t.Fatal("an unchanged firewall is pending again")
	}
	w.write("etc/ufw/user.rules", strings.Replace(userRules, "-A ufw-user-input -p tcp --dport 80 -j ACCEPT\n", "", 1))
	f.Round(context.Background())
	if r := f.Latest.Pending(); r != nil {
		t.Fatalf("a rule removed was handed on after one round: %+v", r)
	}
	f.Round(context.Background())
	r := f.Latest.Pending()
	if r == nil || file(r, "/etc/ufw/user.rules").Rules != 1 || file(r, "/etc/ufw/user.rules").Hash == file(first, "/etc/ufw/user.rules").Hash {
		t.Fatalf("after a rule was removed: %+v", r)
	}
	f.Latest.MarkSent(r)
	w.units["ufw.service"] = [2]string{"loaded", "inactive"}
	f.Round(context.Background())
	f.Round(context.Background())
	if r := f.Latest.Pending(); r == nil || r.Services[0].State != "inactive" {
		t.Errorf("a stopped service is not pending: %+v", r)
	}
}

func TestUFWSwitchIsRead(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	w.write("etc/ufw/ufw.conf", "ENABLED=no\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if r.Services[0].Enabled == nil || *r.Services[0].Enabled {
		t.Errorf("ENABLED=no read as %v", r.Services[0].Enabled)
	}
}

// What cannot be read is unknown: no report, and the state says error, never an empty firewall.
func TestFirewallUnreadableIsUnknown(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	f := w.fw()
	f.Round(context.Background())
	f.Latest.MarkSent(f.Latest.Pending())
	w.err = errors.New("bus closed")
	if st := f.Round(context.Background()); st != StateError {
		t.Errorf("state %q, want error", st)
	}
	if f.Latest.Pending() != nil {
		t.Error("a report was queued for a firewall that could not be asked")
	}
	// No systemd and nothing of ours on disk: unsupported, not "no firewall".
	w2 := newFWTree(t)
	w2.err = ErrNoUnits
	if st := w2.fw().Round(context.Background()); st != StateUnsupported {
		t.Errorf("no systemd, no files: %q", st)
	}
	// A container's firewall is the node's.
	c := NewFirewall(FirewallOptions{Root: w.root, Sealed: true})
	if st := c.Round(context.Background()); st != StateContainer {
		t.Errorf("sealed: %q", st)
	}
}

// A symbolic link is not followed, in the directory or in the file; nor are other file types read.
func TestFirewallDoesNotFollowSymlinks(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("-A INPUT -j ACCEPT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.write("etc/ufw/user.rules", userRules)
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(w.root, "etc/ufw/before.rules")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(w.root, "etc/nftables.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.root, "etc/iptables-real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.root, "etc/iptables-real/rules.v4"), []byte("-A INPUT -j ACCEPT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.root, "etc/iptables-real"), filepath.Join(w.root, "etc/iptables")); err != nil {
		t.Fatal(err)
	}
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if file(r, "/etc/ufw/user.rules") == nil {
		t.Fatal("the regular file is missing")
	}
	for _, p := range []string{"/etc/ufw/before.rules", "/etc/nftables.conf", "/etc/iptables/rules.v4"} {
		if file(r, p) != nil {
			t.Errorf("%s was read through a symbolic link", p)
		}
	}
}

func TestFirewallFileSizeIsCapped(t *testing.T) {
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	w.write("etc/nftables.conf", strings.Repeat("tcp dport 22 accept\n", maxFirewallFile/20+10000))
	f := w.fw()
	f.Round(context.Background())
	got := file(f.Latest.Pending(), "/etc/nftables.conf")
	if got == nil || !got.Truncated {
		t.Errorf("a file past the cap: %+v", got)
	}
}

// The registry of the agent holds the system, updates and firewall collectors together. All three
// are in the package; one of them describing what another does made the whole package fail on a
// real host while each passed its own test.
func TestSystemUpdatesAndFirewallShareARegistry(t *testing.T) {
	tr := newTree(t)
	s := New(tr.opts())
	w := newFWTree(t)
	w.units["ufw.service"] = [2]string{"loaded", "active"}
	got := gather(t, s.System(), s.Updates(), w.fw().Collector())
	for _, want := range []string{"epiak_system_source{source=taint,state=ok}", "epiak_system_source{source=firewall,state=ok}"} {
		if _, ok := got[want]; !ok {
			t.Errorf("no %s in %v", want, got)
		}
	}
}

// What takes protection away is handed on only when the next round reads it too: a file read while
// its writer had emptied it, a directory away for a round, a service restarting. What stays is.
func TestFirewallLossIsConfirmedByTheNextRound(t *testing.T) {
	const cluster = "[OPTIONS]\nenable: 1\n\n[RULES]\nIN ACCEPT -p tcp -dport 22\nIN DROP\n"
	for _, tc := range []struct {
		name         string
		dip, restore func(w *fwTree)
		stays        bool
	}{
		{"file emptied for a round", func(w *fwTree) { w.write("etc/ufw/user.rules", "") }, func(w *fwTree) { w.write("etc/ufw/user.rules", userRules) }, false},
		{"directory away for a round", func(w *fwTree) { _ = os.RemoveAll(filepath.Join(w.root, "etc/pve")) },
			func(w *fwTree) { w.write("etc/pve/firewall/cluster.fw", cluster) }, false},
		{"service restarting", func(w *fwTree) { w.units["ufw.service"] = [2]string{"loaded", "inactive"} },
			func(w *fwTree) { w.units["ufw.service"] = [2]string{"loaded", "active"} }, false},
		{"package removed", func(w *fwTree) { delete(w.units, "ufw.service") }, func(w *fwTree) {}, true},
		{"rules removed", func(w *fwTree) { w.write("etc/ufw/user.rules", "*filter\nCOMMIT\n") }, func(w *fwTree) {}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newFWTree(t)
			w.units["ufw.service"] = [2]string{"loaded", "active"}
			w.write("etc/ufw/user.rules", userRules)
			w.write("etc/pve/firewall/cluster.fw", cluster)
			f := w.fw()
			f.Round(context.Background())
			f.Latest.MarkSent(f.Latest.Pending())
			tc.dip(w)
			f.Round(context.Background())
			if p := f.Latest.Pending(); p != nil {
				t.Fatalf("handed on after one round: %+v", p)
			}
			tc.restore(w)
			f.Round(context.Background())
			p := f.Latest.Pending()
			if tc.stays != (p != nil) {
				t.Fatalf("after the second round: %+v, want handed on %v", p, tc.stays)
			}
			if tc.name == "package removed" && (len(p.Services) != 0 || !p.Systemd) {
				t.Errorf("a removed unit: %+v, want no service and systemd answering", p)
			}
		})
	}
}

// Past MaxFirewallFiles the report keeps the host's own files whole, keeps Proxmox's cluster.fw,
// cuts the guests' files and says which directory it cut; so does a directory with more entries
// than are looked at.
func TestFirewallCutSaysSo(t *testing.T) {
	w := newFWTree(t)
	w.units["pve-firewall.service"] = [2]string{"loaded", "active"}
	w.write("etc/nftables.conf", "table inet filter {\n}\n")
	w.write("etc/pve/firewall/cluster.fw", "[RULES]\nIN DROP\n")
	for id := 100; id < 200; id++ {
		w.write(fmt.Sprintf("etc/pve/firewall/%d.fw", id), "[RULES]\nIN ACCEPT -p tcp -dport 22\n")
	}
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if len(r.Files) != agentproto.MaxFirewallFiles || file(r, "/etc/nftables.conf") == nil || file(r, "/etc/pve/firewall/cluster.fw") == nil {
		t.Fatalf("%d files, nftables.conf %v, cluster.fw %v", len(r.Files), file(r, "/etc/nftables.conf"), file(r, "/etc/pve/firewall/cluster.fw"))
	}
	if len(r.Truncated) != 1 || r.Truncated[0] != "/etc/pve/firewall" {
		t.Errorf("truncated %v", r.Truncated)
	}
	// A guest with a lower id moves a file out of the cut window: no file of the cut directory is
	// "gone", so it is handed on at once.
	f.Latest.MarkSent(r)
	w.write("etc/pve/firewall/099.fw", "[RULES]\n")
	f.Round(context.Background())
	if f.Latest.Pending() == nil {
		t.Error("a change inside the cut directory was held as a loss")
	}
	w2 := newFWTree(t)
	for i := 0; i < maxFirewallDir+5; i++ {
		w2.write(fmt.Sprintf("etc/firewalld/zones/z%03d.txt", i), "")
	}
	w2.write("etc/firewalld/zones/zzz.xml", "<zone/>\n")
	f2 := w2.fw()
	f2.Round(context.Background())
	if r := f2.Latest.Pending(); len(r.Truncated) != 1 || r.Truncated[0] != "/etc/firewalld/zones" {
		t.Errorf("a directory looked at in part: %+v", r)
	}
}

// The files added for iptables-services, firewalld and ufw's defaults are read, and a default
// policy that refuses counts as a rule, so relaxing it to accept is fewer rules.
func TestFirewallPoliciesCount(t *testing.T) {
	for _, tc := range []struct {
		path, text string
		want       int
	}{
		{"/etc/nftables.conf", "chain input {\n type filter hook input priority 0; policy drop;\n tcp dport 22 accept\n}\n", 2},
		{"/etc/nftables.conf", "chain input {\n type filter hook input priority 0; policy accept;\n tcp dport 22 accept\n}\n", 1},
		{"/etc/nftables.conf", "chain input {\n type filter hook input priority 0;\n policy drop;\n}\n", 1},
		{"/etc/nftables.d/web.nft", "table inet filter {\n chain input {\n type filter hook input priority 0; policy drop;\n tcp dport 22 accept\n }\n}\n", 2},
		{"/etc/sysconfig/nftables.conf", "include \"/etc/nftables/main.nft\"\n", 0},
		{"/etc/iptables/rules.v4", "*filter\n:INPUT DROP [0:0]\n:FORWARD ACCEPT [0:0]\n-A INPUT -i lo -j ACCEPT\nCOMMIT\n", 2},
		{"/etc/sysconfig/iptables", "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -i lo -j ACCEPT\nCOMMIT\n", 1},
		{"/etc/ufw/before.rules", "*filter\n:ufw-before-input - [0:0]\n-A ufw-before-input -i lo -j ACCEPT\n", 1},
		{"/etc/default/ufw", "# comment\nIPV6=yes\nDEFAULT_INPUT_POLICY=\"DROP\"\nDEFAULT_OUTPUT_POLICY=\"ACCEPT\"\nDEFAULT_FORWARD_POLICY=\"REJECT\"\n", 2},
		{"/etc/default/ufw", "DEFAULT_INPUT_POLICY=\"ACCEPT\"\n", 0},
		{"/etc/firewalld/direct.xml", "<direct>\n  <rule priority=\"0\" table=\"filter\" ipv=\"ipv4\" chain=\"INPUT\">-j DROP</rule>\n  <passthrough ipv=\"ipv4\">-A INPUT -j DROP</passthrough>\n</direct>\n", 2},
	} {
		if got := countRules(tc.path, []byte(tc.text)); got != tc.want {
			t.Errorf("%s %q: %d rules, want %d", tc.path, tc.text, got, tc.want)
		}
	}
	w := newFWTree(t)
	w.units["iptables.service"] = [2]string{"loaded", "active"}
	w.units["firewalld.service"] = [2]string{"loaded", "inactive"}
	w.write("etc/sysconfig/iptables", "*filter\n:INPUT DROP [0:0]\nCOMMIT\n")
	w.write("etc/sysconfig/ip6tables", "*filter\nCOMMIT\n")
	w.write("etc/firewalld/firewalld.conf", "DefaultZone=drop\n")
	w.write("etc/firewalld/direct.xml", "<direct/>\n")
	w.write("etc/firewalld/ipsets/blocked.xml", "<ipset type=\"hash:ip\"><entry>192.0.2.1</entry></ipset>\n")
	w.write("etc/default/ufw", "DEFAULT_INPUT_POLICY=\"DROP\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	for _, p := range []string{"/etc/sysconfig/iptables", "/etc/sysconfig/ip6tables", "/etc/firewalld/firewalld.conf", "/etc/firewalld/direct.xml",
		"/etc/firewalld/ipsets/blocked.xml", "/etc/default/ufw"} {
		if file(r, p) == nil {
			t.Errorf("%s was not read", p)
		}
	}
	names := []string{}
	for _, s := range r.Services {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "firewalld,iptables" {
		t.Errorf("services %v", names)
	}
}

// The rules of a nftables ruleset are often in files its main file includes (Debian's
// /etc/nftables.d, the Red Hat family's /etc/nftables beside /etc/sysconfig/nftables.conf). Losing
// them is losing the firewall, so they are read, counted and compared like the main file.
func TestFirewallReadsIncludedNftablesFiles(t *testing.T) {
	w := newFWTree(t)
	w.units["nftables.service"] = [2]string{"loaded", "active"}
	w.write("etc/nftables.conf", "flush ruleset\ninclude \"/etc/nftables.d/*.nft\"\n")
	w.write("etc/nftables.d/web.nft", "table inet filter {\n chain input {\n type filter hook input priority 0; policy drop;\n tcp dport 22 accept\n }\n}\n")
	w.write("etc/nftables.d/notes.txt", "tcp dport 22 accept\n")
	w.write("etc/sysconfig/nftables.conf", "include \"/etc/nftables/main.nft\"\n")
	w.write("etc/nftables/main.nft", "table inet filter {\n chain input {\n tcp dport 22 accept\n }\n}\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	for path, rules := range map[string]int{"/etc/nftables.d/web.nft": 2, "/etc/nftables/main.nft": 1, "/etc/sysconfig/nftables.conf": 0, "/etc/nftables.conf": 0} {
		if got := file(r, path); got == nil || got.Rules != rules {
			t.Errorf("%s: %+v, want %d rules", path, got, rules)
		}
	}
	if file(r, "/etc/nftables.d/notes.txt") != nil {
		t.Error("a file that is not a ruleset was read")
	}
	f.Latest.MarkSent(r)
	w.write("etc/nftables.d/web.nft", "")
	f.Round(context.Background())
	f.Round(context.Background())
	if r := f.Latest.Pending(); r == nil || file(r, "/etc/nftables.d/web.nft") == nil || file(r, "/etc/nftables.d/web.nft").Rules != 0 {
		t.Errorf("an included file emptied was not reported: %+v", r)
	}
}

// The Red Hat family ships samples in /etc/nftables that nothing loads while the include in
// /etc/sysconfig/nftables.conf stays commented out. They are not the firewall: they are not read,
// so deleting one is not "protection lost" and their rules do not make a host look protected.
func TestFirewallReadsOnlyNftablesFilesThatAreIncluded(t *testing.T) {
	sample := "table inet nftables_svc {\n chain INPUT {\n type filter hook input priority filter + 20\n policy accept\n jump allow\n reject with icmpx type port-unreachable\n }\n}\n"
	stock := "# Uncomment the include statement here to load the default config sample\n#include \"/etc/nftables/main.nft\"\n"
	cases := []struct {
		name    string
		conf    map[string]string
		present []string
		absent  []string
	}{
		{"stock Red Hat: every include is a comment", map[string]string{"etc/sysconfig/nftables.conf": stock},
			nil, []string{"/etc/nftables/main.nft", "/etc/nftables/nat.nft", "/etc/nftables/router.nft"}},
		{"one sample is included, and the file it includes", map[string]string{
			"etc/sysconfig/nftables.conf": "include \"/etc/nftables/main.nft\"\n",
			"etc/nftables/main.nft":       sample + "include \"/etc/nftables/router.nft\"\n#include \"/etc/nftables/nat.nft\"\n"},
			[]string{"/etc/nftables/main.nft", "/etc/nftables/router.nft"}, []string{"/etc/nftables/nat.nft"}},
		{"a wildcard and a comment after the include", map[string]string{
			"etc/nftables.conf": "flush ruleset; include \"/etc/nftables.d/*.nft\" # the rules\n"},
			[]string{"/etc/nftables.d/web.nft"}, []string{"/etc/nftables/main.nft", "/etc/nftables.d/other.txt"}},
		{"a name relative to /etc", map[string]string{"etc/sysconfig/nftables.conf": "include \"nftables/nat.nft\"\n"},
			[]string{"/etc/nftables/nat.nft"}, []string{"/etc/nftables/main.nft"}},
		{"a loop of includes ends", map[string]string{
			"etc/sysconfig/nftables.conf": "include \"/etc/nftables/main.nft\"\n",
			"etc/nftables/main.nft":       "include \"/etc/nftables/router.nft\"\n",
			"etc/nftables/router.nft":     "include \"/etc/nftables/main.nft\"\n" + sample},
			[]string{"/etc/nftables/main.nft", "/etc/nftables/router.nft"}, []string{"/etc/nftables/nat.nft"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newFWTree(t)
			w.write("etc/nftables/main.nft", sample)
			w.write("etc/nftables/nat.nft", "table ip nat {\n chain post {\n masquerade\n }\n}\n")
			w.write("etc/nftables/router.nft", sample)
			w.write("etc/nftables.d/web.nft", sample)
			w.write("etc/nftables.d/other.txt", sample)
			for rel, body := range c.conf {
				w.write(rel, body)
			}
			f := w.fw()
			f.Round(context.Background())
			r := f.Latest.Pending()
			for _, p := range c.present {
				if file(r, p) == nil {
					t.Errorf("%s was not read", p)
				}
			}
			for _, p := range c.absent {
				if file(r, p) != nil {
					t.Errorf("%s was read though nothing includes it", p)
				}
			}
		})
	}
}

// Deleting a sample nothing includes changes nothing the host loads.
func TestFirewallDeletingAnUnincludedSampleIsNotALoss(t *testing.T) {
	w := newFWTree(t)
	w.units["firewalld.service"] = [2]string{"loaded", "active"}
	w.write("etc/sysconfig/nftables.conf", "#include \"/etc/nftables/main.nft\"\n")
	w.write("etc/nftables/nat.nft", "table ip nat {\n chain post {\n masquerade\n }\n}\n")
	f := w.fw()
	f.Round(context.Background())
	f.Latest.MarkSent(f.Latest.Pending())
	if err := os.Remove(filepath.Join(w.root, "etc/nftables/nat.nft")); err != nil {
		t.Fatal(err)
	}
	f.Round(context.Background())
	f.Round(context.Background())
	if r := f.Latest.Pending(); r != nil {
		t.Errorf("an unincluded sample's deletion was reported: %+v", r)
	}
}

// Alpine keeps the nftables ruleset in /etc/nftables.nft, which includes /etc/nftables.d, and the
// iptables rules where "rc-service iptables save" puts them. Their loss is the loss of the firewall.
func TestFirewallReadsAlpineFiles(t *testing.T) {
	w := newFWTree(t)
	w.units["nftables.service"] = [2]string{"loaded", "active"}
	w.write("etc/nftables.nft", "flush ruleset\ntable inet filter {\n chain input {\n type filter hook input priority 0; policy drop;\n }\n}\ninclude \"/etc/nftables.d/*.nft\"\n")
	w.write("etc/nftables.d/ssh.nft", "table inet filter {\n chain input {\n tcp dport 22 accept\n }\n}\n")
	// iptables-save -c, which Alpine's init script runs, puts the counters before each rule.
	w.write("etc/iptables/rules-save", "*filter\n:INPUT DROP [0:0]\n[12:3400] -A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\n[0:0] -A INPUT -i lo -j ACCEPT\nCOMMIT\n")
	w.write("etc/iptables/rules6-save", "*filter\n:INPUT DROP [0:0]\nCOMMIT\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	for _, path := range []string{"/etc/nftables.nft", "/etc/nftables.d/ssh.nft", "/etc/iptables/rules-save", "/etc/iptables/rules6-save"} {
		if got := file(r, path); got == nil || got.Rules == 0 {
			t.Errorf("%s: %+v, want it read with rules", path, got)
		}
	}
	if got := file(r, "/etc/iptables/rules-save"); got == nil || got.Rules != 3 {
		t.Errorf("rules-save: %+v, want the policy and the two rules counted", got)
	}
}

// The same iptables rules saved a second time, with other counters and another date in the comment,
// are the same firewall: a reboot of an Alpine host rewrites the file and must not look like an edit.
func TestIptablesFileHashIgnoresCountersAndDates(t *testing.T) {
	w := newFWTree(t)
	w.write("etc/iptables/rules-save", "# Generated by iptables-save v1.8.13 on Tue Dec  1 21:27:08 2026\n*filter\n:INPUT DROP [0:0]\n[12:3400] -A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\nCOMMIT\n# Completed on Tue Dec  1 21:27:08 2026\n")
	f := w.fw()
	f.Round(context.Background())
	first := file(f.Latest.Pending(), "/etc/iptables/rules-save").Hash
	w.write("etc/iptables/rules-save", "# Generated by iptables-save v1.8.13 on Tue Dec  1 22:41:51 2026\n*filter\n:INPUT DROP [90:7200]\n[981:70000] -A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\nCOMMIT\n# Completed on Tue Dec  1 22:41:51 2026\n")
	f.Round(context.Background())
	if got := file(f.Latest.Pending(), "/etc/iptables/rules-save").Hash; got != first {
		t.Errorf("hash after a save with other counters = %s, want %s", got, first)
	}
	w.write("etc/iptables/rules-save", "*filter\n:INPUT DROP [0:0]\nCOMMIT\n")
	f.Round(context.Background())
	f.Round(context.Background()) // a report that takes protection away is handed on at the second
	if got := file(f.Latest.Pending(), "/etc/iptables/rules-save").Hash; got == first {
		t.Errorf("a rule removed left the hash unchanged")
	}
}

// What an include line may make the agent open: a regular file under /etc, after the path is
// cleaned and with every link resolved. A FIFO, a symlink, a directory and a path that climbs out
// are not opened; the report never lists them.
func TestFirewallIncludeTargetsAreConfined(t *testing.T) {
	rule := "tcp dport 22 accept\n"
	w := newFWTree(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.nft"), []byte(rule), 0o644); err != nil {
		t.Fatal(err)
	}
	w.write("etc/ok.nft", rule)
	w.write("etc/nftables.d/real.nft", rule)
	w.write("tmp/climb.nft", rule)
	if err := syscall.Mkfifo(filepath.Join(w.root, "etc/fifo.nft"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(w.root, "etc/dir.nft"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.nft"), filepath.Join(w.root, "etc/link.nft")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w.root, "etc/linkdir")); err != nil {
		t.Fatal(err)
	}
	w.write("etc/nftables.conf", `include "/etc/ok.nft"
include "/etc/fifo.nft"
include "/etc/dir.nft"
include "/etc/link.nft"
include "/etc/linkdir/secret.nft"
include "/etc/../tmp/climb.nft"
include "/etc/nftables.d/../nftables.d/real.nft"
include "/dev/watchdog"
include "../tmp/climb.nft"
include "./etc/ok.nft"
`)
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	for _, p := range []string{"/etc/ok.nft", "/etc/nftables.d/real.nft"} {
		if file(r, p) == nil {
			t.Errorf("%s was not read", p)
		}
	}
	for _, p := range []string{"/etc/fifo.nft", "/etc/dir.nft", "/etc/link.nft", "/etc/linkdir/secret.nft", "/tmp/climb.nft", "/dev/watchdog", "/ok.nft", "/etc/etc/ok.nft"} {
		if file(r, p) != nil {
			t.Errorf("%s was read", p)
		}
	}
	for _, x := range r.Files {
		if !strings.HasPrefix(x.Path, "/etc/") {
			t.Errorf("a file outside /etc in the report: %s", x.Path)
		}
	}
}

// nft's own rules for a relative name, checked with nft 1.0.9 (nft -c -f): it is looked for in the
// include directory, /etc by default, not beside the file that includes it; "./" is the working
// directory, "/" for the unit, which is outside /etc and so never read.
func TestFirewallRelativeIncludesAreTakenFromEtc(t *testing.T) {
	w := newFWTree(t)
	rule := "tcp dport 22 accept\n"
	w.write("etc/sub/main.nft", "include \"sibling.nft\"\ninclude \"sub/viaetc.nft\"\n")
	w.write("etc/sub/sibling.nft", rule)
	w.write("etc/sub/viaetc.nft", rule)
	w.write("etc/sibling.nft", rule)
	w.write("etc/nftables.conf", "include \"/etc/sub/main.nft\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if file(r, "/etc/sub/viaetc.nft") == nil || file(r, "/etc/sibling.nft") == nil {
		t.Errorf("a relative name was not taken from /etc: %+v", r.Files)
	}
	if file(r, "/etc/sub/sibling.nft") != nil {
		t.Error("a relative name was taken from the including file's directory, which nft does not")
	}
}

// A "#" starts a comment only outside the quotes: what follows a quoted "#" on the line is read,
// what follows a real comment is not.
func TestFirewallIncludeKeepsAHashInsideTheName(t *testing.T) {
	w := newFWTree(t)
	for _, n := range []string{"after", "nope", "other"} {
		w.write("etc/"+n+".nft", "tcp dport 22 accept\n")
	}
	w.write("etc/nftables.conf", "include \"/etc/q#r.nft\"; include \"/etc/after.nft\" # include \"/etc/nope.nft\"\n#include \"/etc/other.nft\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if file(r, "/etc/after.nft") == nil {
		t.Errorf("the include after a quoted # was lost: %+v", r.Files)
	}
	if file(r, "/etc/nope.nft") != nil || file(r, "/etc/other.nft") != nil {
		t.Errorf("a commented include was followed: %+v", r.Files)
	}
	if got := stripNftComment(`include "/etc/a#b.nft" # c "x"`); got != `include "/etc/a#b.nft" ` {
		t.Errorf("stripNftComment = %q", got)
	}
}

// A directory of very many files that a wildcard matches is followed only up to a bound, and the
// report says the directory was cut, so a file missing from it is not taken for lost.
func TestFirewallIncludeGlobIsBounded(t *testing.T) {
	w := newFWTree(t)
	for i := 0; i < incScan+300; i++ {
		w.write(fmt.Sprintf("etc/many/r%04d.nft", i), "tcp dport 22 accept\n")
	}
	w.write("etc/nftables.conf", "include \"/etc/many/*.nft\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	n := 0
	for _, x := range r.Files {
		if strings.HasPrefix(x.Path, "/etc/many/") {
			n++
		}
	}
	if n == 0 || n > incPerGlob {
		t.Errorf("%d files of the directory in the report, want 1 to %d", n, incPerGlob)
	}
	if !slices.Contains(r.Truncated, "/etc/many/*.nft") {
		t.Errorf("the cut was not said: %v", r.Truncated)
	}
	if len(r.Files) > agentproto.MaxFirewallFiles {
		t.Errorf("%d files in the report", len(r.Files))
	}
}

// An included file anywhere under /etc is hashed and counted like the rest, so losing it is seen.
func TestFirewallIncludedFileOutsideTheUsualDirectoriesIsCounted(t *testing.T) {
	w := newFWTree(t)
	w.units["nftables.service"] = [2]string{"loaded", "active"}
	w.write("etc/custom.nft", "table inet f {\n chain input {\n type filter hook input priority 0; policy drop;\n tcp dport 22 accept\n }\n}\n")
	w.write("etc/nftables.conf", "include \"custom.nft\"\n")
	f := w.fw()
	f.Round(context.Background())
	r := f.Latest.Pending()
	if got := file(r, "/etc/custom.nft"); got == nil || got.Rules != 2 {
		t.Fatalf("/etc/custom.nft: %+v, want 2 rules", got)
	}
	f.Latest.MarkSent(r)
	if err := os.Remove(filepath.Join(w.root, "etc/custom.nft")); err != nil {
		t.Fatal(err)
	}
	f.Round(context.Background())
	f.Round(context.Background())
	r2 := f.Latest.Pending()
	if r2 == nil || file(r2, "/etc/custom.nft") != nil || !takesAway(r, r2) {
		t.Errorf("the loss of an included file was not reported: %+v", r2)
	}
}
