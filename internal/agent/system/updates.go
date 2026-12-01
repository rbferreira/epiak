// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Debounce is the least time between two counts of pending updates.
const Debounce = 30 * time.Minute

// execTimeout bounds one package manager command; maxOut bounds what is read of its output.
const (
	execTimeout = 60 * time.Second
	maxOut      = 2 << 20
)

// Exec runs a program with exactly these arguments and returns its output and exit code. A program
// that cannot be started is an error.
type Exec func(ctx context.Context, name string, args ...string) (out []byte, exit int, err error)

// binDirs are the only places a package manager is looked for, never the agent's own PATH: the
// agent runs as root, and a PATH set by whoever started it must not choose what root executes.
var binDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"}

// resolveBinary is the path of name in the first of dirs that has it, as long as the program is
// owned by owner (root) and writable by nobody else. A program that is there but is not safe to
// run as root is refused, not skipped for one further on.
func resolveBinary(dirs []string, name string, owner uint32) (string, error) {
	if name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("system: %q is not a program name", name)
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != owner || fi.Mode().Perm()&0o022 != 0 {
			return "", fmt.Errorf("system: %s is not owned by root or can be written by others", p)
		}
		return p, nil
	}
	return "", fmt.Errorf("system: %s: %w", name, exec.ErrNotFound)
}

// runReal runs the program with no shell, a fixed environment and the lowest priority.
func runReal(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	return runIn(ctx, binDirs, 0, execTimeout, name, args...)
}

// runIn is runReal with the directories, the owner they must have and the timeout given. A
// timeout kills the program's whole process group, so what it started goes with it, and the
// command is always waited for.
func runIn(ctx context.Context, dirs []string, owner uint32, timeout time.Duration, name string, args ...string) ([]byte, int, error) {
	path, err := resolveBinary(dirs, name, owner)
	if err != nil {
		return nil, -1, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C", "LANG=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var out limited
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, -1, err
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, 19)
	err = cmd.Wait()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return out.b.Bytes(), 0, nil
	case errors.As(err, &ee):
		return out.b.Bytes(), ee.ExitCode(), nil
	}
	return nil, -1, err
}

// limited keeps the first maxOut bytes written to it and discards the rest.
type limited struct{ b bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := maxOut - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// manager is a package manager the agent can read the pending updates of.
type manager string

const (
	apt manager = "apt"
	dnf manager = "dnf"
	apk manager = "apk"
)

// result is one count; security < 0 when it is not known.
type result struct {
	all, security int
	lists         time.Time
	failed        bool
}

type updates struct {
	s *Signals

	mu      sync.Mutex
	mgr     manager // "" until looked for; none when the host has none we read
	looked  bool
	sig     string
	lastRun time.Time
	res     *result
	running bool
}

func newUpdates(s *Signals) *updates { return &updates{s: s} }

// detect finds the package manager from the files that name it.
func (u *updates) detect() manager {
	if !u.looked {
		u.looked = true
		u.mgr = ""
		has := func(rel string) bool { _, err := os.Stat(u.s.path(rel)); return err == nil }
		switch {
		case has("var/lib/dpkg/status") && u.s.haveCmd("apt-get"):
			u.mgr = apt
		case (has("var/lib/rpm") || has("usr/lib/sysimage/rpm")) && (u.s.haveCmd("dnf") || u.s.haveCmd("yum")):
			u.mgr = dnf
		case has("lib/apk/db/installed") && u.s.haveCmd("apk"):
			u.mgr = apk
		}
	}
	return u.mgr
}

// haveCmd says whether a program is on the fixed path the agent runs the package managers with.
func (s *Signals) haveCmd(name string) bool {
	if s.o.Exec != nil {
		return true // a test's runner answers for every program it was given
	}
	_, err := resolveBinary(binDirs, name, 0)
	return err == nil
}

// signature changes when the installed packages or the lists do.
func (u *updates) signature(m manager) string {
	var parts []string
	src := signaturePaths[m]
	for _, rel := range append(append([]string{}, src.packages...), src.lists...) {
		for _, p := range u.s.glob(rel) {
			if fi, err := os.Stat(p); err == nil {
				parts = append(parts, p+"="+fi.ModTime().UTC().Format(time.RFC3339Nano))
			}
		}
	}
	return strings.Join(parts, ";")
}

// glob lists the files a path pattern (relative to the root, with at most the usual * and ?)
// names, in order; a path with no pattern is itself, when it exists.
func (s *Signals) glob(rel string) []string {
	m, err := filepath.Glob(s.path(rel))
	if err != nil {
		return nil
	}
	return m
}

// source is where a package manager keeps what the count depends on: the database of what is
// installed, and the lists (or repository metadata) of what could be. A path is a file or a
// directory, or a pattern. A directory's own time is changed by whatever creates or removes a
// file in it, including the count itself, so it names the lists only for a manager that offers
// nothing finer. The per-repository solv files sit at the root of the cache (baseos.solv, one beside
// each repository's own directory with its repodata), and "@System.solv", the installed set, is
// among them: dnf rewrites it after any package change, so it says nothing of the lists. dnf's cache directory is touched by every run of dnf, `--cacheonly check-update`
// included, and /var/lib/rpm is not touched at all when the database inside it is written to.
type source struct{ packages, lists []string }

var signaturePaths = map[manager]source{
	apt: {
		packages: []string{"var/lib/dpkg/status"},
		lists:    []string{"var/lib/apt/lists", "var/lib/apt/periodic/update-success-stamp"},
	},
	dnf: {
		packages: []string{
			"var/lib/rpm/rpmdb.sqlite", "usr/lib/sysimage/rpm/rpmdb.sqlite", // RHEL 9, Fedora
			"var/lib/rpm/Packages", "usr/lib/sysimage/rpm/Packages.db", // RHEL 8 and older, newer layouts
		},
		lists: []string{
			"var/cache/dnf/last_makecache", "var/cache/dnf/[^@]*.solv", "var/cache/dnf/*/repodata/repomd.xml",
			"var/cache/yum/*/*/*/repomd.xml", // yum on RHEL 7
		},
	},
	apk: {
		packages: []string{"lib/apk/db/installed"},
		lists:    []string{"var/cache/apk", "etc/apk/cache"},
	},
}

// listsTime is when the lists the count came from were last refreshed: the newest of the files
// that say so.
func (u *updates) listsTime(m manager) time.Time {
	var t time.Time
	for _, rel := range signaturePaths[m].lists {
		for _, p := range u.s.glob(rel) {
			if fi, err := os.Stat(p); err == nil && fi.ModTime().After(t) {
				t = fi.ModTime()
			}
		}
	}
	return t
}

// due decides, under the lock, whether a count should start now.
func (u *updates) due(now time.Time, m manager) bool {
	if u.running {
		return false
	}
	if u.res == nil && u.lastRun.IsZero() {
		return now.Sub(u.s.start) >= u.s.o.UpdatesAfter
	}
	return now.Sub(u.lastRun) >= Debounce && (u.res.failed || u.signature(m) != u.sig)
}

// refresh counts the pending updates now, and records the result.
func (u *updates) refresh(ctx context.Context) {
	u.mu.Lock()
	m := u.mgr
	u.mu.Unlock()
	run := u.s.o.Exec
	if run == nil {
		run = runReal
	}
	sig := u.signature(m)
	res := u.count(ctx, m, run)
	res.lists = u.listsTime(m)
	u.mu.Lock()
	u.res, u.sig, u.lastRun, u.running = &res, sig, u.s.o.Now(), false
	u.mu.Unlock()
	u.s.noteSecurity(res)
}

// noteSecurity keeps since when security updates have been pending.
func (s *Signals) noteSecurity(r result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.failed || r.security < 0:
	case r.security == 0 && s.state.SecuritySince != nil:
		s.state.SecuritySince = nil
		s.saveState()
	case r.security > 0 && s.state.SecuritySince == nil:
		now := s.o.Now()
		s.state.SecuritySince = &now
		s.saveState()
	}
}

func (u *updates) count(ctx context.Context, m manager, run Exec) result {
	switch m {
	case apt:
		out, exit, err := run(ctx, "apt-get", "-s", "-o", "Debug::NoLocking=1", "upgrade")
		if err != nil || exit != 0 {
			return result{failed: true, security: -1}
		}
		all, sec := parseApt(string(out))
		return result{all: all, security: sec}
	case dnf:
		bin := "dnf"
		if !u.s.haveCmd("dnf") {
			bin = "yum"
		}
		out, exit, err := run(ctx, bin, "-q", "--cacheonly", "check-update")
		if err != nil || (exit != 0 && exit != 100) {
			return result{failed: true, security: -1}
		}
		r := result{all: parseDnf(string(out)), security: -1}
		if sec, exit, err := run(ctx, bin, "-q", "--cacheonly", "check-update", "--security"); err == nil && (exit == 0 || exit == 100) {
			r.security = parseDnf(string(sec))
		}
		return r
	case apk:
		out, exit, err := run(ctx, "apk", "version", "-l", "<")
		if err != nil || exit != 0 {
			return result{failed: true, security: -1}
		}
		return result{all: parseApk(string(out)), security: -1}
	}
	return result{failed: true, security: -1}
}

// parseApt counts the "Inst" lines of a simulated upgrade, and those from a security suite:
//
//	Inst libssl3 [3.0.11-1] (3.0.13-1 Debian-Security:12/stable-security [amd64])
func parseApt(out string) (all, security int) {
	for _, l := range strings.Split(out, "\n") {
		if !strings.HasPrefix(l, "Inst ") {
			continue
		}
		all++
		if i := strings.Index(l, "("); i >= 0 && strings.Contains(strings.ToLower(l[i:]), "security") {
			security++
		}
	}
	return all, security
}

// parseDnf counts the package lines (name, version, repository) before the obsoleted ones.
func parseDnf(out string) int {
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "Obsoleting") {
			break
		}
		if f := strings.Fields(l); len(f) == 3 && strings.Contains(f[0], ".") && !strings.HasSuffix(l, ":") {
			n++
		}
	}
	return n
}

// parseApk counts the lines "name-1.0-r0 < 1.1-r0".
func parseApk(out string) int {
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, " < ") {
			n++
		}
	}
	return n
}

type updatesCollector struct{ s *Signals }

// Describe leaves epiak_system_source to systemCollector: a registry refuses two collectors that
// describe the same series, and the real agent registers both in one registry.
func (updatesCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{pendingDesc, listsDesc, secSinceDesc} {
		ch <- d
	}
}

// Collect emits the last count and, when a new one is due, starts it in the background: a round
// never waits for a package manager.
func (c updatesCollector) Collect(ch chan<- prometheus.Metric) {
	u := c.s.upd
	now := c.s.o.Now()
	u.mu.Lock()
	m := u.detect()
	if m == "" {
		u.mu.Unlock()
		ch <- prometheus.MustNewConstMetric(sourceDesc, prometheus.GaugeValue, 1, SourceUpdates, StateUnsupported)
		return
	}
	if u.due(now, m) {
		u.running = true
		go u.refresh(c.s.ctx) // ended with the agent: a count never outlives it
	}
	res := u.res
	u.mu.Unlock()
	switch {
	case res == nil:
		return // not counted yet: no series, no source; the screen says so
	case res.failed:
		ch <- prometheus.MustNewConstMetric(sourceDesc, prometheus.GaugeValue, 1, SourceUpdates, StateError)
		return
	}
	ch <- prometheus.MustNewConstMetric(sourceDesc, prometheus.GaugeValue, 1, SourceUpdates, StateOK)
	ch <- prometheus.MustNewConstMetric(pendingDesc, prometheus.GaugeValue, float64(res.all), "all")
	if res.security >= 0 {
		ch <- prometheus.MustNewConstMetric(pendingDesc, prometheus.GaugeValue, float64(res.security), "security")
	}
	if !res.lists.IsZero() {
		ch <- prometheus.MustNewConstMetric(listsDesc, prometheus.GaugeValue, float64(res.lists.Unix()))
	}
	c.s.mu.Lock()
	since := c.s.state.SecuritySince
	c.s.mu.Unlock()
	if since != nil && res.security > 0 {
		ch <- prometheus.MustNewConstMetric(secSinceDesc, prometheus.GaugeValue, float64(since.Unix()))
	}
}
