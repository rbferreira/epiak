// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

// Command epiak-agent is Epiak's agent for Linux hosts (spec 003, ADR-0008). It collects the
// host's metrics and sends them, with the results of local checks and actions, over one
// outbound connection to the server. It opens no port.
//
//	epiak-agent enroll -server URL -state DIR   (token in EPIAK_TOKEN, pin in EPIAK_PIN)
//	epiak-agent [-config FILE] [-state DIR]     runs the agent
//	epiak-agent -version
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rbferreira/epiak/internal/agent/actions"
	"github.com/rbferreira/epiak/internal/agent/buffer"
	"github.com/rbferreira/epiak/internal/agent/collect"
	"github.com/rbferreira/epiak/internal/agent/conn"
	"github.com/rbferreira/epiak/internal/agent/diagnose"
	"github.com/rbferreira/epiak/internal/agent/docker"
	"github.com/rbferreira/epiak/internal/agent/identity"
	"github.com/rbferreira/epiak/internal/agent/leaving"
	"github.com/rbferreira/epiak/internal/agent/localchecks"
	"github.com/rbferreira/epiak/internal/agent/localfiles"
	"github.com/rbferreira/epiak/internal/agent/netconn"
	"github.com/rbferreira/epiak/internal/agent/probes"
	"github.com/rbferreira/epiak/internal/agent/remotewrite"
	"github.com/rbferreira/epiak/internal/agent/scan"
	"github.com/rbferreira/epiak/internal/agent/ship"
	"github.com/rbferreira/epiak/internal/agent/system"
	"github.com/rbferreira/epiak/internal/agent/uninstall"
	"github.com/rbferreira/epiak/internal/agent/update"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/probepolicy"
	"github.com/rbferreira/epiak/internal/version"
)

const (
	defaultConfig = "/etc/epiak/agent.yaml"
	defaultState  = "/var/lib/epiak-agent"
	// collectEvery is the metrics interval (contracts/agent-protocol.md, timing).
	collectEvery = 60 * time.Second
	// collectBudget is how long the loop waits for a collection: one stuck on a hung file system
	// (/etc/pve when pmxcfs hangs) or a silent system bus holds neither the reports nor a shutdown.
	collectBudget = 45 * time.Second
)

// fileConfig is /etc/epiak/agent.yaml.
type fileConfig struct {
	ServerURL string `yaml:"server_url"`
	Host      string `yaml:"host"` // informational: the certificate decides the host
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if len(os.Args) > 1 && os.Args[1] == "trial" {
		if err := trial(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "epiak-agent trial:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "enroll" {
		if err := enroll(os.Args[2:], os.Getenv); err != nil {
			fmt.Fprintln(os.Stderr, "epiak-agent:", err)
			os.Exit(1)
		}
		return
	}
	fs := flag.NewFlagSet("epiak-agent", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfig, "configuration file")
	stateDir := fs.String("state", defaultState, "state directory: key, certificate, buffer")
	showVersion := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	if *showVersion {
		fmt.Printf("epiak-agent %s (%s)\n", version.Version, version.Revision)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log, *configPath, *stateDir); err != nil {
		log.Error("epiak-agent stopped", "err", err)
		os.Exit(1)
	}
}

// enroll is the install script's first step: it enrolls into a directory and writes the
// configuration there, and the script installs the files only when this succeeded.
func enroll(args []string, getenv func(string) string) error {
	fs := flag.NewFlagSet("epiak-agent enroll", flag.ContinueOnError)
	server := fs.String("server", "", "server URL, https://host:port")
	state := fs.String("state", defaultState, "directory for the key, certificate and agent.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	token := getenv("EPIAK_TOKEN")
	if *server == "" || token == "" {
		return errors.New("enroll needs -server and the token in EPIAK_TOKEN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	host, err := conn.Enroll(ctx, *server, token, getenv("EPIAK_PIN"), *state, version.Version, runtime.GOARCH)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(fileConfig{ServerURL: *server, Host: host}); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*state, "agent.yaml"), buf.Bytes(), 0o600); err != nil {
		return err
	}
	fmt.Printf("enrolled as %s\n", host)
	return nil
}

// trial is an update's test of this binary (research R14): set up what a start sets up and collect
// once, then connect once with the host's identity, and tell the agent that started it whether
// the server accepted it.
func trial(args []string) error {
	fs := flag.NewFlagSet("epiak-agent trial", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfig, "configuration file")
	stateDir := fs.String("state", defaultState, "state directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := trialStart(log, *stateDir); err != nil {
		return err
	}
	client, err := conn.Open(conn.Config{ServerURL: cfg.ServerURL, StateDir: *stateDir, Version: version.Version,
		Arch: runtime.GOARCH, Log: log, Trial: true})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := client.Check(ctx); err != nil {
		return err
	}
	return update.Report()
}

// trialStart goes through run's set-up and one collection, so a binary that cannot start fails its
// trial while the agent that works still runs (FR-018). It works in a directory of its own: the
// running agent's buffer, state files and shutdown marker are not touched, and nothing is shipped.
func trialStart(log *slog.Logger, stateDir string) error {
	work, err := os.MkdirTemp("", "epiak-agent-trial-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	p, err := setUp(log, stateDir, work)
	if err != nil {
		return err
	}
	defer func() { _ = p.buf.Close() }()
	if _, err := p.col.Gather(); err != nil {
		log.Warn("collecting metrics failed", "err", err) // as run does: not a reason to stay on the old binary
	}
	return nil
}

func loadConfig(path string) (fileConfig, error) {
	var c fileConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if c.ServerURL == "" {
		return c, fmt.Errorf("%s: server_url is missing", path)
	}
	return c, nil
}

// parts are what the agent sets up before it connects.
type parts struct {
	buf  *buffer.Buffer
	col  *collect.Collector
	dock *docker.Collector
	sys  *system.Signals
	lst  *netconn.Listeners
	fw   *system.Firewall
	svcs *collect.UnitReport
}

// setUp opens the buffer and the collectors, and applies the host's last package, read from
// stateDir. The buffer, the containers' state and the system's state and shutdown marker live in
// workDir: stateDir for the agent, a directory of its own for an update's trial.
func setUp(log *slog.Logger, stateDir, workDir string) (*parts, error) {
	buf, err := buffer.Open(filepath.Join(workDir, "buffer"), buffer.Options{})
	if buf == nil {
		return nil, err
	}
	if err != nil {
		log.Warn("the buffer cannot be opened for writing; starting without it: metrics the server cannot take are lost", "err", err)
	}
	units := &collect.Systemd{}
	initUnits := collect.InitUnits{Systemd: units}
	col, err := collect.New(log, collect.Paths{}, initUnits)
	if err != nil {
		_ = buf.Close()
		return nil, err
	}
	// Containers, when the package names docker and the host has an engine socket (spec 081).
	dock := docker.New(docker.Options{StateFile: filepath.Join(workDir, "docker.json"), UnitState: units.UnitState, Log: log})
	col.SetDocker(dock)
	// Kernel faults, reboots, OOM kills and pending updates, when the package names them (spec 087).
	sys := system.New(system.Options{StateDir: workDir, Sealed: col.Sealed(), Log: log})
	col.SetSystem(sys.System(), sys.Updates())
	// Listening sockets and the firewall's state and files, when the package names them (spec 087,
	// part 2). They read /proc and fixed configuration files and run nothing.
	lst := netconn.NewListeners(netconn.ListenerOptions{Log: log})
	fw := system.NewFirewall(system.FirewallOptions{Sealed: col.Sealed(), Log: log,
		UnitState: func(ctx context.Context, unit string) (string, string, error) {
			load, active, err := units.UnitState(ctx, unit)
			if errors.Is(err, collect.ErrNoSystemd) {
				// Alpine and the others with OpenRC: the same question, answered from its run state.
				load, active, err = collect.OpenRC{}.UnitState(ctx, unit)
				if errors.Is(err, collect.ErrNoSystemd) {
					err = system.ErrNoUnits
				}
			}
			return load, active, err
		}})
	col.SetPorts(lst.Collector(), fw.Collector())
	// The host's last package applies before the server answers (spec 005, research R4).
	if p, ok := loadPackage(stateDir); ok {
		if err := col.Apply(p); err != nil {
			log.Warn("the stored package could not be applied; the fixed set is sent until the server sends one", "err", err)
		}
	}
	// The host's services, apart from the series (spec 118).
	svcs := &collect.UnitReport{List: initUnits}
	return &parts{buf: buf, col: col, dock: dock, sys: sys, lst: lst, fw: fw, svcs: svcs}, nil
}

func run(ctx context.Context, log *slog.Logger, configPath, stateDir string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	p, err := setUp(log, stateDir, stateDir)
	if err != nil {
		return err
	}
	defer func() { _ = p.buf.Close() }()
	buf, col, dock, sys, lst, fw := p.buf, p.col, p.dock, p.sys, p.lst, p.fw
	client, err := conn.Open(conn.Config{ServerURL: cfg.ServerURL, StateDir: stateDir, Version: version.Version,
		Arch: runtime.GOARCH, Log: log, Status: buf.State, Services: func() []string { return collect.Services("") },
		Identity: identity.Collect, Collectors: collect.Known()})
	if err != nil {
		return err
	}
	shipper := ship.New(buf, client, log)
	log.Info("starting", "version", version.Version, "host", client.Host(), "server", cfg.ServerURL)
	ctx, restart := context.WithCancel(ctx) // an update ends the agent for systemd to start the new binary
	defer restart()
	h := &handler{ctx: ctx, log: log, ship: shipper, packages: make(chan agentproto.Package, 8), client: client, col: col, dock: dock, sys: sys, lst: lst, fw: fw, svcs: p.svcs, stateDir: stateDir, checks: localchecks.New(ctx, client, log), restart: restart,
		updater: &update.Updater{Binary: binaryPath(), TrialArgs: []string{"-config", configPath, "-state", stateDir}}}
	h.diagnose = diagnose.New(client, log)
	h.actions = actions.New(func() map[string]localfiles.Action { return h.set.Load().Actions }, client, log)
	h.uninstall = uninstall.New(client, log)
	h.scan = scan.New(client, log)
	h.probes = probes.New(client, log)
	go h.applyPackages()
	go netconn.Run(ctx, log, "", netconn.SampleEvery, func(c context.Context, cs []agentproto.Connection) error { // spec 064
		return client.Results(c, agentproto.Results{Connections: cs})
	})
	h.reload(ctx)
	go localfiles.Watch(ctx, localfiles.Dir, localfiles.Reread, func() { h.reload(ctx) })
	// What the host lets the server's checks do from here (spec 092): read now, and again when a file
	// of /etc/epiak changes.
	h.reloadPolicy(ctx)
	go localfiles.Watch(ctx, filepath.Dir(probepolicy.Path), localfiles.Reread, func() { h.reloadPolicy(ctx) })
	done := make(chan struct{})
	go func() { defer close(done); client.Run(ctx, h) }()
	shipDone := make(chan struct{})
	go func() { defer close(shipDone); shipper.Run(ctx) }()

	collectLoop(ctx, log, collectEvery, collectBudget, func() { collectOnce(ctx, log, col, shipper) }, func() {
		go h.reportContainers(ctx)
		go h.reportEvents(ctx)
		go h.lst.Report(ctx, h.sendListeners)
		go h.fw.Report(ctx, h.sendFirewall)
		go h.reportServices(ctx)
	})
	sys.Stop() // the system stopping the agent is what a clean shutdown looks like (spec 087)
	sayLeaving(log, client)
	<-done
	<-shipDone
	h.checks.Stop()
	log.Info("stopped")
	return nil
}

// collectLoop runs collect and then report once a tick, until ctx ends. A collection that has not
// ended within budget is left to end on its own: the reports go without it, no other collection
// starts until it has ended, and the end of ctx never waits for it.
func collectLoop(ctx context.Context, log *slog.Logger, every, budget time.Duration, collect, report func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	var running chan struct{} // closed when the collection in flight ends; nil when none is
	for {
		select {
		case <-running:
			log.Info("the late collection has ended")
			running = nil
		default:
		}
		if running == nil {
			done := make(chan struct{})
			running = done
			go func() { defer close(done); collect() }()
			wait := time.NewTimer(budget)
			select {
			case <-done:
				running = nil
			case <-wait.C:
				log.Warn("a collection has not ended; none starts until it does", "after", budget)
			case <-ctx.Done():
			}
			wait.Stop()
		}
		report()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// leaveWait is the longest the agent waits for the server to take the notice of a shutdown: it
// never holds the shutdown longer (spec 116, FR-011).
const leaveWait = 2 * time.Second

// sayLeaving tells the server, when the agent is stopped because its system is shutting down, that
// it is. A stop of the service alone says nothing. The run's context is already cancelled, so the
// question and the notice have contexts of their own; a failure is only logged.
func sayLeaving(log *slog.Logger, client *conn.Client) {
	kind, ok := leaving.Kind(context.Background())
	if !ok {
		return
	}
	log.Info("the system is shutting down", "kind", kind)
	ctx, cancel := context.WithTimeout(context.Background(), leaveWait)
	defer cancel()
	if err := client.Leave(ctx, kind); err != nil {
		log.Debug("telling the server the system is shutting down failed", "err", err)
	}
}

// collectOnce gathers the metrics and ships them as one batch, live or through the buffer.
func collectOnce(ctx context.Context, log *slog.Logger, col *collect.Collector, s *ship.Shipper) {
	at := time.Now()
	mfs, err := col.Gather()
	if err != nil {
		log.Error("collecting metrics failed", "err", err)
		return
	}
	series := remotewrite.FromFamilies(mfs)
	s.Send(ctx, buffer.Record{At: at, Samples: int64(len(series)), Batch: remotewrite.Encode(series, at.UnixMilli())})
}

// handler holds what the host's files define and takes the server's requests.
type handler struct {
	ctx       context.Context
	restart   context.CancelFunc
	updater   *update.Updater
	updating  atomic.Bool
	actions   *actions.Runner
	diagnose  *diagnose.Runner
	uninstall *uninstall.Runner // spec 059
	scan      *scan.Runner      // spec 070
	probes    *probes.Runner    // spec 092
	log       *slog.Logger
	ship      *ship.Shipper
	client    *conn.Client
	checks    *localchecks.Scheduler
	col       *collect.Collector
	dock      *docker.Collector // spec 081
	sys       *system.Signals   // spec 087
	lst       *netconn.Listeners
	fw        *system.Firewall
	svcs      *collect.UnitReport // spec 118
	stateDir  string
	packages  chan agentproto.Package // packages to apply, one at a time, in arrival order

	set   atomic.Pointer[localfiles.Set]
	mu    sync.Mutex
	files []agentproto.File // as last reported to the server

	policy     atomic.Pointer[agentproto.ProbePolicy] // the host's vantage file, as last read (spec 092)
	policySent *agentproto.ProbePolicy                // as last reported to the server; guarded by mu
}

// reload reads /etc/epiak/actions.d/ again, applies the checks, and reports the files when they
// changed (FR-012).
func (h *handler) reload(ctx context.Context) {
	set := localfiles.Load(localfiles.Dir, localfiles.HostRule)
	h.set.Store(&set)
	h.checks.Apply(set.Checks)
	h.mu.Lock()
	changed := !reflect.DeepEqual(set.Files, h.files)
	h.mu.Unlock()
	if changed {
		for _, f := range set.Files {
			if f.State == agentproto.FileIgnored {
				h.log.Warn("ignoring a file of actions.d", "file", f.Path, "reason", f.Reason)
			}
		}
		h.reportFiles(ctx)
	}
}

// reportFiles sends the complete list of files, as the protocol asks on every change and connection.
func (h *handler) reportFiles(ctx context.Context) {
	set := h.set.Load()
	if err := h.client.Results(ctx, agentproto.Results{Files: set.Files}); err != nil {
		return // sent again at the next change, re-read or connection
	}
	h.mu.Lock()
	h.files = set.Files
	h.mu.Unlock()
}

// reloadPolicy reads /etc/epiak/vantage.yaml again, applies it, and reports it when it changed.
func (h *handler) reloadPolicy(ctx context.Context) {
	p, rep := probes.Load(probepolicy.Path, localfiles.HostRule)
	h.probes.SetPolicy(p)
	prev := h.policy.Swap(&rep)
	if prev == nil || !reflect.DeepEqual(*prev, rep) {
		if rep.State == agentproto.PolicyIgnored {
			h.log.Warn("ignoring the vantage file", "file", rep.Path, "reason", rep.Reason)
		}
	}
	h.reportPolicy(ctx, false)
}

// reportPolicy sends the policy when the server has not had this one; always after a connection.
func (h *handler) reportPolicy(ctx context.Context, always bool) {
	rep := h.policy.Load()
	if rep == nil {
		return
	}
	h.mu.Lock()
	same := h.policySent != nil && reflect.DeepEqual(*h.policySent, *rep)
	h.mu.Unlock()
	if same && !always {
		return
	}
	if err := h.client.Results(ctx, agentproto.Results{ProbePolicy: rep}); err != nil {
		return // sent again at the next change or connection
	}
	h.mu.Lock()
	h.policySent = rep
	h.mu.Unlock()
}

// reportContainers sends the container list when it changed (spec 081). One that does not reach
// the server stays pending, and goes with the next round.
func (h *handler) reportContainers(ctx context.Context) {
	h.dock.Report(ctx, h.sendContainers)
}

func (h *handler) sendContainers(ctx context.Context, r *agentproto.ContainerReport) error {
	return h.client.Results(ctx, agentproto.Results{Containers: r})
}

func (h *handler) sendListeners(ctx context.Context, r *agentproto.ListenerReport) error {
	return h.client.Results(ctx, agentproto.Results{Listeners: r})
}

func (h *handler) sendFirewall(ctx context.Context, r *agentproto.FirewallReport) error {
	return h.client.Results(ctx, agentproto.Results{Firewall: r})
}

// reportServices reads the host's services and sends the list when it changed (spec 118).
func (h *handler) reportServices(ctx context.Context) {
	if err := h.svcs.Round(ctx); err != nil && !errors.Is(err, collect.ErrNoSystemd) {
		h.log.Warn("listing the services failed; the list is kept as it was", "err", err)
	}
	h.svcs.Latest.Report(ctx, h.sendServices)
}

func (h *handler) sendServices(ctx context.Context, r *agentproto.ServiceReport) error {
	return h.client.Results(ctx, agentproto.Results{Services: r})
}

// reportEvents sends the events the server has not taken yet (spec 087). The server stores an
// event once however often it is sent, so a report that failed half way costs nothing.
func (h *handler) reportEvents(ctx context.Context) {
	ev := h.sys.Pending()
	if len(ev) == 0 {
		return
	}
	if err := h.client.Results(ctx, agentproto.Results{Events: ev}); err != nil {
		return
	}
	keys := make([]string, len(ev))
	for i, e := range ev {
		keys[i] = e.Key
	}
	h.sys.Delivered(keys)
}

// Connected sends what was buffered while the server was away, the files and the container list:
// the server may have restarted, or missed a change.
func (h *handler) Connected() {
	h.ship.Kick()
	go h.reportFiles(h.ctx)
	go h.reportPolicy(h.ctx, true)
	go h.dock.Reconnected(h.ctx, h.sendContainers)
	go h.reportEvents(h.ctx)
	go h.lst.Reconnected(h.ctx, h.sendListeners)
	go h.fw.Reconnected(h.ctx, h.sendFirewall)
	go h.svcs.Latest.Reconnected(h.ctx, h.sendServices)
}

func (h *handler) Request(r agentproto.Request) {
	switch r.Type {
	case agentproto.TypeRunAction:
		go h.actions.Run(h.ctx, r.RunID, r.Action)
	case agentproto.TypeDiagnose:
		go h.diagnose.Run(h.ctx, r.RunID, r.Diagnostic, r.Param)
	case agentproto.TypeReload:
		go h.reload(h.ctx)
	case agentproto.TypeScan:
		if r.Scan != nil {
			go h.scan.Run(h.ctx, *r.Scan)
		}
	case agentproto.TypeScanCancel:
		if r.Scan != nil {
			h.scan.Cancel(r.Scan.ID)
		}
	case agentproto.TypeProbe:
		if r.Probe != nil {
			go h.probes.Run(h.ctx, *r.Probe)
		}
	case agentproto.TypeUninstall:
		go h.uninstall.Start(h.ctx, r.UninstallID)
	case agentproto.TypeUpdate:
		if h.updating.CompareAndSwap(false, true) {
			go h.update(r)
		}
	case agentproto.TypePackage:
		if r.Package != nil {
			select {
			case h.packages <- *r.Package:
			case <-h.ctx.Done():
			}
		}
	default:
		h.log.Warn("request not supported by this agent", "type", r.Type)
	}
}

// applyPackages applies the packages in the order they arrive, one at a time: a package sent later
// must not be overtaken by an earlier one still being applied, or the server's version is not the
// one that runs.
func (h *handler) applyPackages() {
	for {
		select {
		case <-h.ctx.Done():
			return
		case p := <-h.packages:
			h.applyPackage(p)
		}
	}
}

// applyPackage runs and keeps what the host's package names from the next collection on, stores it
// for the next start, and tells the server (spec 005, contracts/agent-protocol.md).
func (h *handler) applyPackage(p agentproto.Package) {
	res := agentproto.PackageResult{ID: p.ID, Version: p.Version, Applied: true}
	if err := h.col.Apply(p); err != nil {
		res.Applied, res.Error = false, err.Error()
		h.log.Error("the package could not be applied; the previous one stays", "package", p.ID, "version", p.Version, "err", err)
	} else {
		if err := savePackage(h.stateDir, p); err != nil {
			h.log.Warn("storing the package failed; it applies until the agent restarts", "err", err)
		}
		h.log.Info("package applied", "package", p.ID, "version", p.Version)
	}
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	if err := h.client.Results(ctx, agentproto.Results{Package: &res}); err != nil {
		h.log.Warn("reporting the package failed", "err", err)
	}
}

// packageFile is where the last package is kept, in the state directory.
const packageFile = "package.json"

func loadPackage(stateDir string) (agentproto.Package, bool) {
	var p agentproto.Package
	b, err := os.ReadFile(filepath.Join(stateDir, packageFile))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return p, false
	}
	return p, true
}

func savePackage(stateDir string, p agentproto.Package) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := filepath.Join(stateDir, packageFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(stateDir, packageFile))
}

// update replaces this binary with the version the server asked for, after a trial, and ends the
// agent so systemd starts the new one. A failure leaves this agent running.
func (h *handler) update(r agentproto.Request) {
	defer h.updating.Store(false)
	report := func(state, msg string) {
		ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
		defer cancel()
		res := agentproto.UpdateResult{UpdateID: r.UpdateID, State: state, Error: msg}
		if err := h.client.Results(ctx, agentproto.Results{Update: &res}); err != nil {
			h.log.Warn("reporting the update failed", "err", err)
		}
	}
	h.log.Info("updating the agent", "to", r.Version, "update", r.UpdateID)
	err := h.updater.Apply(h.ctx, h.client, r.SHA256, func(state string) { report(state, "") })
	if err != nil {
		h.log.Error("the update failed; this agent keeps running", "to", r.Version, "err", err)
		report(agentproto.UpdateFailed, update.Reason(err))
		return
	}
	h.log.Info("the new agent passed its trial; restarting into it", "to", r.Version)
	h.restart()
}

// binaryPath is the running binary, which an update replaces.
func binaryPath() string {
	if p, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return resolved
		}
		return p
	}
	return "/usr/local/bin/epiak-agent"
}
