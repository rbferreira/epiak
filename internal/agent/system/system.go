// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

// Package system reads what a Linux machine says about its own health that node_exporter does not
// (spec 087): the kernel's fault flags, whether a reboot is required, whether the last start
// followed a clean shutdown, the updates waiting in the package manager's local caches, and the
// OOM kills the kernel log names. It is the agent's `system` and `updates` collectors, and the
// source of the host events the agent reports.
//
// Everything is read, nothing is changed, and nothing uses the network. Files are opened without
// following symbolic links and with a size cap; text from the kernel log is reduced to fixed
// fields before it is kept.
package system

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Source names, the values of the `source` label of epiak_system_source.
const (
	SourceTaint          = "taint"
	SourceRebootRequired = "reboot_required"
	SourceShutdown       = "shutdown"
	SourceUpdates        = "updates"
	SourceHostKernel     = "host_kernel"
	// Part 2: the collectors that send their data in Results rather than as series say how they
	// could read it here.
	SourceListeners = "listeners"
	SourceFirewall  = "firewall"
)

// States of a source.
const (
	StateOK          = "ok"
	StateUnsupported = "unsupported"
	StateContainer   = "container"
	StateError       = "error"
)

// maxFile bounds what is read from any file of /proc, /sys or /run; maxVmstat what is read of
// /proc/vmstat, which is longer than 4 KiB on a kernel with the usual options and keeps growing
// with each release.
const (
	maxFile   = 4 << 10
	maxVmstat = 64 << 10
)

// taintFlags are the fault bits of /proc/sys/kernel/tainted that are emitted. The others (a
// proprietary or out-of-tree module, as ZFS on a Proxmox node, a forced load, a staging driver) are
// facts about how the machine is set up, not faults, and are never emitted.
var taintFlags = []struct {
	Bit  uint
	Name string
}{{4, "machine_check"}, {5, "bad_page"}, {7, "oops"}, {9, "warning"}, {14, "soft_lockup"}}

// Options configure Signals; zero fields take the host's defaults.
type Options struct {
	// Root is prefixed to every path read, for tests; "/" by default.
	Root string
	// StateDir keeps system.json and the shutdown marker; empty keeps state in memory only.
	StateDir string
	// Sealed is true in a container: the kernel is the node's, so its signals are not ours.
	Sealed bool
	// Kmsg is the kernel log device; "/dev/kmsg" by default, "-" never reads it.
	Kmsg string
	Now  func() time.Time
	Log  *slog.Logger
	// Exec runs the package manager's commands; nil runs them for real. Tests pass a recorded one.
	Exec Exec
	// UpdatesAfter is how long after the agent started the first count runs; one minute by default.
	UpdatesAfter time.Duration
}

// Signals holds what the agent knows about the machine between rounds.
type Signals struct {
	o     Options
	start time.Time

	mu      sync.Mutex
	state   state
	boot    string // the boot id of this boot; empty when unreadable or sealed
	bootErr bool
	kmsg    *kmsgReader
	kmsgOff bool // the kernel log cannot be read: the vmstat fallback applies
	oomSeen *uint64
	oomHint *oomHint // the last "oom-kill:" line, until its victim's line arrives
	faults  faults   // the kernel's faults read in the log
	// logOpener opens the kernel log in a test; nil opens Options.Kmsg.
	logOpener func(start bool) (*kmsgReader, error)
	dirty     bool
	upd       *updates
	ctx       context.Context // ended by Stop: the package manager commands go with the agent
	cancel    context.CancelFunc
}

// state is system.json.
type state struct {
	BootID        string                 `json:"boot_id"`
	LastClean     *bool                  `json:"last_shutdown_clean,omitempty"`
	SecuritySince *time.Time             `json:"security_since,omitempty"`
	Pending       []agentproto.HostEvent `json:"pending,omitempty"`
	// FaultSeq is the highest record of the kernel log of boot BootID examined for faults.
	FaultSeq uint64 `json:"fault_seq,omitempty"`
}

// New reads the saved state, works out whether this start follows a reboot and, when it does,
// queues the reboot event. It consumes the shutdown marker: a marker survives only until the next
// start, so an agent that was stopped for an update and then lived through a crash is not
// mistaken for one that shut down cleanly (FR-005).
func New(o Options) *Signals {
	if o.Root == "" {
		o.Root = "/"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.Kmsg == "" {
		o.Kmsg = "/dev/kmsg"
	}
	if o.UpdatesAfter == 0 {
		o.UpdatesAfter = time.Minute
	}
	s := &Signals{o: o, start: o.Now()}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.upd = newUpdates(s)
	// Also a container's: it keeps since when security updates have been pending, which must
	// survive the agent's restarts or a week of waiting never adds up.
	s.loadState()
	if o.Sealed {
		return s
	}
	marker := s.takeMarker()
	id, err := s.readText("proc/sys/kernel/random/boot_id")
	if err != nil || id == "" {
		s.bootErr = true
		s.state.FaultSeq = 0 // the boot is unknown: its log is read whole
		return s
	}
	s.boot = id
	if s.state.BootID != id {
		s.state.FaultSeq = 0 // a new boot numbers its log from the start
	}
	switch {
	case s.state.BootID == "":
		// The first start on this machine: a baseline, no verdict.
	case s.state.BootID != id:
		clean := marker == s.state.BootID && marker != ""
		s.state.LastClean = &clean
		shutdown := agentproto.ShutdownUnclean
		if clean {
			shutdown = agentproto.ShutdownClean
		}
		s.raise(agentproto.HostEvent{Key: "reboot:" + short(id), At: s.bootTime(), Kind: agentproto.EventReboot,
			Detail: map[string]string{"shutdown": shutdown}})
	}
	s.state.BootID = id
	s.saveState()
	return s
}

// short is a stable short name for a boot, so an event's key names it without carrying the id.
func short(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:4])
}

// bootTime is when this boot began: now less the uptime, or now when the uptime is unreadable.
func (s *Signals) bootTime() time.Time {
	now := s.o.Now()
	b, err := s.readText("proc/uptime")
	if err != nil {
		return now
	}
	f, _, _ := strings.Cut(b, " ")
	up, err := strconv.ParseFloat(f, 64)
	if err != nil || up < 0 {
		return now
	}
	return now.Add(-time.Duration(up * float64(time.Second))).Truncate(time.Second)
}

func (s *Signals) path(rel string) string { return filepath.Join(s.o.Root, rel) }

// readText reads a small file without following a symbolic link in its last element.
func (s *Signals) readText(rel string) (string, error) { return s.readTextMax(rel, maxFile) }

// readTextMax is readText with its own size cap.
func (s *Signals) readTextMax(rel string, limit int64) (string, error) {
	f, err := os.OpenFile(s.path(rel), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	return strings.TrimSpace(string(b)), err
}

// Stop writes the shutdown marker: the agent was stopped by the system, which is what a clean
// shutdown or a planned restart of the service looks like from here. Call it first when the
// agent is told to stop.
func (s *Signals) Stop() {
	s.cancel()
	if s.o.StateDir == "" || s.boot == "" {
		return
	}
	b, _ := json.Marshal(map[string]string{"boot_id": s.boot})
	_ = writeFile(filepath.Join(s.o.StateDir, "shutdown.json"), b)
}

// takeMarker returns the boot the last stop named and removes the marker.
func (s *Signals) takeMarker() string {
	if s.o.StateDir == "" {
		return ""
	}
	p := filepath.Join(s.o.StateDir, "shutdown.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	_ = os.Remove(p)
	var m struct {
		BootID string `json:"boot_id"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	return m.BootID
}

func (s *Signals) loadState() {
	if s.o.StateDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.o.StateDir, "system.json"))
	if err != nil {
		return
	}
	var st state
	if json.Unmarshal(b, &st) == nil {
		s.state = st
	}
}

// saveState is called with s.mu held, or before the Signals is shared.
func (s *Signals) saveState() {
	s.dirty = false
	if s.o.StateDir == "" {
		return
	}
	b, err := json.Marshal(s.state)
	if err == nil {
		err = writeFile(filepath.Join(s.o.StateDir, "system.json"), b)
	}
	if err != nil {
		s.o.Log.Warn("saving the system state failed", "err", err)
	}
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// raise queues an event for delivery; the oldest go first when the agent has been cut off long.
func (s *Signals) raise(e agentproto.HostEvent) {
	for _, p := range s.state.Pending {
		if p.Key == e.Key {
			return
		}
	}
	s.dirty = true
	s.state.Pending = append(s.state.Pending, e)
	if over := len(s.state.Pending) - agentproto.MaxEvents; over > 0 {
		s.state.Pending = s.state.Pending[over:]
	}
}

// Pending returns the events the server has not taken yet, oldest first.
func (s *Signals) Pending() []agentproto.HostEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.state.Pending)
}

// Delivered forgets the events with these keys: the server has them.
func (s *Signals) Delivered(keys []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Pending = slices.DeleteFunc(s.state.Pending, func(e agentproto.HostEvent) bool { return slices.Contains(keys, e.Key) })
	s.saveState()
}

// System is the collector of the kernel's fault flags, the reboot marker and the shutdown verdict.
func (s *Signals) System() prometheus.Collector { return systemCollector{s} }

// Updates is the collector of pending updates.
func (s *Signals) Updates() prometheus.Collector { return updatesCollector{s} }

var (
	taintDesc    = prometheus.NewDesc("epiak_kernel_taint", "A kernel fault flag set in /proc/sys/kernel/tainted (1); absent when none is.", []string{"flag"}, nil)
	rebootDesc   = prometheus.NewDesc("epiak_reboot_required", "1 when a reboot is required, 0 when it is not; absent when the host cannot tell.", nil, nil)
	sinceDesc    = prometheus.NewDesc("epiak_reboot_required_since_timestamp_seconds", "Since when a reboot has been required.", nil, nil)
	cleanDesc    = prometheus.NewDesc("epiak_last_shutdown_clean", "Whether the shutdown before the last reboot the agent saw was clean (1) or not (0); absent until it saw one.", nil, nil)
	sourceDesc   = prometheus.NewDesc("epiak_system_source", "How a system signal could be read: ok, unsupported, container or error.", []string{"source", "state"}, nil)
	pendingDesc  = prometheus.NewDesc("epiak_updates_pending", "Updates waiting in the package manager's caches, all or security.", []string{"kind"}, nil)
	listsDesc    = prometheus.NewDesc("epiak_updates_lists_timestamp_seconds", "When the package lists the count came from were refreshed.", nil, nil)
	secSinceDesc = prometheus.NewDesc("epiak_updates_security_since_timestamp_seconds", "When the agent first counted the security updates still pending.", nil, nil)
)

// SourceMetric is epiak_system_source for a source and its state, for the collectors that live
// beside this package (listeners, firewall). They leave its description to systemCollector: a
// registry refuses two collectors that describe the same series.
func SourceMetric(source, state string) prometheus.Metric {
	return prometheus.MustNewConstMetric(sourceDesc, prometheus.GaugeValue, 1, source, state)
}

// CleanName cuts a name that came from the machine to n characters of the ones that are safe to
// show and send: the same reduction the OOM events' process names get.
func CleanName(s string, n int) string { return clean(s, n) }

type systemCollector struct{ s *Signals }

func (systemCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{taintDesc, rebootDesc, sinceDesc, cleanDesc, sourceDesc} {
		ch <- d
	}
}

func (c systemCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	source := func(name, state string) {
		ch <- prometheus.MustNewConstMetric(sourceDesc, prometheus.GaugeValue, 1, name, state)
	}
	if s.o.Sealed {
		source(SourceHostKernel, StateContainer)
	} else {
		s.collectKernel(ch, source)
	}
	req, since, st := s.rebootRequired()
	source(SourceRebootRequired, st)
	if st == StateOK {
		v := 0.0
		if req {
			v = 1
		}
		ch <- prometheus.MustNewConstMetric(rebootDesc, prometheus.GaugeValue, v)
		if req {
			ch <- prometheus.MustNewConstMetric(sinceDesc, prometheus.GaugeValue, float64(since.Unix()))
		}
	}
}

// collectKernel emits what is the host kernel's own: the fault flags, the shutdown verdict, and
// reads the kernel log.
func (s *Signals) collectKernel(ch chan<- prometheus.Metric, source func(name, state string)) {
	txt, err := s.readText("proc/sys/kernel/tainted")
	bits, perr := strconv.ParseUint(txt, 10, 64)
	switch {
	case err != nil || perr != nil:
		source(SourceTaint, StateError)
	default:
		source(SourceTaint, StateOK)
		for _, f := range taintFlags {
			if bits&(1<<f.Bit) != 0 {
				ch <- prometheus.MustNewConstMetric(taintDesc, prometheus.GaugeValue, 1, f.Name)
			}
		}
	}
	if s.bootErr {
		source(SourceShutdown, StateError)
	} else {
		source(SourceShutdown, StateOK)
		if s.state.LastClean != nil {
			v := 0.0
			if *s.state.LastClean {
				v = 1
			}
			ch <- prometheus.MustNewConstMetric(cleanDesc, prometheus.GaugeValue, v)
		}
	}
	s.readOOM()
	if s.dirty {
		s.saveState()
	}
}

// rebootRequired says whether a reboot is required, since when, and how the answer was found. The
// marker some distributions write is the authority; without it the answer is the kernel files
// (FR-004), which is a statement only where a kernel can be found.
func (s *Signals) rebootRequired() (required bool, since time.Time, state string) {
	for _, m := range []string{"run/reboot-required", "var/run/reboot-required"} {
		if fi, err := os.Lstat(s.path(m)); err == nil && fi.Mode().IsRegular() {
			return true, fi.ModTime(), StateOK
		}
	}
	if s.o.Sealed {
		return false, time.Time{}, StateUnsupported
	}
	return s.newerKernel()
}

func (s *Signals) newerKernel() (bool, time.Time, string) {
	running, err := s.readText("proc/sys/kernel/osrelease")
	if err != nil || running == "" {
		return false, time.Time{}, StateError
	}
	rv, rflavor := parseKernel(running)
	if len(rv) == 0 {
		return false, time.Time{}, StateUnsupported
	}
	var best []int
	var bestAt time.Time
	seen := false
	for _, dir := range []string{"usr/lib/modules", "lib/modules"} {
		es, err := os.ReadDir(s.path(dir))
		if err != nil {
			continue
		}
		for i, e := range es {
			if i >= 64 {
				break
			}
			v, flavor := parseKernel(e.Name())
			if len(v) == 0 || flavor != rflavor {
				continue
			}
			seen = true
			if compare(v, best) > 0 {
				best = v
				if fi, err := e.Info(); err == nil {
					bestAt = fi.ModTime()
				}
			}
		}
		if seen {
			break
		}
	}
	if !seen {
		return false, time.Time{}, StateUnsupported
	}
	if compare(best, rv) > 0 {
		return true, bestAt, StateOK
	}
	return false, time.Time{}, StateOK
}

// parseKernel splits a kernel release such as 6.8.12-4-pve into its numeric version (6, 8, 12, 4)
// and its flavor, the last purely alphabetic part ("pve", "generic", "lts"; "" when there is
// none), so a machine that runs one flavor is never compared with another.
func parseKernel(release string) (version []int, flavor string) {
	parts := strings.FieldsFunc(release, func(r rune) bool { return r == '.' || r == '-' })
	counting := true
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err == nil && counting {
			version = append(version, n)
			continue
		}
		counting = false
		if p != "" && strings.Trim(p, "abcdefghijklmnopqrstuvwxyz") == "" {
			flavor = p
		}
	}
	return version, flavor
}

// compare orders two numeric versions; a missing part is smaller than a present one.
func compare(a, b []int) int {
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := -1, -1
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
