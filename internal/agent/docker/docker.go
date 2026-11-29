// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

// Package docker reads a host's containers from its container engine, Docker or Podman's Docker
// API, for the agent's docker collector (spec 081, ADR-0019). Each collection round lists the
// containers, inspects only those that changed, reads the exits since the last round from the
// engine's events and the usage of the running ones from their cgroup v2 files. It emits the
// epiak_docker_* and epiak_container_* series and keeps the container list the agent reports.
//
// The engine is read through a GET-only client restricted to four paths (client.go); nothing is
// ever started, stopped or executed. Environment variables are never read, and of the labels only
// agentproto.ContainerLabels.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// DefaultSockets are the engine sockets tried in order: rootful Docker, then rootful Podman.
// Rootless engines (a socket under /run/user/<uid>) are not read.
var DefaultSockets = []string{"/var/run/docker.sock", "/run/podman/podman.sock"}

// dockerUnit is the unit whose socket activation must not be triggered: connecting to the socket
// of a deliberately stopped docker.service starts Docker again.
const dockerUnit = "docker.service"

const (
	// budget bounds a whole round, so a hung engine never holds the node metrics back.
	budget = 8 * time.Second
	// versionEvery is how often the engine's version is asked again.
	versionEvery = time.Hour
	// fullInspectEvery rounds every container is inspected, changed or not, so a change no event
	// and no state told (the engine's backlog overflowed) is seen within minutes.
	fullInspectEvery = 10
	// stateKeep is how long a container not seen any more is remembered in the state file.
	stateKeep = 30 * 24 * time.Hour
	// stateMax is how many containers the state file keeps, the longest unseen forgotten first, and
	// maxStateFile what is read back of it: 2,000 entries are well under it even with the longest
	// names. A host that creates containers by the hundred a day would otherwise outgrow its own file.
	stateMax     = 2000
	maxStateFile = 4 << 20
)

// Options configure a Collector; zero fields take the host's defaults.
type Options struct {
	Sockets []string // DefaultSockets
	Proc    string   // /proc
	Cgroup  string   // /sys/fs/cgroup
	// StateFile keeps, across agent restarts, each container's image and how it last exited, so an
	// image changed while the agent was down is seen and a container down before a restart stays
	// down. Empty keeps them in memory only.
	StateFile string
	// UnitState asks systemd for a unit's load and active states; nil never asks.
	UnitState func(ctx context.Context, unit string) (load, active string, err error)
	Now       func() time.Time
	Log       *slog.Logger
}

// Collector is the docker collector. It is a prometheus.Collector whose Collect runs one round.
type Collector struct {
	o Options

	mu     sync.Mutex
	conns  map[string]*conn // by socket, each engine's client and what is known of it
	sel    *conn            // the engine being read; nil before the first answer
	rounds int
	since  time.Time         // events are read from here; zero before the first round
	cache  map[string]cached // by engine id
	track  map[string]*tracked
	saved  savedState
	dirty  bool
	report *agentproto.ContainerReport // the last round's list
	sent   *agentproto.ContainerReport

	sendMu sync.Mutex // one report in flight at a time
}

// conn is one engine socket: its client, its version and whether its last failure was logged.
type conn struct {
	socket  string
	cl      *client
	engine  version
	at      time.Time // when the version was asked
	failing bool      // the last attempt failed: logged once, not every minute
	busy    bool      // it listed containers at the last attempt: kept while it does
}

type cached struct {
	key string // state and health hint: a change asks for an inspect
	in  inspect
}

// tracked are the counters of one container, by name, from zero at the agent's start.
type tracked struct {
	exits, ooms float64
	startedAt   time.Time // StartedAt last seen
	wasRunning  bool      // it ran at the previous round
	oomID       string    // the cgroup whose oom_kill was read last: engine id and start
	oomStart    time.Time
	oomLast     float64
}

// savedState is the state file.
type savedState struct {
	Containers map[string]*savedContainer `json:"containers"`
}

type savedContainer struct {
	ImageID        string     `json:"image_id"`
	ImageChangedAt *time.Time `json:"image_changed_at,omitempty"`
	Exit           *savedExit `json:"exit,omitempty"`
	Seen           time.Time  `json:"seen"`
}

type savedExit struct {
	FinishedAt time.Time `json:"finished_at"`
	Requested  *bool     `json:"requested,omitempty"`
}

// New returns a Collector and reads its state file.
func New(o Options) *Collector {
	if o.Sockets == nil {
		o.Sockets = DefaultSockets
	}
	if o.Proc == "" {
		o.Proc = "/proc"
	}
	if o.Cgroup == "" {
		o.Cgroup = "/sys/fs/cgroup"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	c := &Collector{o: o, conns: map[string]*conn{}, cache: map[string]cached{}, track: map[string]*tracked{},
		saved: savedState{Containers: map[string]*savedContainer{}}}
	if o.StateFile != "" {
		b, err := readAtMost(o.StateFile, maxStateFile)
		var s savedState
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			o.Log.Warn("the containers' state file cannot be read; starting without it", "file", o.StateFile, "err", err)
		case json.Unmarshal(b, &s) != nil || s.Containers == nil:
			o.Log.Warn("the containers' state file is not understood; starting without it", "file", o.StateFile)
		default:
			c.saved = s
		}
	}
	return c
}

// Describe sends nothing: the series depend on the host's containers (an unchecked collector).
func (c *Collector) Describe(chan<- *prometheus.Desc) {}

// Collect runs one round and sends its series.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	for _, m := range c.round() {
		ch <- m
	}
}

// Pending is the container list when it changed since it was last marked sent, nil otherwise.
func (c *Collector) Pending() *agentproto.ContainerReport {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.report == nil || c.report == c.sent {
		return nil
	}
	return c.report
}

// MarkSent records that r reached the server. A list that is no longer the current one is not
// recorded: the newer one is still to be sent.
func (c *Collector) MarkSent(r *agentproto.ContainerReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r == c.report {
		c.sent = r
	}
}

// Report sends the pending list with send and marks it sent when that succeeds. Reports do not
// overlap: one called while another is in flight returns at once, the next round sends what is
// pending then, so a slow server never piles up senders or lets an older list land after a newer.
func (c *Collector) Report(ctx context.Context, send func(context.Context, *agentproto.ContainerReport) error) {
	if !c.sendMu.TryLock() {
		return
	}
	defer c.sendMu.Unlock()
	if r := c.Pending(); r != nil && send(ctx, r) == nil {
		c.MarkSent(r)
	}
}

// Reconnected sends the list again after a connection: the server may not have it. It waits for a
// report in flight first, which would otherwise mark the list sent after the request to resend.
func (c *Collector) Reconnected(ctx context.Context, send func(context.Context, *agentproto.ContainerReport) error) {
	c.sendMu.Lock()
	c.Resend()
	c.sendMu.Unlock()
	c.Report(ctx, send)
}

// Resend makes the next Pending return the list again: after a connection, the server may not
// have it.
func (c *Collector) Resend() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = nil
}

// round reads the engine once. No socket: no series at all, the collector is off on this host.
// An engine that cannot be read: epiak_docker_up 0 and nothing else, so its containers are
// unknown, never stopped or gone.
//
// One engine is read at a time (spec 081, "Podman"). The sockets are tried in order and the first
// engine that answers and has containers is read; when none has containers, the first that
// answers. So Docker installed but stopped or unused does not hide Podman, and an engine with
// containers is not left for an empty one. The engine being read is tried first, so it keeps its
// place while it has containers; every engine socket is asked each round, for epiak_container_engine_up.
func (c *Collector) round() []prometheus.Metric {
	c.mu.Lock()
	defer c.mu.Unlock()
	socks := c.present()
	if len(socks) == 0 {
		c.sel = nil
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	now := c.o.Now()
	if c.sel != nil && c.sel.busy && slices.Contains(socks, c.sel.socket) {
		socks = slices.DeleteFunc(slices.Clone(socks), func(s string) bool { return s == c.sel.socket })
		socks = append([]string{c.sel.socket}, socks...)
	}
	var engineUps []prometheus.Metric
	engineUp := func(cn *conn, up bool) {
		if len(socks) > 1 {
			engineUps = append(engineUps, prometheus.MustNewConstMetric(engineUpDesc, prometheus.GaugeValue, b2f(up), cn.kind()))
		}
	}
	var pick, fallback *conn
	for _, s := range socks {
		cn := c.connFor(s)
		n, err := c.probe(ctx, cn, now)
		engineUp(cn, err == nil)
		if err != nil {
			continue
		}
		cn.busy = n > 0
		switch {
		case n > 0 && pick == nil:
			pick = cn
		case n == 0 && fallback == nil:
			fallback = cn
		}
	}
	if pick == nil {
		pick = fallback
	}
	if pick == nil {
		return append(down(), engineUps...)
	}
	if pick != c.sel {
		// A different engine: its containers are not the last one's, so the baseline starts over.
		if c.sel != nil {
			c.o.Log.Info("reading another container engine", "socket", pick.socket, "was", c.sel.socket)
		}
		c.sel, c.since, c.cache, c.track = pick, time.Time{}, map[string]cached{}, map[string]*tracked{}
	}
	ms, err := c.read(ctx, now)
	if err != nil {
		c.logOnce(pick, err)
		return append(down(), engineUps...)
	}
	c.persist(now)
	return append(ms, engineUps...)
}

// kind is the engine label of a socket: Podman's by its path, until its version says otherwise.
func (cn *conn) kind() string {
	if cn.engine.podman() || cn.engine.Version == "" && strings.Contains(cn.socket, "podman") {
		return agentproto.EnginePodman
	}
	return agentproto.EngineDocker
}

func (c *Collector) connFor(socket string) *conn {
	cn := c.conns[socket]
	if cn == nil {
		cn = &conn{socket: socket, cl: newClient(socket)}
		c.conns[socket] = cn
	}
	return cn
}

// probe asks one engine whether it answers and how many containers it lists. A Docker stopped on
// purpose is not touched.
func (c *Collector) probe(ctx context.Context, cn *conn, now time.Time) (int, error) {
	if cn.socket == DefaultSockets[0] && c.stoppedOnPurpose(ctx) {
		err := errors.New("docker.service is stopped; its socket is not touched, so systemd does not start it")
		c.logOnce(cn, err)
		return 0, err
	}
	if cn.at.IsZero() || now.Sub(cn.at) >= versionEvery {
		v, err := cn.cl.negotiate(ctx)
		if err != nil {
			cn.at = time.Time{}
			c.logOnce(cn, err)
			return 0, err
		}
		cn.engine, cn.at = v, now
	}
	list, err := cn.cl.list(ctx)
	if err != nil {
		c.logOnce(cn, err)
		return 0, err
	}
	if cn.failing {
		c.o.Log.Info("the container engine answers again", "socket", cn.socket)
		cn.failing = false
	}
	return len(list), nil
}

// logOnce logs a failing engine the first time only.
func (c *Collector) logOnce(cn *conn, err error) {
	if !cn.failing {
		c.o.Log.Warn("the container engine cannot be read", "socket", cn.socket, "err", err)
		cn.failing = true
	}
}

// present are the candidate sockets that exist, in order.
func (c *Collector) present() []string {
	var out []string
	for _, s := range c.o.Sockets {
		if fi, err := os.Stat(s); err == nil && fi.Mode()&os.ModeSocket != 0 {
			out = append(out, s)
		}
	}
	return out
}

// stoppedOnPurpose reports whether systemd has docker.service loaded and not running, in which
// case connecting would start it through docker.socket.
func (c *Collector) stoppedOnPurpose(ctx context.Context) bool {
	if c.o.UnitState == nil {
		return false
	}
	load, active, err := c.o.UnitState(ctx, dockerUnit)
	if err != nil {
		return false // no systemd to ask: connect
	}
	return load == "loaded" && (active == "inactive" || active == "failed")
}

// view is one listed container with what the agent knows of it.
type view struct {
	s    summary
	in   inspect
	name string // identity
}

// running reports whether the container runs. A paused container does not.
func (v view) running() bool { return v.s.State == "running" }

// read is one successful round.
func (c *Collector) read(ctx context.Context, now time.Time) ([]prometheus.Metric, error) {
	list, err := c.sel.cl.list(ctx)
	if err != nil {
		return nil, err
	}
	first := c.since.IsZero()
	var evs []event
	eventsOK := false
	if !first {
		// Both ends of the engine's range are inclusive: the last round took what happened up to
		// its own now, so this one starts a nanosecond after it, or an event exactly on the boundary
		// would be counted twice.
		if evs, err = c.sel.cl.events(ctx, c.since.Add(time.Nanosecond), now); err == nil {
			eventsOK = true
		} else if ctx.Err() != nil {
			return nil, err
		}
	}
	c.rounds++
	full := c.rounds%fullInspectEvery == 0
	named := map[string]bool{}
	for _, e := range evs {
		named[e.Actor.ID] = true
	}
	fresh := make(map[string]cached, len(list))
	var views []view
	for _, s := range list {
		key := s.State + "|" + s.healthHint()
		old, ok := c.cache[s.ID]
		if !ok || old.key != key || named[s.ID] || full {
			in, err := c.sel.cl.inspectOne(ctx, s.ID)
			switch {
			case err == nil:
				old, ok = cached{key: key, in: in}, true
			case ctx.Err() != nil:
				return nil, ctx.Err()
			}
			// A container removed between the list and its inspect keeps what was known, or is
			// left out until the next round.
		}
		if ok {
			fresh[s.ID] = old
			views = append(views, view{s: s, in: old.in})
		}
	}
	if len(list) > 0 && len(views) == 0 {
		return nil, errors.New("docker: containers are listed but none can be inspected")
	}
	name(views)

	// Running first, then by name: past the cap the stopped ones are left out first.
	slices.SortFunc(views, func(a, b view) int {
		if a.running() != b.running() {
			if a.running() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	omitted := 0
	if len(views) > agentproto.MaxContainers {
		omitted, views = len(views)-agentproto.MaxContainers, views[:agentproto.MaxContainers]
	}
	exits, err := c.exits(ctx, views, evs)
	if err != nil {
		return nil, err
	}
	c.cache, c.since = fresh, now
	v2 := cgroupV2(c.o.Cgroup)
	var ms []prometheus.Metric
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ms = append(ms, prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...))
	}
	counter := func(d *prometheus.Desc, v float64, labels ...string) {
		ms = append(ms, prometheus.MustNewConstMetric(d, prometheus.CounterValue, v, labels...))
	}
	gauge(upDesc, 1)
	gauge(containersDesc, float64(len(list)))
	gauge(omittedDesc, float64(omitted))
	live := map[string]bool{}
	out := make([]agentproto.Container, 0, len(views))
	for _, v := range views {
		live[v.name] = true
		tr := c.track[v.name]
		if tr == nil {
			tr = &tracked{}
			c.track[v.name] = tr
		}
		seen := exits[v.name]
		if seen == nil {
			seen = &exitsSeen{}
		}
		tr.exits += float64(seen.unrequested)
		started := v.in.State.StartedAt
		// It ran at the last round, has a new start and no event said how it ended: one exit at
		// least. One that was not running then (stopped, or waiting out a restart backoff) had its
		// exit counted from the events of that round, or was asked for.
		if v.running() && tr.wasRunning && !first && !tr.startedAt.IsZero() && !started.Equal(tr.startedAt) && seen.dies == 0 {
			tr.exits++
		}
		tr.wasRunning = v.running()
		if !started.IsZero() {
			tr.startedAt = started
		}
		sv := c.savedFor(v.name, now)
		imageID := v.in.Image
		if imageID == "" {
			imageID = v.s.ImageID
		}
		if sv.ImageID != "" && imageID != "" && sv.ImageID != imageID {
			at := now
			sv.ImageChangedAt, c.dirty = &at, true
		}
		if imageID != "" && sv.ImageID != imageID {
			sv.ImageID, c.dirty = imageID, true
		}

		cont := project(v)
		labels := []string{v.name}
		gauge(infoDesc, 1, v.name, v.s.Image, v.s.Labels["com.docker.compose.project"], v.s.Labels["com.docker.compose.service"])
		gauge(runningDesc, b2f(v.running()), labels...)
		counter(exitsDesc, tr.exits, labels...)
		if sv.ImageChangedAt != nil {
			gauge(imageChangedDesc, float64(sv.ImageChangedAt.Unix()), labels...)
		}
		if v.running() {
			if sv.Exit != nil {
				sv.Exit, c.dirty = nil, true
			}
			if !started.IsZero() {
				gauge(startedDesc, float64(started.Unix()), labels...)
			}
			switch v.in.health() {
			case "healthy":
				gauge(healthyDesc, 1, labels...)
			case "unhealthy":
				gauge(healthyDesc, 0, labels...)
			}
			c.usage(&ms, v, tr, seen.oomEvents, first, v2)
		} else if finished := v.in.State.FinishedAt; !finished.IsZero() {
			// How it exited: from this round's events, from the state file when it is the same
			// exit, unknown otherwise (the first round's containers, an exit no event told).
			var requested *bool
			switch {
			case seen.last != nil:
				requested = seen.last.verdict()
			case sv.Exit != nil && sv.Exit.FinishedAt.Equal(finished):
				requested = sv.Exit.Requested
			}
			if sv.Exit == nil || !sv.Exit.FinishedAt.Equal(finished) || !reflect.DeepEqual(sv.Exit.Requested, requested) {
				sv.Exit, c.dirty = &savedExit{FinishedAt: finished, Requested: requested}, true
			}
			gauge(lastExitDesc, float64(v.in.State.ExitCode), labels...)
			if requested != nil {
				gauge(exitRequestedDesc, b2f(*requested), labels...)
			}
			cont.ExitRequested = requested
		}
		tr.ooms += seen.oomEvents
		counter(oomDesc, tr.ooms, labels...)
		out = append(out, cont)
	}
	for n := range c.track {
		if !live[n] {
			delete(c.track, n)
		}
	}
	slices.SortFunc(out, func(a, b agentproto.Container) int { return strings.Compare(a.Name, b.Name) })
	engine := agentproto.EngineDocker
	if c.sel.engine.podman() {
		engine = agentproto.EnginePodman
	}
	rep := &agentproto.ContainerReport{Version: agentproto.ContainerReportVersion, Engine: engine,
		EngineVersion: c.sel.engine.Version, At: now, CgroupV2: v2, Containers: out, Omitted: omitted}
	if !sameReport(c.report, rep) {
		c.report = rep
	}
	if !eventsOK && !first {
		c.o.Log.Debug("the engine's events could not be read; exits are inferred from start times", "socket", c.sel.socket)
	}
	return ms, nil
}

// usage adds a running container's cgroup and network series. The OOM kills count the larger of
// what the cgroup's memory.events says and the engine's oom events, from zero at the first round.
func (c *Collector) usage(ms *[]prometheus.Metric, v view, tr *tracked, oomEvents float64, first, v2 bool) {
	gauge := func(d *prometheus.Desc, x float64, labels ...string) {
		*ms = append(*ms, prometheus.MustNewConstMetric(d, prometheus.GaugeValue, x, labels...))
	}
	counter := func(d *prometheus.Desc, x float64, labels ...string) {
		*ms = append(*ms, prometheus.MustNewConstMetric(d, prometheus.CounterValue, x, labels...))
	}
	pid := v.in.State.Pid
	if v2 && pid > 0 {
		if dir, err := cgroupDir(c.o.Proc, c.o.Cgroup, pid); err == nil {
			u := readUsage(dir)
			if u.hasCPU {
				counter(cpuDesc, u.cpuUser, v.name, "user")
				counter(cpuDesc, u.cpuSystem, v.name, "system")
			}
			if u.cpuLimit > 0 {
				gauge(cpuLimitDesc, u.cpuLimit, v.name)
			}
			if u.hasMem {
				gauge(workingSetDesc, u.workingSet, v.name)
				if u.memLimit > 0 {
					gauge(memLimitDesc, u.memLimit, v.name)
				}
			}
			if u.hasSwap {
				gauge(swapDesc, u.swap, v.name)
			}
			if u.hasPids {
				gauge(pidsDesc, u.pids, v.name)
			}
			if u.hasOOM {
				delta := 0.0
				switch {
				case tr.oomID == v.s.ID && tr.oomStart.Equal(v.in.State.StartedAt):
					delta = u.oomKills - tr.oomLast
					if delta < 0 {
						delta = u.oomKills
					}
				case tr.oomID != "" && !first:
					delta = u.oomKills // a new cgroup of a container already known
				}
				tr.oomID, tr.oomStart, tr.oomLast = v.s.ID, v.in.State.StartedAt, u.oomKills
				if delta > oomEvents {
					tr.ooms += delta - oomEvents // the events are added by the caller
				}
			}
		}
	}
	switch mode := v.in.HostConfig.NetworkMode; {
	case pid <= 0, mode == "host", mode == "none", strings.HasPrefix(mode, "container:"):
		// The host's own interfaces, none, or another container's: not this container's traffic.
	default:
		if rx, tx, err := netDev(c.o.Proc, pid); err == nil {
			counter(rxDesc, rx, v.name)
			counter(txDesc, tx, v.name)
		}
	}
}

// exitsSeen is what the events of a round say about one container.
type exitsSeen struct {
	dies        int
	unrequested int
	oomEvents   float64
	last        *exit
}

// exit is one die. known is false when nothing says whether it was asked for: Podman's compatible
// events have no stop, so a die with no kill or restart before it waits for Podman's own record.
type exit struct {
	requested bool
	known     bool
	seen      *exitsSeen
	code      string // the exit code the die event carries, "" when it has none
}

// signalEnds are the codes a stop leaves: a clean exit, or death by SIGKILL or SIGTERM. Any other
// code is the program's own failure, which nobody asks for.
func (e *exit) endsLikeAStop() bool {
	switch e.code {
	case "", "0", "137", "143":
		return true
	}
	return false
}

// verdict is whether the exit was asked for, nil when unknown.
func (e *exit) verdict() *bool {
	if !e.known {
		return nil
	}
	r := e.requested
	return &r
}

// settle gives the exit its verdict, keeping the container's count of exits nobody asked for.
func (e *exit) settle(requested bool) {
	if e.known && !e.requested {
		e.seen.unrequested--
	}
	e.known, e.requested = true, requested
	if !requested {
		e.seen.unrequested++
	}
}

// exits reads the round's events by container name. On Docker a die preceded by a kill or a stop
// (or followed by a stop) was asked for through the API: docker stop logs kill, die, stop. Any
// other die is an exit nobody asked for, the ones a restart loop is made of.
//
// Podman logs no stop, and a die with no kill is a stop as often as a crash, so on Podman:
//   - a restart before the die (podman restart) or a kill before it was asked for;
//   - a restart after the die is the restart policy at work: the exit was nobody's request;
//   - any other die is settled afterwards from Podman's own inspect, StoppedByUser, when the
//     container is still stopped and this Podman records it (4.7 and later); otherwise it stays
//     unknown, which is neither counted nor called asked for.
func (c *Collector) exits(ctx context.Context, views []view, evs []event) (map[string]*exitsSeen, error) {
	byID, byEngineName, coolify := map[string]string{}, map[string]string{}, map[string]bool{}
	running := map[string]bool{}
	for _, v := range views {
		byID[v.s.ID] = v.name
		byEngineName[v.s.name()] = v.name
		running[v.s.ID] = v.running()
		if v.s.Labels["coolify.managed"] == "true" {
			coolify[v.name] = true
		}
	}
	resolve := func(e event) string {
		if n, ok := byID[e.Actor.ID]; ok {
			return n
		}
		if n, ok := byEngineName[e.Actor.Attributes.Name]; ok {
			return n // a container recreated under the same name: the old one's events
		}
		if base, ok := coolifyBase(e.Actor.Attributes.Name); ok && coolify[base] {
			return base // the previous deployment of a Coolify application
		}
		return ""
	}
	podman := c.sel.engine.podman()
	out := map[string]*exitsSeen{}
	asked := map[string]bool{}    // by engine id: a kill, stop or restart since its last start or die
	lastDie := map[string]*exit{} // by engine id, until its next start
	var dies []*exit              // in order, to settle the ones Podman's events leave open
	for _, e := range evs {
		n := resolve(e)
		if n == "" {
			continue
		}
		s := out[n]
		if s == nil {
			s = &exitsSeen{}
			out[n] = s
		}
		id := e.Actor.ID
		switch e.kind() {
		case "start":
			asked[id], lastDie[id] = false, nil
		case "kill":
			asked[id] = true
		case "restart":
			if !podman {
				break // Docker logs it after the start: it says nothing about the exit
			}
			if d := lastDie[id]; d != nil {
				if !d.known {
					d.settle(false) // the policy restarted it
				}
			} else {
				asked[id] = true
			}
		case "stop":
			asked[id] = true
			if d := lastDie[id]; d != nil {
				d.settle(true)
			}
		case "oom":
			s.oomEvents++
		case "die":
			d := &exit{seen: s, code: e.Actor.Attributes.ExitCode}
			dies = append(dies, d)
			s.dies++
			switch {
			case asked[id]:
				d.known, d.requested = true, true
			case !podman:
				d.settle(false)
			}
			asked[id], lastDie[id] = false, d
			s.last = d
		}
	}
	if !podman {
		return out, nil
	}
	if c.sel.engine.stoppedByUserKnown() {
		for id, d := range lastDie {
			if _, listed := byID[id]; d == nil || d.known || running[id] || !listed {
				continue // asked, restarted by its policy, running again or gone: nothing to read
			}
			stopped, err := c.sel.cl.stoppedByUser(ctx, id)
			switch {
			case err == nil:
				d.settle(stopped)
			case ctx.Err() != nil:
				return nil, ctx.Err()
			}
		}
	}
	// What Podman's record could not settle (before 4.7, a container removed by --rm, one running
	// again): an exit code no stop leaves is a failure; the others stay unknown.
	for _, d := range dies {
		if !d.known && !d.endsLikeAStop() {
			d.settle(false)
		}
	}
	return out, nil
}

// coolifySuffix is the deployment stamp Coolify appends to an application's container name
// unless the application keeps a consistent name: "<uuid>-20261129T101530", or "<uuid>-<12
// digits>" from older versions. Every deployment makes a new name.
var coolifySuffix = regexp.MustCompile(`^(.+)-(\d{8}T\d{6}|\d{12})$`)

func coolifyBase(n string) (string, bool) {
	m := coolifySuffix.FindStringSubmatch(n)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// swarmBase is a Swarm task's name without its task id: "<service>.<slot>" for a replicated
// service, "<service>.<node id>" for a global one. Every reschedule makes a new task id.
func swarmBase(l labels) (string, bool) {
	svc, task := l[labelSwarmService], l[labelSwarmTaskName]
	if svc == "" || !strings.HasPrefix(task, svc+".") {
		return "", false
	}
	if id := l[labelSwarmTaskID]; id != "" {
		if base, ok := strings.CutSuffix(task, "."+id); ok && base != svc {
			return base, true
		}
		return "", false
	}
	if i := strings.LastIndex(task, "."); i > len(svc) {
		return task[:i], true
	}
	return "", false
}

// identity is the name Epiak knows a container by from one recreation to the next (FR-009): its
// engine name, except a Swarm task (service and slot, not the task id) and a Coolify application
// container (its name without the deployment stamp).
func identity(s summary) string {
	if base, ok := swarmBase(s.Labels); ok {
		return base
	}
	n := s.name()
	if s.Labels["coolify.managed"] == "true" {
		if base, ok := coolifyBase(n); ok {
			return base
		}
	}
	return n
}

// name gives every view its identity. Two containers with one identity (a Coolify rolling update
// runs the old and the new side by side) leave it to the newest; the other keeps its engine name.
func name(views []view) {
	byIdentity := map[string][]int{}
	for i := range views {
		id := identity(views[i].s)
		byIdentity[id] = append(byIdentity[id], i)
	}
	taken := map[string]bool{}
	for id, is := range byIdentity {
		slices.SortFunc(is, func(a, b int) int {
			if d := views[b].s.Created - views[a].s.Created; d != 0 {
				return int(d)
			}
			return strings.Compare(views[a].s.ID, views[b].s.ID)
		})
		views[is[0]].name, taken[id] = id, true
	}
	for id, is := range byIdentity {
		for _, i := range is[1:] {
			n := views[i].s.name()
			if n == id || taken[n] {
				n += "-" + views[i].s.ID[:min(12, len(views[i].s.ID))]
			}
			views[i].name, taken[n] = n, true
		}
	}
}

// project is the reported form of a container.
func project(v view) agentproto.Container {
	out := agentproto.Container{Name: v.name, ID: v.s.ID, Image: v.s.Image, ImageID: v.in.Image, State: v.s.State,
		Health: v.in.health(), Created: time.Unix(v.s.Created, 0).UTC(), RestartCount: v.in.RestartCount,
		RestartPolicy: v.in.HostConfig.RestartPolicy.Name, NetworkMode: v.in.HostConfig.NetworkMode,
		OOMKilled: v.in.State.OOMKilled && !v.running()}
	if out.ImageID == "" {
		out.ImageID = v.s.ImageID
	}
	if n := v.s.name(); n != v.name {
		out.EngineName = n
	}
	if t := v.in.State.StartedAt; !t.IsZero() {
		t := t.UTC()
		out.StartedAt = &t
	}
	if t := v.in.State.FinishedAt; !t.IsZero() {
		t := t.UTC()
		out.FinishedAt = &t
	}
	if !v.running() && !v.in.State.FinishedAt.IsZero() {
		code := v.in.State.ExitCode
		out.ExitCode = &code
	}
	for _, p := range v.s.Ports {
		out.Ports = append(out.Ports, agentproto.ContainerPort{IP: p.IP, Private: p.PrivatePort, Public: p.PublicPort, Proto: p.Type})
	}
	slices.SortFunc(out.Ports, func(a, b agentproto.ContainerPort) int {
		if a.Private != b.Private {
			return a.Private - b.Private
		}
		if a.Proto != b.Proto {
			return strings.Compare(a.Proto, b.Proto)
		}
		if a.Public != b.Public {
			return a.Public - b.Public
		}
		return strings.Compare(a.IP, b.IP)
	})
	out.Ports = slices.Compact(out.Ports)
	for k, val := range v.s.Labels {
		if slices.Contains(agentproto.ContainerLabels, k) {
			if out.Labels == nil {
				out.Labels = map[string]string{}
			}
			out.Labels[k] = val
		}
	}
	return out
}

// sameReport compares two lists, not the time they were read.
func sameReport(a, b *agentproto.ContainerReport) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.At, y.At = time.Time{}, time.Time{}
	return reflect.DeepEqual(x, y)
}

// savedFor is the state file's entry of a container, created when new.
func (c *Collector) savedFor(n string, now time.Time) *savedContainer {
	sv := c.saved.Containers[n]
	if sv == nil {
		sv = &savedContainer{Seen: now}
		c.saved.Containers[n] = sv
		c.dirty = true
	}
	if now.Sub(sv.Seen) > 24*time.Hour {
		sv.Seen, c.dirty = now, true
	}
	return sv
}

// persist writes the state file when it changed, forgetting containers not seen for stateKeep.
func (c *Collector) persist(now time.Time) {
	for n, sv := range c.saved.Containers {
		if now.Sub(sv.Seen) > stateKeep {
			delete(c.saved.Containers, n)
			c.dirty = true
		}
	}
	if over := len(c.saved.Containers) - stateMax; over > 0 {
		c.forget(over)
	}
	if !c.dirty || c.o.StateFile == "" {
		c.dirty = false
		return
	}
	b, err := json.Marshal(c.saved)
	if err == nil {
		tmp := c.o.StateFile + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, c.o.StateFile)
		}
	}
	if err != nil {
		c.o.Log.Warn("storing the containers' state failed", "file", c.o.StateFile, "err", err)
		return
	}
	c.dirty = false
}

// forget drops the n containers unseen the longest, never one the last round saw.
func (c *Collector) forget(n int) {
	type entry struct {
		name string
		seen time.Time
	}
	var old []entry
	for name, sv := range c.saved.Containers {
		if _, live := c.track[name]; !live {
			old = append(old, entry{name, sv.Seen})
		}
	}
	slices.SortFunc(old, func(a, b entry) int {
		if d := a.seen.Compare(b.seen); d != 0 {
			return d
		}
		return strings.Compare(a.name, b.name)
	})
	for _, e := range old[:min(n, len(old))] {
		delete(c.saved.Containers, e.name)
		c.dirty = true
	}
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func down() []prometheus.Metric {
	return []prometheus.Metric{prometheus.MustNewConstMetric(upDesc, prometheus.GaugeValue, 0)}
}
