// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// OpenRC answers the state of a service on a host booted with OpenRC (Alpine), from the directories
// OpenRC keeps in /run/openrc, with nothing executed: a service is "started" while a file of its
// name is in started/, and "failed" while one is in failed/.
type OpenRC struct {
	// Root is prefixed to the paths read, for tests; "/" by default.
	Root string
}

func (o OpenRC) path(rel string) string {
	if o.Root == "" {
		return filepath.Join("/", rel)
	}
	return filepath.Join(o.Root, rel)
}

// Booted says whether OpenRC runs on this host: it writes its run state to /run/openrc.
func (o OpenRC) Booted() bool {
	fi, err := os.Stat(o.path("run/openrc/softlevel"))
	return err == nil && fi.Mode().IsRegular()
}

// UnitState is a service's load and active state in the words UnitState of Systemd uses, so the
// callers read both alike. A unit name is the service's name with ".service" after it; a service
// with no script in /etc/init.d is "not-found".
func (o OpenRC) UnitState(_ context.Context, unit string) (load, active string, err error) {
	if !o.Booted() {
		return "", "", ErrNoSystemd
	}
	name := strings.TrimSuffix(unit, ".service")
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		return "not-found", "", nil
	}
	if _, err := os.Stat(o.path("etc/init.d/" + name)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "not-found", "", nil
		}
		return "", "", err
	}
	exists := func(dir string) bool {
		_, err := os.Lstat(o.path("run/openrc/" + dir + "/" + name))
		return err == nil
	}
	switch {
	case exists("failed"):
		return "loaded", "failed", nil
	case exists("started"):
		return "loaded", "active", nil
	}
	return "loaded", "inactive", nil
}

// FailedUnits lists the services that have failed on this host, sorted: those OpenRC marked failed,
// and those it still holds as started whose daemon is verified gone (what "rc-status --crashed"
// reports, but stricter: see daemon). Read from /run/openrc
// and /proc, nothing executed. A host OpenRC did not boot gives ErrNoSystemd.
func (o OpenRC) FailedUnits(_ context.Context) ([]string, error) {
	if !o.Booted() {
		return nil, ErrNoSystemd
	}
	names := map[string]bool{}
	list := func(dir string) []os.DirEntry {
		ents, _ := os.ReadDir(o.path("run/openrc/" + dir))
		return ents
	}
	for _, e := range list("failed") {
		names[e.Name()] = true
	}
	for _, e := range list("started") {
		if names[e.Name()] || !ValidServiceName(e.Name()) {
			continue
		}
		for _, d := range list("daemons/" + e.Name()) {
			if o.daemon("run/openrc/daemons/"+e.Name()+"/"+d.Name()) == daemonGone {
				names[e.Name()] = true
				break
			}
		}
	}
	out := make([]string, 0, len(names))
	for n := range names {
		if ValidServiceName(n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ValidServiceName says whether n is a plain OpenRC service name: 1 to 64 letters, digits, "_", "."
// and "-", starting with a letter, digit or "_", so it is never an option, a path or ".", "..".
func ValidServiceName(n string) bool {
	if n == "" || len(n) > 64 || n[0] == '-' || n[0] == '.' {
		return false
	}
	for _, r := range n {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}

// Limits on what is read of files a service's own user may write.
const (
	maxRecord  = 4096
	maxPidfile = 64
	// A process that started this long after its pidfile was last written is not the daemon that
	// wrote it. The margin is far above any clock step the boot time (derived from the clock) can
	// show.
	reuseMargin = 60 * time.Second
)

type daemonState int

const (
	daemonUnknown daemonState = iota // not readable, not written yet, or ambiguous: not a failure
	daemonAlive
	daemonGone
)

// readLimited reads a file whole if it is at most limit bytes; a longer one is not read.
func readLimited(path string, limit int64) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, false
	}
	return b, true
}

// daemon says what is known of the daemon OpenRC recorded in a file of run/openrc/daemons. Only a
// daemon verified dead is gone: its pidfile names a pid that no process has, or a process that is
// clearly another one that took the pid. A record with no pidfile, a pidfile that is missing (a
// start that has not written it yet), empty or half written (a restart), or that names something
// that cannot be told apart, is unknown and not reported as failed. A process that exists but whose
// program is not the recorded one is alive unless it also started long after the pidfile was
// written: supervise-daemon's pidfile names the supervisor, not the program, so a different program
// alone proves nothing.
func (o OpenRC) daemon(rec string) daemonState {
	b, ok := readLimited(o.path(rec), maxRecord)
	if !ok {
		return daemonUnknown
	}
	var pidfile, exe string
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "pidfile="); ok {
			pidfile = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(l, "exec="); ok {
			exe = strings.TrimSpace(v)
		}
	}
	if pidfile == "" || !filepath.IsAbs(pidfile) || strings.ContainsRune(pidfile, 0) {
		return daemonUnknown
	}
	raw, ok := readLimited(o.path(pidfile), maxPidfile)
	if !ok {
		return daemonUnknown
	}
	f := strings.Fields(string(raw))
	if len(f) == 0 {
		return daemonUnknown
	}
	pid, err := strconv.Atoi(f[0])
	if err != nil || pid <= 0 {
		return daemonUnknown
	}
	proc := o.path("proc/" + strconv.Itoa(pid))
	if _, err := os.Stat(proc); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return daemonGone
		}
		return daemonUnknown
	}
	if o.pidReused(proc, o.path(pidfile), exe) {
		return daemonGone
	}
	return daemonAlive
}

// pidReused says, with clear evidence, that the process at proc is not the daemon that wrote the
// pidfile: its program is not the recorded one and it started more than reuseMargin after the
// pidfile's last write. Anything that cannot be read says no.
func (o OpenRC) pidReused(proc, pidfile, exe string) bool {
	if exe == "" {
		return false
	}
	link, err := os.Readlink(proc + "/exe")
	if err != nil || filepath.Base(link) == filepath.Base(exe) {
		return false
	}
	if comm, ok := readLimited(proc+"/comm", 64); !ok || strings.TrimSpace(string(comm)) == filepath.Base(exe) {
		return false
	}
	fi, err := os.Stat(pidfile)
	if err != nil {
		return false
	}
	started, ok := o.processStart(proc)
	return ok && started.After(fi.ModTime().Add(reuseMargin))
}

// processStart is when the process at proc started: the boot time of /proc/stat plus the start
// time in /proc/<pid>/stat, in clock ticks of 100 Hz (USER_HZ on Linux).
func (o OpenRC) processStart(proc string) (time.Time, bool) {
	st, ok := readLimited(proc+"/stat", 4096)
	if !ok {
		return time.Time{}, false
	}
	rest := string(st)
	rest = rest[strings.LastIndexByte(rest, ')')+1:]
	f := strings.Fields(rest)
	if len(f) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	sb, ok := readLimited(o.path("proc/stat"), 1<<20)
	if !ok {
		return time.Time{}, false
	}
	for _, l := range strings.Split(string(sb), "\n") {
		if v, ok := strings.CutPrefix(l, "btime "); ok {
			bt, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return time.Time{}, false
			}
			return time.Unix(bt, 0).Add(time.Duration(ticks) * 10 * time.Millisecond), true
		}
	}
	return time.Time{}, false
}

// InitUnits answers "which units failed" from systemd where it runs and from OpenRC where that
// booted the host, so one item and one alert serve both.
type InitUnits struct {
	Systemd UnitLister
	OpenRC  OpenRC
}

func (i InitUnits) FailedUnits(ctx context.Context) ([]string, error) {
	u, err := i.Systemd.FailedUnits(ctx)
	if errors.Is(err, ErrNoSystemd) {
		return i.OpenRC.FailedUnits(ctx)
	}
	return u, err
}

// Services lists the services OpenRC holds as started or failed (spec 118, FR-004), a started one
// whose daemon is gone as failed, as FailedUnits says. OpenRC has no timers: none is scheduled.
func (o OpenRC) Services(ctx context.Context) ([]agentproto.Service, error) {
	failed, err := o.FailedUnits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]agentproto.Service, 0, len(failed))
	seen := map[string]bool{}
	for _, n := range failed {
		seen[n] = true
		out = append(out, agentproto.Service{Unit: n, State: agentproto.ServiceFailed})
	}
	ents, _ := os.ReadDir(o.path("run/openrc/started"))
	for _, e := range ents {
		if n := e.Name(); !seen[n] && ValidServiceName(n) {
			seen[n] = true
			out = append(out, agentproto.Service{Unit: n, State: agentproto.ServiceActive})
		}
	}
	return out, nil
}

// ServiceLister lists the host's services for the report of spec 118.
type ServiceLister interface {
	Services(ctx context.Context) ([]agentproto.Service, error)
}

// Services lists the host's services from systemd where it runs and from OpenRC where that booted
// the host; a host with neither gives ErrNoSystemd.
func (i InitUnits) Services(ctx context.Context) ([]agentproto.Service, error) {
	if l, ok := i.Systemd.(ServiceLister); ok {
		list, err := l.Services(ctx)
		if !errors.Is(err, ErrNoSystemd) {
			return list, err
		}
	}
	return i.OpenRC.Services(ctx)
}

// FailedTasks lists the failed units a timer starts, where systemd runs: OpenRC has no timers.
func (i InitUnits) FailedTasks(ctx context.Context) ([]string, error) {
	if t, ok := i.Systemd.(TaskLister); ok {
		return t.FailedTasks(ctx)
	}
	return nil, nil
}
