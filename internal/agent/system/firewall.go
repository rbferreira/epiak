// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agent/report"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// ErrNoUnits is what a UnitState function returns on a machine with no systemd to ask.
var ErrNoUnits = errors.New("system: no systemd")

// maxFirewallFile bounds what is read of one configuration file; maxFirewallDir how many entries of
// a directory are looked at.
const (
	maxFirewallFile = 2 << 20
	maxFirewallDir  = 128
)

// firewallServices are the services whose state the report carries, with their units.
var firewallServices = []struct{ Name, Unit string }{
	{agentproto.FirewallUFW, "ufw.service"},
	{agentproto.FirewallNFT, "nftables.service"},
	{agentproto.FirewallFirewalD, "firewalld.service"},
	{agentproto.FirewallIPTables, "iptables.service"},
	{agentproto.FirewallIP6Tables, "ip6tables.service"},
	{agentproto.FirewallPVE, "pve-firewall.service"},
}

// firewallFiles are the configuration files read, by directory: exact names, or a suffix. They are
// the only paths the firewall collector touches, each opened without following a symbolic link
// and never executed, and the directories they sit in must be real directories.
//
// The order matters when a host has more than MaxFirewallFiles: the report keeps the files of the
// first directories whole and cuts the last ones, which says so (FirewallReport.Truncated). Proxmox's
// directory, with one file per guest of the whole cluster, comes last, and its cluster.fw first in it.
var firewallFiles = []struct {
	Dir    string
	Names  []string // exact file names
	Suffix string   // or every regular file with this suffix
}{
	{"/etc/ufw", []string{"ufw.conf"}, ".rules"},
	{"/etc/default", []string{"ufw"}, ""}, // ufw's default policies
	// the include lines of these name the rest (see nftIncludes); nftables.nft is Alpine's main file
	{"/etc", []string{"nftables.conf", "nftables.nft"}, ""},
	{"/etc/iptables", []string{"rules.v4", "rules.v6", "rules-save", "rules6-save"}, ""},
	{"/etc/sysconfig", []string{"iptables", "ip6tables", "nftables.conf"}, ""},
	{"/etc/firewalld", []string{"firewalld.conf", "direct.xml"}, ""},
	{"/etc/firewalld/zones", nil, ".xml"},
	{"/etc/firewalld/ipsets", nil, ".xml"},
	{"/etc/pve/firewall", []string{"cluster.fw"}, ".fw"},
}

// FirewallOptions configure Firewall; zero fields take the host's defaults.
type FirewallOptions struct {
	// Root is prefixed to every path read, for tests; "/" by default.
	Root string
	// UnitState is a unit's load and active state (collect.Systemd.UnitState); an error that
	// errors.Is ErrNoUnits means there is no systemd. Nil asks nothing.
	UnitState func(ctx context.Context, unit string) (load, active string, err error)
	// Sealed is true in a container: its firewall is the node's, not ours.
	Sealed bool
	Log    *slog.Logger
}

// Firewall reads the state of the host's firewall services and a fingerprint of its configuration
// files (spec 087, FR-022), and keeps the report that is pending for the server. It runs nothing:
// the live ruleset, which Docker and Proxmox rewrite all the time, is not read.
type Firewall struct {
	o FirewallOptions

	Latest report.Latest[agentproto.FirewallReport]

	mu    sync.Mutex
	cache map[string]cachedFile
	// last is the report last handed to Latest, and held whether the round before took
	// protection away from it, seen once: it is handed on only when the next round reads it again
	// (see Round).
	last   *agentproto.FirewallReport
	lastFP string
	held   bool
}

type cachedFile struct {
	mod  time.Time
	size int64
	ino  uint64
	file agentproto.FirewallFile
	// enabled is ufw.conf's switch.
	enabled *bool
}

// NewFirewall returns a Firewall.
func NewFirewall(o FirewallOptions) *Firewall {
	if o.Root == "" {
		o.Root = "/"
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Firewall{o: o, cache: map[string]cachedFile{}}
}

// Collector is the `firewall` collector: each gather reads the firewall and says whether it could.
// It describes nothing, so it registers beside the system collector, which describes
// epiak_system_source.
func (f *Firewall) Collector() prometheus.Collector { return firewallCollector{f} }

type firewallCollector struct{ f *Firewall }

func (firewallCollector) Describe(chan<- *prometheus.Desc) {}

func (c firewallCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- SourceMetric(SourceFirewall, c.f.Round(context.Background()))
}

// Report sends the pending report; Reconnected sends it again after a connection.
func (f *Firewall) Report(ctx context.Context, send func(context.Context, *agentproto.FirewallReport) error) {
	f.Latest.Report(ctx, send)
}

// Reconnected sends the report again: the server may have restarted, or missed a change.
func (f *Firewall) Reconnected(ctx context.Context, send func(context.Context, *agentproto.FirewallReport) error) {
	f.Latest.Reconnected(ctx, send)
}

// Round reads the firewall once and returns the state of the source: ok, unsupported (a host that
// has none of the firewalls read, and no systemd to ask), container, or error (something that is
// there could not be read; the pending report is left as it was, so it is unknown, never
// "the firewall is gone").
//
// A report that takes protection away from the last one (a service stopped or gone, a file gone, a
// file with fewer rules) is handed on only when two rounds in a row read it: a file read while its
// writer had emptied it, or a directory away for a moment (/etc/pve while its cluster service
// restarts), is not a weakened firewall.
func (f *Firewall) Round(ctx context.Context) string {
	if f.o.Sealed {
		return StateContainer
	}
	rep := &agentproto.FirewallReport{Version: agentproto.PortReportVersion, At: time.Now().UTC().Truncate(time.Second),
		Services: []agentproto.FirewallService{}, Files: []agentproto.FirewallFile{}}
	systemd := f.o.UnitState != nil
	for _, s := range firewallServices {
		if !systemd {
			break
		}
		load, active, err := f.o.UnitState(ctx, s.Unit)
		if errors.Is(err, ErrNoUnits) {
			systemd = false
			break
		}
		if err != nil {
			f.o.Log.Warn("asking systemd for a firewall service failed", "unit", s.Unit, "err", err)
			return StateError
		}
		if load == "not-found" {
			continue
		}
		st := agentproto.ServiceInactive
		switch active {
		case "active", "reloading":
			st = agentproto.ServiceActive
		case "failed":
			st = agentproto.ServiceFailed
		}
		rep.Services = append(rep.Services, agentproto.FirewallService{Name: s.Name, State: st})
	}
	rep.Systemd = systemd
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[string]bool{}
	var ufwEnabled *bool
	room := agentproto.MaxFirewallFiles
	for _, g := range firewallFiles {
		files, enabled, cut, err := f.readDir(g.Dir, g.Names, g.Suffix, seen)
		if err != nil {
			f.o.Log.Warn("reading the firewall's configuration failed", "dir", g.Dir, "err", err)
			return StateError
		}
		if enabled != nil {
			ufwEnabled = enabled
		}
		if len(files) > room {
			files, cut = files[:room], true
		}
		room -= len(files)
		if cut {
			rep.Truncated = append(rep.Truncated, g.Dir)
		}
		rep.Files = append(rep.Files, files...)
	}
	// The files nftables loads because an include line names them, wherever they are under /etc
	// (Debian's /etc/nftables.d, the Red Hat family's /etc/nftables, a file of the administrator's
	// own): losing their rules is losing the firewall. A sample nothing includes is not one.
	incl, marks, err := f.nftIncludes()
	if err != nil {
		f.o.Log.Warn("listing the nftables includes failed", "err", err)
		return StateError
	}
	var etc *beneath
	if len(incl) > 0 {
		if etc, err = openBeneath(filepath.Join(f.o.Root, "etc")); err != nil {
			return StateError
		}
		defer etc.Close()
	}
	for _, p := range incl {
		if seen[p] {
			continue
		}
		if room <= 0 {
			marks = appendOnce(marks, includeMark(p)) // this file, not its directory
			continue
		}
		fd, err := etc.openFile(strings.TrimPrefix(p, "/etc/"))
		if err != nil {
			continue // gone since it was listed, or not a regular file
		}
		cf, ok, err := f.readOpened(fd, p, true)
		_ = fd.Close()
		if err != nil {
			f.o.Log.Warn("reading the firewall's configuration failed", "file", p, "err", err)
			return StateError
		}
		if !ok {
			continue
		}
		seen[p] = true
		room--
		rep.Files = append(rep.Files, cf.file)
	}
	rep.Truncated = collapseMarks(rep.Truncated, marks)
	for p := range f.cache {
		if !seen[p] {
			delete(f.cache, p)
		}
	}
	for i := range rep.Services {
		if rep.Services[i].Name == agentproto.FirewallUFW {
			rep.Services[i].Enabled = ufwEnabled
		}
	}
	slices.SortFunc(rep.Files, func(a, b agentproto.FirewallFile) int { return strings.Compare(a.Path, b.Path) })
	if len(rep.Services) == 0 && len(rep.Files) == 0 && !systemd {
		return StateUnsupported // nothing of ours here, and no way to tell if a firewall runs
	}
	body, _ := json.Marshal(struct {
		S  []agentproto.FirewallService
		F  []agentproto.FirewallFile
		Sd bool
		T  []string
	}{rep.Services, rep.Files, rep.Systemd, rep.Truncated})
	sum := sha256.Sum256(body)
	fp := hex.EncodeToString(sum[:8])
	if f.last != nil && fp != f.lastFP && takesAway(f.last, rep) {
		if !f.held {
			f.held = true // once: the next round says whether it stays, whatever else it changes
			return StateOK
		}
	} else {
		f.held = false
	}
	f.held = false
	f.last, f.lastFP = rep, fp
	f.Latest.Set(rep, fp)
	return StateOK
}

// takesAway says whether cur takes protection away from prev: a service that was running is not
// (or is gone), a file is gone, or a file has fewer rules. Files of a directory either report did
// not list in full are not compared.
func takesAway(prev, cur *agentproto.FirewallReport) bool {
	running := func(s agentproto.FirewallService) bool {
		return s.State == agentproto.ServiceActive && (s.Enabled == nil || *s.Enabled)
	}
	for _, p := range prev.Services {
		if !running(p) {
			continue
		}
		i := slices.IndexFunc(cur.Services, func(c agentproto.FirewallService) bool { return c.Name == p.Name })
		if i < 0 || !running(cur.Services[i]) {
			return true
		}
	}
	after := map[string]agentproto.FirewallFile{}
	for _, c := range cur.Files {
		after[c.Path] = c
	}
	for _, p := range prev.Files {
		if prev.Cut(p.Path) || cur.Cut(p.Path) {
			continue
		}
		if c, ok := after[p.Path]; !ok || c.Rules < p.Rules {
			return true
		}
	}
	return false
}

// readDir reads the files of one directory that the table names, and says whether it looked at
// only part of the directory (more than maxFirewallDir entries). A directory that is not there, or
// is a symbolic link, has none.
func (f *Firewall) readDir(dir string, names []string, suffix string, seen map[string]bool) ([]agentproto.FirewallFile, *bool, bool, error) {
	real := filepath.Join(f.o.Root, dir)
	fi, err := os.Lstat(real)
	if errors.Is(err, os.ErrNotExist) || err == nil && !fi.IsDir() {
		return nil, nil, false, nil // a symbolic link is not a directory here: it is not followed
	}
	if err != nil {
		return nil, nil, false, err
	}
	var want []string
	want = append(want, names...)
	cut := false
	if suffix != "" {
		ents, err := os.ReadDir(real)
		if err != nil {
			return nil, nil, false, err
		}
		for i, e := range ents {
			if i == maxFirewallDir {
				cut = true
				break
			}
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), suffix) && validFileName(e.Name()) && !slices.Contains(want, e.Name()) {
				want = append(want, e.Name())
			}
		}
	}
	var out []agentproto.FirewallFile
	var enabled *bool
	for _, n := range want {
		path := dir + "/" + n
		if dir == "/etc" {
			path = "/etc/" + n
		}
		cf, ok, err := f.readFile(filepath.Join(real, n), path)
		if err != nil {
			return nil, nil, false, err
		}
		if !ok {
			continue
		}
		seen[path] = true
		out = append(out, cf.file)
		if cf.enabled != nil {
			enabled = cf.enabled
		}
	}
	return out, enabled, cut, nil
}

// validFileName keeps what is written to the report to plain file names.
func validFileName(n string) bool {
	if n == "" || len(n) > 96 {
		return false
	}
	for _, r := range n {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._-", r) {
			return false
		}
	}
	return true
}

// readFile hashes and counts one file, from the cache while it has not changed. A file that is not
// there, or is not a regular file, is not an error.
func (f *Firewall) readFile(real, path string) (cachedFile, bool, error) {
	return f.readFileKind(real, path, false)
}

// readFileKind is readFile; nft says the file is nftables syntax whatever its name. A path that is
// not a regular file is looked at (lstat) before it is opened: opening a device can do something (a
// watchdog's timer starts), and a FIFO has no end.
func (f *Firewall) readFileKind(real, path string, nft bool) (cachedFile, bool, error) {
	if li, err := os.Lstat(real); err == nil && !li.Mode().IsRegular() {
		return cachedFile{}, false, nil
	}
	fd, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
		return cachedFile{}, false, nil
	}
	if err != nil {
		return cachedFile{}, false, err
	}
	defer func() { _ = fd.Close() }()
	return f.readOpened(fd, path, nft)
}

// readOpened hashes and counts an open file, from the cache while it has not changed.
func (f *Firewall) readOpened(fd *os.File, path string, nft bool) (cachedFile, bool, error) {
	fi, err := fd.Stat()
	if err != nil {
		return cachedFile{}, false, err
	}
	if !fi.Mode().IsRegular() {
		return cachedFile{}, false, nil
	}
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ino = st.Ino
	}
	if c, ok := f.cache[path]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() && c.ino == ino {
		return c, true, nil
	}
	b, err := io.ReadAll(io.LimitReader(fd, maxFirewallFile+1))
	if err != nil {
		return cachedFile{}, false, err
	}
	trunc := len(b) > maxFirewallFile
	if trunc {
		b = b[:maxFirewallFile]
	}
	sum := sha256.Sum256(unsaved(path, b))
	c := cachedFile{mod: fi.ModTime(), size: fi.Size(), ino: ino,
		file: agentproto.FirewallFile{Path: path, Hash: hex.EncodeToString(sum[:8]), Rules: countFileRules(path, b, nft), Truncated: trunc}}
	if filepath.Base(path) == "ufw.conf" {
		c.enabled = ufwEnabled(b)
	}
	f.cache[path] = c
	return c, true, nil
}

var (
	nftVerdict = regexp.MustCompile(`\b(accept|drop|reject|jump|goto|masquerade|snat|dnat|redirect|return|queue)\b`)
	nftClosed  = regexp.MustCompile(`\bpolicy\s+(drop|reject)\b`)
	// ipCounters starts a rule that iptables-save wrote with -c, as Alpine's init script runs it.
	ipCounters = regexp.MustCompile(`^\[\d+:\d+\]\s*`)
)

// iptablesCounter is the packet and byte counters iptables-save -c writes at the end of a chain's line.
var iptablesCounter = regexp.MustCompile(`\s\[\d+:\d+\]$`)

// unsaved is what a file's hash is taken of. A file iptables-save wrote carries the counters of
// the moment (Alpine's init script saves with -c at every stop) and a comment with the date, so the
// same rules, saved again, would be a changed firewall. Any other file is hashed as it is.
func unsaved(path string, b []byte) []byte {
	if !strings.HasPrefix(path, "/etc/iptables/") && !strings.HasPrefix(path, "/etc/sysconfig/ip") {
		return b
	}
	var out []byte
	for _, line := range bytes.Split(b, []byte("\n")) {
		l := strings.TrimSpace(string(line))
		if strings.HasPrefix(l, "#") {
			continue
		}
		l = iptablesCounter.ReplaceAllString(ipCounters.ReplaceAllString(l, ""), "")
		out = append(out, l...)
		out = append(out, '\n')
	}
	return out
}

// countRules counts the lines of a file that look like rules, by the file's kind. It is a measure
// of "fewer rules than before", not a parser: what it counts is only ever compared with itself. A
// default policy that refuses counts as one, so relaxing it to accept is fewer rules: nftables'
// "policy drop" of a base chain, iptables' ":INPUT DROP", ufw's DEFAULT_INPUT_POLICY="DROP".
func countFileRules(path string, b []byte, nft bool) int {
	if nft {
		return countNft(b)
	}
	return countRules(path, b)
}

func countRules(path string, b []byte) int {
	n := 0
	section := ""
	for _, line := range bytes.Split(b, []byte("\n")) {
		l := strings.TrimSpace(string(line))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		switch {
		case strings.HasSuffix(path, ".rules"), strings.HasPrefix(path, "/etc/iptables/"), strings.HasPrefix(path, "/etc/sysconfig/ip"):
			l = ipCounters.ReplaceAllString(l, "")
			if strings.HasPrefix(l, "-A ") {
				n++
			} else if f := strings.Fields(l); len(f) >= 2 && strings.HasPrefix(f[0], ":") && f[1] == "DROP" {
				n++ // a built-in chain's policy
			}
		case path == "/etc/default/ufw":
			k, v, ok := strings.Cut(l, "=")
			k, v = strings.TrimSpace(k), strings.ToUpper(strings.Trim(strings.TrimSpace(v), `"'`))
			if ok && strings.HasPrefix(k, "DEFAULT_") && strings.HasSuffix(k, "_POLICY") && (v == "DROP" || v == "REJECT") {
				n++
			}
		case strings.HasSuffix(path, "nftables.conf"), strings.HasSuffix(path, ".nft"):
			n += nftRule(l)
		case strings.HasSuffix(path, ".xml"):
			for _, tag := range []string{"<port ", "<service ", "<rule", "<passthrough ", "<source ", "<source-port ", "<protocol ", "<forward-port ", "<icmp-block ", "<masquerade"} {
				if strings.HasPrefix(l, tag) {
					n++
					break
				}
			}
		case strings.HasSuffix(path, ".fw"):
			if strings.HasPrefix(l, "[") {
				section = strings.ToUpper(l)
				continue
			}
			if section == "[RULES]" {
				n++
			}
		}
	}
	return n
}

// ufwEnabled reads ufw's own switch: ENABLED=yes or ENABLED=no. Nothing else of the file is kept.
func ufwEnabled(b []byte) *bool {
	for _, line := range bytes.Split(b, []byte("\n")) {
		k, v, ok := strings.Cut(strings.TrimSpace(string(line)), "=")
		if !ok || strings.TrimSpace(k) != "ENABLED" {
			continue
		}
		switch strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`)) {
		case "yes", "true", "1":
			t := true
			return &t
		case "no", "false", "0":
			f := false
			return &f
		}
	}
	return nil
}

// countNft counts the lines of nftables syntax that look like rules, as countRules does by name.
func countNft(b []byte) int {
	n := 0
	for _, line := range bytes.Split(b, []byte("\n")) {
		if l := strings.TrimSpace(string(line)); l != "" && !strings.HasPrefix(l, "#") {
			n += nftRule(l)
		}
	}
	return n
}

// nftRule is 1 when a line of nftables syntax looks like a rule or a closing default policy.
func nftRule(l string) int {
	if strings.Contains(l, " hook ") {
		if nftClosed.MatchString(l) {
			return 1
		}
	} else if nftVerdict.MatchString(l) {
		return 1
	}
	return 0
}

func appendOnce(l []string, s string) []string {
	if slices.Contains(l, s) {
		return l
	}
	return append(l, s)
}
