// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command epiak is the Epiak server.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentdist"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/api"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/charts"
	"github.com/rbferreira/epiak/internal/chat"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/configio"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/demo"
	"github.com/rbferreira/epiak/internal/discovery"
	"github.com/rbferreira/epiak/internal/events"
	"github.com/rbferreira/epiak/internal/forecast"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/heartbeat"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/hostservices"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/investigate"
	"github.com/rbferreira/epiak/internal/kfault"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/lifecycle"
	"github.com/rbferreira/epiak/internal/notebook"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/oomwhere"
	"github.com/rbferreira/epiak/internal/outage"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/panels"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/promapi"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/remotewrite"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/selfmon"
	"github.com/rbferreira/epiak/internal/server"
	"github.com/rbferreira/epiak/internal/settings"
	"github.com/rbferreira/epiak/internal/statuspages"
	tsstore "github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/study"
	"github.com/rbferreira/epiak/internal/targets"
	"github.com/rbferreira/epiak/internal/thresholds"
	"github.com/rbferreira/epiak/internal/tidy"
	"github.com/rbferreira/epiak/internal/tlscert"
	"github.com/rbferreira/epiak/internal/trafficdeps"
	"github.com/rbferreira/epiak/internal/verify"
	"github.com/rbferreira/epiak/internal/version"
	"github.com/rbferreira/epiak/internal/views"
	fixwatch "github.com/rbferreira/epiak/internal/watch"
	"github.com/rbferreira/epiak/internal/webui"
	"github.com/rbferreira/epiak/locales"
)

// config is everything that must be known before the database is open. Every other setting lives
// in the database and is changed through the API (Principle III).
type config struct {
	dataDir        string
	agentsDir      string // the agent binaries served to hosts; empty: <data-dir>/agents
	listen         string
	adminPassword  string // unattended install: no forced change (Principle VI)
	backupPassword string // unattended install: the automatic-backup password, never shown
	insecureHTTP   bool
	trustedProxies []netip.Prefix // whose X-Forwarded-For names the client (spec 082)
	twoFactor      auth.Policy    // the two-factor policy of a database created at this start; "": the default (spec 089)
	reauthWindow   time.Duration  // a shorter re-authentication window; 0: the default (spec 089)
	showVersion    bool
	demo           *demo.Demo // `epiak demo` (spec 041): generated data, a prober that answers for it; nil otherwise
}

func parseConfig(args []string, getenv func(string) string) (config, error) {
	var c config
	fs := flag.NewFlagSet("epiak", flag.ContinueOnError)
	fs.StringVar(&c.dataDir, "data-dir", envOr(getenv, "EPIAK_DATA_DIR", "/var/lib/epiak"), "data directory (EPIAK_DATA_DIR)")
	fs.StringVar(&c.agentsDir, "agents-dir", getenv("EPIAK_AGENTS_DIR"),
		"directory of the agent binaries served to hosts (EPIAK_AGENTS_DIR; default <data-dir>/agents; the container image points it at the agents it carries)")
	fs.StringVar(&c.listen, "listen", envOr(getenv, "EPIAK_LISTEN", ":8443"), "listen address (EPIAK_LISTEN)")
	fs.StringVar(&c.adminPassword, "admin-password", getenv("EPIAK_ADMIN_PASSWORD"),
		"administrator password for an unattended install (EPIAK_ADMIN_PASSWORD; prefer the variable, flags are visible to other users)")
	fs.StringVar(&c.backupPassword, "backup-password", getenv("EPIAK_BACKUP_PASSWORD"),
		"automatic-backup password for an unattended install (EPIAK_BACKUP_PASSWORD; prefer the variable)")
	fs.BoolVar(&c.insecureHTTP, "insecure-http", getenv("EPIAK_INSECURE_HTTP") == "true",
		"serve plain HTTP, only behind a TLS-terminating reverse proxy (EPIAK_INSECURE_HTTP=true)")
	proxies := fs.String("trusted-proxies", getenv("EPIAK_TRUSTED_PROXIES"),
		"reverse proxies whose X-Forwarded-For names the client: addresses or CIDRs, comma-separated (EPIAK_TRUSTED_PROXIES)")
	twoFactor := fs.String("two-factor", getenv("EPIAK_TWO_FACTOR"),
		"who must sign in with two-factor on a new installation: admins (the default), everyone or off; read only when the database is created (EPIAK_TWO_FACTOR)")
	reauth := fs.String("reauth-window", getenv("EPIAK_REAUTH_WINDOW"),
		"how long the password asked again lasts before sensitive changes, at most and by default 10m (EPIAK_REAUTH_WINDOW)")
	fs.BoolVar(&c.showVersion, "version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	var err error
	if c.trustedProxies, err = api.ParseTrustedProxies(*proxies); err != nil {
		return c, err
	}
	if c.twoFactor = auth.Policy(*twoFactor); c.twoFactor != "" && !c.twoFactor.Valid() {
		return c, fmt.Errorf("two-factor: %q is none of admins, everyone, off", *twoFactor)
	}
	if *reauth != "" {
		d, err := time.ParseDuration(*reauth)
		if err != nil || d < auth.MinReauthWindow || d > auth.ReauthWindow {
			return c, fmt.Errorf("reauth-window: %q is not a duration between %s and %s", *reauth, auth.MinReauthWindow, auth.ReauthWindow)
		}
		c.reauthWindow = d
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return c, nil
}

func envOr(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "demo" { // `epiak demo`: try it with generated data (spec 041)
		os.Exit(demoMain(args[1:], os.Stdout, os.Stderr))
	}
	if len(args) > 0 && args[0] == "reset-two-factor" { // the last administrator lost their phone (spec 089)
		os.Exit(resetTwoFactorMain(args[1:], os.Getenv, os.Stdout, os.Stderr))
	}
	health := len(args) > 0 && args[0] == "healthcheck" // `epiak healthcheck`: a container health check
	if health {
		args = args[1:]
	}
	cfg, err := parseConfig(args, os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "epiak:", err)
		os.Exit(2)
	}
	if cfg.showVersion {
		fmt.Printf("epiak %s (%s)\n", version.Version, version.Revision)
		return
	}
	if health {
		if err := healthcheck(cfg); err != nil {
			fmt.Fprintln(os.Stderr, "epiak: unhealthy:", err)
			os.Exit(1)
		}
		return
	}
	log := server.NewLogger(os.Stdout, slog.LevelInfo)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, cfg, log, clock.Real())
	stop()
	if errors.Is(err, errRestart) {
		log.Info("restarting to apply a restore")
		err = reexec()
	}
	if err != nil {
		log.Error("epiak stopped", "err", err)
		os.Exit(1)
	}
}

// errRestart ends run cleanly so main can start Epiak again: after a restore is staged, the files
// are swapped in at the next start, before anything opens them.
var errRestart = errors.New("restart requested")

// run starts every part, serves until ctx is cancelled, and stops in reverse order.
func run(ctx context.Context, cfg config, log *slog.Logger, clk clock.Clock) error {
	// A stop asked for during the start is taken once the start is done, as an ordered stop: a step
	// failing on the cancelled context would leave the crash marker (#665).
	stopAsked := ctx.Done()
	ctx = context.WithoutCancel(ctx)
	if err := checkDataDir(cfg.dataDir); err != nil {
		return err
	}
	// The port is taken first: one that is busy ends the start before anything starts, is queued or
	// marks the run, so a retried start is no "restarted unexpectedly" (#662). Served at the end.
	ln, err := net.Listen("tcp", cfg.listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.listen, err)
	}
	defer func() { _ = ln.Close() }()
	previous, err := lifecycle.Start(cfg.dataDir, clk.Now())
	if err != nil {
		return err
	}
	log.Info("starting", "version", version.Version, "data_dir", cfg.dataDir, "previous_stop_clean", previous.Clean)

	catalog, err := i18n.Load(locales.FS)
	if err != nil {
		return err
	}
	// A staged restore replaces the files before anything opens them, the key included.
	if restored, err := backup.ApplyPending(ctx, cfg.dataDir, clk.Now(), log); err != nil {
		return fmt.Errorf("applying a restore: %w", err)
	} else if restored {
		log.Info("started from a restored backup")
	}
	sealer, err := loadSealer(cfg.dataDir)
	if err != nil {
		return err
	}
	database, err := db.Open(ctx, filepath.Join(cfg.dataDir, "epiak.db"), backup.PreMigrationHook(cfg.dataDir, sealer, clk.Now))
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	// The loops that write to the database run on bgCtx and are waited for before it closes, on a
	// stop and on the restart after a restore alike, so none writes to a closed database (#389).
	bgCtx, stopBackground := context.WithCancel(context.WithoutCancel(ctx))
	var background sync.WaitGroup
	// Every way out of run, an early error too, waits for the loops before the database closes.
	defer func() { stopBackground(); background.Wait() }()
	goBackground := func(fn func(context.Context)) {
		background.Add(1)
		go func() { defer background.Done(); fn(bgCtx) }()
	}
	// Spec 111: the time since the run before ended is an absence of Epiak's, kept as history.
	if a, ok := absence.FromStart(previous, clk.Now()); ok {
		if err := absence.Record(ctx, database, a); err != nil {
			log.Error("recording the time Epiak was away failed", "err", err)
		}
	}

	authn := auth.New(database, clk, sealer)
	if cfg.reauthWindow > 0 {
		authn.SetReauthWindow(cfg.reauthWindow)
	}
	first, err := authn.Bootstrap(ctx, cfg.adminPassword)
	if err != nil {
		return fmt.Errorf("first administrator: %w", err)
	}
	if first.Created && cfg.twoFactor != "" {
		// Only for a database created now: the environment never lowers the requirement of an
		// installation that has users (spec 089, FR-009).
		if err := authn.SetTwoFactorPolicy(ctx, cfg.twoFactor); err != nil {
			return err
		}
		log.Info("two-factor policy of the new installation", "policy", string(cfg.twoFactor))
	}
	if first.OneTimePassword != "" {
		// In the message, not in an attribute: the logger hides attributes that look secret. The
		// password works once, to choose a real one, and the next start replaces it until then.
		log.Warn("first start: log in as " + first.Username + " with the one-time password " + first.OneTimePassword +
			" and choose your own; until you do, every start replaces it")
	}
	store := settings.New(database, clk, sealer, filepath.Join(cfg.dataDir, "backups"))
	if err := store.EnsureBackupPassword(ctx, cfg.backupPassword); err != nil {
		return err
	}
	if err := store.SealHeartbeatURL(ctx); err != nil { // a clear address from an older version (spec 082)
		return err
	}
	certs, err := tlscert.Open(filepath.Join(cfg.dataDir, "tls"), tlscert.DefaultHosts(), clk.Now())
	if err != nil {
		return err
	}
	if err := certs.Valid(clk.Now()); err != nil { // served all the same: monitoring goes on (#645)
		log.Warn("the TLS certificate is out of date; install a new one", "err", err)
	}
	auditLog := audit.New(database, clk)
	goBackground(func(ctx context.Context) {
		auditLog.RunPruner(ctx, historyRetention(store), func(err error) { log.Error("audit pruning failed", "err", err) })
	})

	// Settings change only through the API and a configuration import, and both end in mon.apply:
	// they are read there, not on every check run (the benchmark of ADR-0011 found a query per run),
	// every query or every heartbeat tick (#386). Filled below, before anything reads them.
	var cached atomic.Pointer[settings.Settings]
	// The zone is loaded from disk by Location, so it is cached with the settings (improvement 1).
	var cachedZone atomic.Pointer[time.Location]

	metrics := selfmon.New()
	// The collector is made after the storage it writes to; the rollups ask it what an exporter
	// declared a metric to be, a counter without _total included (#386).
	var collectorFor atomic.Pointer[collect.Manager]
	series, err := tsstore.Open(tsstore.Config{
		Kind: func(name string) tsstore.Kind {
			if c := collectorFor.Load(); c != nil {
				switch c.Type(name) {
				case "counter", "histogram":
					return tsstore.Counter
				case "gauge":
					return tsstore.Gauge
				}
			}
			return tsstore.KindFromName(name)
		},
		RawDir: filepath.Join(cfg.dataDir, "tsdb"), ArchiveDir: filepath.Join(cfg.dataDir, "rollups"),
		Log: log, Registerer: metrics.Registry, Clock: clk, Retention: storeRetention(store),
		MaxLoaded: func() int {
			if s := cached.Load(); s != nil {
				return int(s.QueryMaxSamples)
			}
			return 0
		},
	})
	if err != nil {
		return err
	}
	defer func() { _ = series.Close() }()
	targetStore := targets.New(database, clk, sealer)
	collector := collect.New(series, targetStore, clk, log, func(ctx context.Context) int {
		s, err := store.Get(ctx)
		if err != nil {
			return 10000
		}
		return int(s.DefaultSeriesLimit)
	})
	collectorFor.Store(collector)
	collector.AddBuiltin(metrics.Registry, time.Minute)
	collectCtx, stopCollect := context.WithCancel(context.WithoutCancel(ctx))
	defer stopCollect()
	rollupsDone := make(chan struct{})
	go func() { series.RunRollups(collectCtx, 10*time.Minute); close(rollupsDone) }()
	offsiteStore := &offsite.Store{DB: database, Clock: clk, Sealer: sealer}
	discoveryStore := &discovery.Store{DB: database, Clock: clk}
	discoveries := &discovery.Manager{Store: discoveryStore, Scanner: &discovery.Scanner{Net: discovery.RealNetwork{}, Clock: clk}, Clock: clk, Log: log,
		Audit: func(ctx context.Context, action, object string, detail map[string]any) {
			_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "discovery", Action: action, Object: object, Detail: detail})
		}}
	backups := &backup.Service{DataDir: cfg.dataDir, DB: database, Metrics: series, Settings: store, Clock: clk, Log: log,
		Offsite: &offsite.Copier{Store: offsiteStore, Log: log}, Stop: collectCtx.Done()}
	backups.CleanInterrupted(ctx) // before the server can start a backup
	automaticDone := make(chan struct{})
	go func() { backups.RunAutomatic(collectCtx); close(automaticDone) }()
	restart := make(chan struct{}, 1)
	aliases := &hostalias.Map{} // the names renamed hosts had (spec 036), filled once the inventory is open
	engine := query.New(query.WithAliases(series.Queryable(), aliases), queryLimits(store, &cached), log)
	engine.Observe = metrics.ObserveQuery

	// Spec 002: checks, incidents and notifications.
	refresh := func(ctx context.Context) error {
		s, err := store.Get(ctx)
		if err != nil {
			return err
		}
		cached.Store(&s)
		cachedZone.Store(s.Location())
		return nil
	}
	if err := refresh(ctx); err != nil {
		return err
	}
	current := func() settings.Settings { return *cached.Load() }
	location := func() *time.Location { return cachedZone.Load() }
	inv := inventory.New(database, clk, sealer)
	refreshAliases := func(ctx context.Context) error {
		as, err := inv.HostAliases(ctx)
		if err == nil {
			aliases.Replace(as)
		}
		return err
	}
	if err := refreshAliases(ctx); err != nil {
		return err
	}
	windows := inventory.NewWindows(inv, location)
	if err := windows.Load(ctx); err != nil {
		return err
	}
	channels := notify.NewStore(database, clk, sealer)
	renderer := &notify.Renderer{Catalog: catalog, Version: version.Version, Location: location,
		BaseURL: func() string { return current().PublicURL }}
	notifier := &notify.Service{Store: channels, DB: database, Clock: clk, Log: log, Renderer: renderer}
	stopped := &pveStopped{} // guests stopped on purpose are in maintenance too
	incidents := incident.New(database, clk, log, notifier, maintenances{windows, stopped})
	incidents.SetMuter(stopped)        // a guest stopped on purpose raises nothing (spec 020)
	renderer.HostOf = incidents.HostOf // spec 099: a check's host, not its name's first part
	if err := incidents.Load(ctx); err != nil {
		return err
	}
	outages := &outage.Service{DB: database, Query: engine, Clock: clk, Log: log}
	if err := outages.Load(ctx); err != nil {
		return err
	}
	incidents.SetOutages(outages)
	// Spec 101: back from a stop that was not clean, or from 2 minutes or more away, Epiak waits for
	// things to come up before opening alerts.
	var away time.Duration
	if !previous.Since.IsZero() {
		away = clk.Now().Sub(previous.Since)
	}
	var settleUntil time.Time
	stopped.knownSince, stopped.leftOff = previous.Since, incidents.LeftOff // spec 101, FR-013
	if previous.Since.IsZero() {
		stopped.knownSince = clk.Now()
	}
	// #471: the machine restarted between the two runs when its kernel's boot id changed.
	rebooted := machineRestarted(cfg.dataDir, log)
	if incident.Settles(previous.Clean, away, rebooted) {
		log.Info("settling", "previous_stop_clean", previous.Clean, "away", away.Round(time.Second).String(), "machine_restarted", rebooted)
		incidents.Settle(stopped.knownSince, !previous.Clean) // when the stop is not known, now: the messages name a time
		settleUntil = clk.Now().Add(incident.SettleMax)
		if !previous.Since.IsZero() { // spec 119: did the power go?
			if err := outages.Watch(ctx, previous.Since, clk.Now()); err != nil {
				return err
			}
		}
	}
	// Spec 009: the knowledge base. Messages read it before the notifier starts.
	kstore := &knowledge.Store{DB: database, Clock: clk, Location: location}
	retriever := &knowledge.Retriever{Store: kstore, Graph: incidents.Graph,
		Labels: func(ctx context.Context, host string) (map[string]string, error) {
			h, err := inv.GetHost(ctx, host)
			return h.Labels, err
		}}
	draftThreshold := func(context.Context) (time.Duration, error) {
		return time.Duration(current().KnowledgeDraftThresholdS) * time.Second, nil
	}
	renderer.Knowledge = (&knowledge.Lines{Retriever: retriever, Catalog: catalog,
		BaseURL: func() string { return current().PublicURL }, Threshold: draftThreshold}).Vars
	scheduler := checks.New(inv, series, incidents, clk, log, func(ctx context.Context) time.Duration {
		return time.Duration(current().CheckRetryS) * time.Second
	})
	scheduler.SetLag(metrics.ObserveSchedulerLag)
	if cfg.demo != nil {
		scheduler.SetProber(cfg.demo.Prober())         // the fake targets answer from the scenario, not the network
		scheduler.SetStartOffset(cfg.demo.StartOffset) // every check has a state from the first seconds (spec 094)
	}
	scheduler.SetVantage(func(context.Context) []string { return current().VantageHosts })
	scheduler.SetLandingStore(inv) // where checks land is kept across a restart (#649)
	collector.OnResult = func(target string, ok bool, reason string, at time.Time) {
		incidents.Report("target:"+target, !ok, reason, at)
	}
	notifier.Health = func(channel string, failing bool, reason string, at time.Time) {
		incidents.Report(channelKey(channel), failing, i18n.Coded("channel", channel, reason), at)
	}
	// Spec 003: agents.
	agentCA, err := agentca.Open(ctx, database, sealer, clk)
	if err != nil {
		return err
	}
	agentsDir := cfg.agentsDir
	if agentsDir == "" {
		agentsDir = filepath.Join(cfg.dataDir, "agents")
	}
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		return fmt.Errorf("agent binaries directory %s: %w", agentsDir, err)
	}
	dist := agentdist.New(agentsDir, log)
	if cfg.demo == nil { // a demo makes no network calls
		go func() { _ = dist.Fetch(bgCtx, version.Version) }() // release builds: the agents of this version
	}
	pkgs, err := packages.Load(query.Parse)
	if err != nil {
		return err
	}
	collector.SetKeepFor(keepFor(pkgs, inv))
	// Started once its package filter and OnResult are set: its first Reload applies both (#664, #667).
	if err := collector.Start(collectCtx); err != nil {
		return err
	}
	// Spec 010: an incident's probable cause, found by rules when it opens; messages wait for it.
	causeStore := &cause.Store{DB: database, Clock: clk}
	causeFinder := &cause.Finder{DB: database, Graph: incidents.Graph, Query: engine, Log: log,
		Charts: func(ctx context.Context, host string) []packages.Chart {
			h, err := inv.GetHost(ctx, host)
			if err != nil {
				return nil
			}
			id := ""
			if h.Proxmox != nil {
				id = h.Proxmox.ID
			}
			charts := pkgs.ChartsFor(h.Name, h.Package, h.Proxmox != nil, id)
			if h.Coolify != nil {
				charts = append(charts, pkgs.CoolifyCharts(h.Name, h.Coolify.ID)...)
			}
			if h.Plugin != nil {
				charts = append(charts, pkgs.PluginCharts(h.Name, h.Plugin.Plugin, h.Plugin.ID)...)
			}
			return charts
		}}
	causeWords := cause.Words{Catalog: catalog, Reason: renderer.Reason, Name: renderer.Name}
	finder := newCauses(causeStore, causeFinder, causeWords, database, clk, log)
	renderer.Cause = finder.text
	var mon *monitoring
	var assign func(context.Context) error
	// Spec 081, part 2: the containers of the hosts whose agents read a container engine.
	ctrs := &containers.Store{DB: database, Clock: clk}
	renderer.ContainerTitle = (&containerTitles{store: ctrs, clock: clk, log: log}).title // spec 099
	// Issue #329: where the out-of-memory kills of a host happened.
	renderer.OOMKills = func(host string, from, to time.Time) []oomwhere.Kill {
		ks, err := (&oomwhere.Finder{DB: database}).Kills(context.Background(), host, from, to)
		if err != nil {
			log.Warn("reading out-of-memory kills failed", "host", host, "err", err)
		}
		return ks
	}
	// Specs 120 and 121: what the kernel's log said of a fault, and whether it came back after a restart.
	faults := &kfault.Finder{DB: database}
	renderer.KernelFault = func(host, flag string, opened, until time.Time) kfault.Found {
		f, err := faults.Find(context.Background(), host, flag, opened, until)
		if err != nil {
			log.Warn("reading kernel faults failed", "host", host, "err", err)
		}
		return f
	}
	verifier := &verify.Verifier{DB: database, Checks: scheduler, Clock: clk, Log: log}
	traffic := &trafficdeps.Service{DB: database, Inventory: inv, Clock: clk, // spec 064
		Own: func(ctx context.Context) (string, []int) {
			name, _ := inv.OwnHost(ctx, agentproto.MachineID())
			return name, agentPorts(cfg.listen, cached.Load())
		}}
	// Spec 087, part 2: listening ports and the firewall, what the server observes of them.
	ports := &portwatch.Store{DB: database, Clock: clk, Log: log}
	ignoreNoHost := func(err error) error { // a host removed while its report was on the way
		if errors.Is(err, portwatch.ErrNoHost) {
			return nil
		}
		return err
	}
	services := &hostservices.Store{DB: database, Clock: clk} // spec 118
	agents := agentsrv.New(agentsrv.Config{Traffic: traffic.Observe, DB: database, CA: agentCA, Audit: auditLog, Clock: clk, Log: log,
		ContainersSaved: func(ctx context.Context, host string) {
			changed, err := ctrs.Sync(ctx, host)
			if err != nil {
				log.ErrorContext(ctx, "building the host's containers failed", "host", host, "err", err)
				return
			}
			if changed {
				mon.applySoon() // a container appeared or went: the engine learns its object
			}
		},
		Listeners: func(ctx context.Context, host string, r *agentproto.ListenerReport) error {
			return ignoreNoHost(ports.SaveListeners(ctx, host, r))
		},
		Firewall: func(ctx context.Context, host string, r *agentproto.FirewallReport) error {
			return ignoreNoHost(ports.SaveFirewall(ctx, host, r))
		},
		Services: func(ctx context.Context, host string, r *agentproto.ServiceReport) error { // spec 118
			err := services.Save(ctx, host, r)
			if errors.Is(err, hostservices.ErrTooMany) { // the agent would send it again, to no end
				log.WarnContext(ctx, "an agent's list of services was refused", "host", host, "err", err)
				return nil
			}
			if errors.Is(err, hostservices.ErrNoHost) {
				return nil
			}
			return err
		},
		Version: version.Version, Writer: series, Registerer: metrics.Registry,
		SeriesLimit: func(context.Context) int { return int(current().DefaultSeriesLimit) },
		Report:      incidents.Report,
		Leaving:     func(h, k string, at time.Time) { incidents.Leaving(h, k, at) }, // spec 116: the engine exists above
		Returned:    incidents.Returned,
		Changed:     func(context.Context) { mon.applySoon() },
		Inventory:   inv, Checks: scheduler, Binaries: dist,
		AutoUpdate: func(context.Context) bool { return current().AgentAutoUpdate },
		PackageFor: packageFor(pkgs, inv),
		// Spec 045: after an action, run the host's failing checks again and say on the timeline
		// whether they pass now.
		AfterAction: func(ctx context.Context, host string, r agentsrv.Run) {
			verifier.AfterAction(ctx, host, r.ID, r.Action, r.RequestedBy)
		},
		// Spec 069: what the agent says its machine is; hosts that now agree on name and address are one.
		Identity: func(ctx context.Context, host string, id agentproto.Identity) {
			joined, err := inv.SetAgentIdentity(ctx, host, inventory.AgentIdentity{MachineID: id.MachineID, Hostname: id.Hostname, MACs: id.MACs})
			if err != nil {
				log.WarnContext(ctx, "storing an agent's identity failed", "host", host, "err", err)
				return
			}
			if len(joined) > 0 {
				auditJoined(ctx, auditLog, joined)
				mon.applySoon()
			}
		}})
	scheduler.SetProbes(agents) // spec 092: checks run from agents whose hosts allow it
	if cfg.demo != nil {
		scheduler.SetProbes(cfg.demo.ProbeSender()) // the demo's agents answer from the scenario
	}

	ports.Events = agents
	portWatcher := portwatch.NewWatcher(ports, series, clk, log, func(context.Context) bool { return current().PortsProbe })
	portWatcher.HostDown = func(host string) bool { return incidents.State("host:"+host, clk.Now()) == "down" }
	if cfg.demo != nil {
		portWatcher.Dial = cfg.demo.Dial // a demo connects to nothing
	}
	assign = assignPackages(inv, agents, engine, clk.Now, log, func(ctx context.Context) error { return collector.Reload(ctx) })
	// Spec 005: Proxmox VE clusters, read through their API; their nodes and guests are hosts.
	clusters := proxmox.NewStore(database, clk, sealer)
	pve := &pveHosts{inv: inv}
	if err := pve.refresh(ctx); err != nil {
		return err
	}
	pveSync := proxmoxSync(inv, pve, stopped, auditLog, incidents.Report, func() { mon.applySoon() }, log)
	readers := proxmox.NewManager(clusters, series, clk, log, proxmox.Hooks{HostOf: pve.hostOf, Report: incidents.Report, Sync: pveSync})
	// Spec 012: Coolify instances, read through their API; their servers and resources are hosts.
	coolStore := coolify.NewStore(database, clk, sealer)
	cool := &coolHosts{inv: inv}
	if err := cool.refresh(ctx); err != nil {
		return err
	}
	coolSync := coolifySync(inv, cool, auditLog, incidents.Report, func() { mon.applySoon() }, log)
	coolReaders := coolify.NewManager(coolStore, series, clk, log, coolify.Hooks{HostOf: cool.hostOf, Report: incidents.Report, Sync: coolSync})
	// Spec 067: plugins, WebAssembly modules that discover objects (ADR-0017); their objects are hosts.
	plugStore := plugin.NewStore(database, clk, sealer, filepath.Join(cfg.dataDir, "plugins"), log)
	if found, err := plugStore.Scan(ctx); err != nil {
		log.Warn("reading the plugins folder failed", "err", err)
	} else {
		for action, names := range map[string][]string{"plugin.install": found.Installed, "plugin.module_changed": found.Changed} {
			for _, n := range names {
				_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "plugins", Action: action,
					Object: "plugin:" + n, Detail: map[string]any{"source": plugin.SourceFolder}, Source: "plugin"})
			}
		}
	}
	plugReaders := plugin.NewManager(plugStore, clk, log, plugin.Hooks{Report: incidents.Report, Sink: series,
		Sync: pluginSync(inv, stopped, auditLog, incidents.Report, func() { mon.applySoon() }, log)})
	warnStoredCredentials(ctx, log, channels, clusters, coolStore)
	if _, err := ctrs.SyncAll(ctx); err != nil { // lists stored before part 2, or while Epiak was away
		log.Error("building the containers from the stored lists failed", "err", err)
	}
	mon = &monitoring{inv: inv, windows: windows, targets: targetStore, channels: channels, settings: store,
		engine: incidents, notify: notifier, agents: agents, clusters: clusters, coolify: coolStore, plugins: plugStore, containers: ctrs, log: log, kick: make(chan struct{}, 1),
		reload: []func(context.Context) error{refresh, refreshAliases, scheduler.Reload, agents.Reconcile, assign, pve.refresh, readers.Reload,
			cool.refresh, coolReaders.Reload, plugReaders.Reload},
		landings: scheduler.Landings}
	// Spec 116: the scheduler is built before the monitoring, so it is wired here; a change of where a
	// check lands reloads the engine through applySoon, at most once every landingDelay.
	scheduler.SetLandingChanged(mon.landingSoon)
	notifier.Ack = func(ctx context.Context, id int64, by string) (incident.Snapshot, error) {
		snap, err := incidents.Acknowledge(ctx, id, by)
		if err == nil && snap.AcknowledgedBy != nil && *snap.AcknowledgedBy == by {
			_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: by,
				Action: "incident.acknowledge", Object: fmt.Sprintf("incident:%d", id), Source: "telegram"})
		}
		return snap, err
	}
	// Spec 061: a Telegram account linked to an Epiak user is recorded under that user.
	notifier.Linked = func(ctx context.Context, userID int64, username, telegram string) {
		_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorUser, ActorID: userID, ActorName: username,
			Action: "telegram.link", Object: "user " + username, Detail: map[string]any{"telegram": telegram}, Source: "telegram"})
	}
	// Spec 080: a channel's quiet hours ended and what it held leaves as one digest.
	notifier.Digested = func(ctx context.Context, channel string, held, incidents int) {
		_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "epiak", Action: "notify.digest",
			Object: "channel:" + channel, Detail: map[string]any{"held": held, "incidents": incidents}})
	}
	thresholdStore := thresholds.NewStore(database, clk)
	if err := installThresholds(ctx, pkgs, thresholdStore); err != nil {
		return err
	}
	evaluator := &thresholds.Evaluator{Store: thresholdStore, Query: engine, Range: engine, Engine: incidents, Clock: clk, Log: log, Aliases: aliases,
		HostOf: func(ctx context.Context) map[string]string {
			out := map[string]string{}
			if ts, err := targetStore.List(ctx); err == nil {
				for _, t := range ts {
					out[t.Name] = t.Host
				}
			}
			return out
		},
		PackageOf: func(ctx context.Context) map[string][]string {
			out := map[string][]string{}
			if hs, err := inv.ListHosts(ctx); err == nil {
				for _, h := range hs {
					if h.Package != nil {
						out[h.Name] = append(out[h.Name], *h.Package)
					}
					if h.Proxmox != nil { // a cluster brings its package to what it reads (research R1)
						out[h.Name] = append(out[h.Name], "proxmox")
					}
					if h.Coolify != nil { // and an instance its own (spec 012)
						out[h.Name] = append(out[h.Name], "coolify")
					}
				}
			}
			return out
		},
		Describe: func(pkg, name string) []string {
			p := pkgs.Get(pkg)
			if p == nil {
				return nil
			}
			for _, t := range p.Thresholds {
				if t.Name == name {
					return append([]string{}, t.Labels...)
				}
			}
			return nil
		},
		// Spec 099: a series missing because its host stopped answering, or its agent sending, is
		// not a recovery; its incident stays open.
		// A host restarting or in maintenance that does not answer is down for this too (#644).
		SourceQuiet: func(host string) string {
			switch {
			case incidents.Failing("host:" + host):
				return "host_down"
			case incidents.Failing("agent:" + host):
				return "agent_silent"
			}
			return ""
		},
		// Spec 118: the services a person left out are not watched.
		Unwatched: func(ctx context.Context) map[string]map[string]bool {
			off, err := services.Unwatched(ctx)
			if err != nil {
				log.ErrorContext(ctx, "reading the services left out of monitoring failed", "err", err)
			}
			return off
		},
		// Spec 081, FR-022: what a missing series means, as the package says.
		Absent: func(pkg, name string) thresholds.Absence {
			if p := pkgs.Get(pkg); p != nil {
				for _, t := range p.Thresholds {
					if t.Name == name {
						return thresholds.Absence{Resolution: t.Missing, HeldWhile: t.HeldWhile, EndedWhen: t.EndedWhen, EndedProof: t.EndedProof, Occurrence: t.Occurrence}
					}
				}
			}
			return thresholds.Absence{}
		}}
	mon.apply(ctx)
	monCtx, stopMonitoring := context.WithCancel(context.WithoutCancel(ctx))
	defer stopMonitoring()
	if err := scheduler.Start(monCtx); err != nil {
		return err
	}
	// A demo's cluster and instance are not at the addresses stored for them: what their readers would
	// read comes from the scenario, through the same sync (cfg.demo.RunReaders below).
	if cfg.demo == nil {
		if err := readers.Start(monCtx); err != nil {
			return err
		}
		if err := coolReaders.Start(monCtx); err != nil {
			return err
		}
	}
	defer readers.Stop()
	defer coolReaders.Stop()
	if err := plugReaders.Start(monCtx); err != nil {
		return err
	}
	defer plugReaders.Stop()
	var monitors sync.WaitGroup
	evaluator.Accepted = acceptedFaults(faults)                       // spec 121
	evaluator.Resume(incidents.OpenRootNames(incident.SelfAppearing)) // open threshold incidents carry on after a restart
	// Spec 046: the external heartbeat pings only while the engine loop runs; it is off by default.
	heartbeats := &heartbeat.Sender{Store: store, Current: current, Alive: incidents.Alive, Clock: clk, Log: log}
	// Spec 056: predicted filesystem thresholds, in memory, read by the panel only.
	forecaster := &forecast.Forecaster{Query: engine, Clock: clk, Log: log,
		Watches: func(ctx context.Context) ([]forecast.Watch, error) {
			ts, err := thresholdStore.List(ctx)
			if err != nil {
				return nil, err
			}
			var out []forecast.Watch
			for _, t := range ts {
				if !t.Enabled || t.Name != "filesystem_used" || (t.Package != "linux" && t.Package != "windows") {
					continue
				}
				var labels []string
				if p := pkgs.Get(t.Package); p != nil {
					for _, th := range p.Thresholds {
						if th.Name == t.Name {
							labels = append(labels, th.Labels...)
						}
					}
				}
				out = append(out, forecast.Watch{Package: t.Package, Name: t.Name, Expr: t.Expr, Limit: t.Value, Labels: labels})
			}
			return out, nil
		},
		Eligible: func(ctx context.Context) func(pkg, host string) bool {
			none := func(string, string) bool { return false }
			disabled, err := inv.DisabledHosts(ctx)
			if err != nil {
				return none
			}
			hs, err := inv.ListHosts(ctx)
			if err != nil {
				return none
			}
			pkgOf := make(map[string]string, len(hs))
			for _, h := range hs {
				if h.Package != nil {
					pkgOf[h.Name] = *h.Package
				}
			}
			return func(pkg, host string) bool {
				return aliases.Current(host) == host && !disabled[host] && pkgOf[host] == pkg && pkg != ""
			}
		},
		HostOf: func(ctx context.Context) map[string]string {
			out := map[string]string{}
			if ts, err := targetStore.List(ctx); err == nil {
				for _, t := range ts {
					out[t.Name] = t.Host
				}
			}
			return out
		},
	}
	containerMonitor := &containers.Monitor{Store: ctrs, Query: engine, Report: incidents.Report, Clock: clk, Log: log,
		Keep: func(key string) bool { return slices.Contains(incidents.OpenRoots(key), key) }}
	// Spec 066: vendor registry, rules and what they need to make hosts. Wired here, before the
	// loops start: the manager's loop reads these from its first pass. The API does not exist yet,
	// so the hosts a rule makes reach it through a pointer set once it does.
	if cfg.demo == nil { // a demo makes no network calls: no registry to download
		discoveries.OUI = &discovery.OUIUpdater{Store: discoveryStore, Dir: cfg.dataDir, Clock: clk, Log: log, Client: &http.Client{Timeout: 3 * time.Minute}}
	}
	discoveries.Inventory = inv
	discoveries.Agents = agents // spec 070: ranges an agent scans
	discoveries.PackageOK = func(id string) bool { p := pkgs.Get(id); return p != nil && p.Source == packages.SourceHost }
	var packageChanged atomic.Pointer[api.API]
	discoveries.HostsMade = func(ctx context.Context, hosts, withPackage []string) {
		mon.apply(ctx)
		if a := packageChanged.Load(); a != nil {
			for _, h := range withPackage {
				a.PackageChanged(ctx, h)
			}
		}
	}
	for _, run := range []func(context.Context){heartbeats.Run, evaluator.Run, portWatcher.Run, forecaster.Run, agents.Run, mon.runApplies, discoveries.Run,
		containerMonitor.Run, outages.Run,
		func(ctx context.Context) { watch(ctx, clk, incidents, backups, offsiteStore, series) },
		func(ctx context.Context) { // an exporter's series show only after its first collection
			t := clk.NewTicker(5 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C():
					if err := assign(ctx); err != nil {
						log.Error("choosing the hosts' packages failed", "err", err)
					}
				}
			}
		}} {
		monitors.Add(1)
		go func() { defer monitors.Done(); run(monCtx) }()
	}
	if cfg.demo != nil { // host samples keep coming, so the charts move
		monitors.Add(1)
		go func() { defer monitors.Done(); cfg.demo.RunLive(monCtx, series, clk, log) }()
		monitors.Add(1)
		go func() { defer monitors.Done(); cfg.demo.RunAgents(monCtx, agents, clk) }()
		monitors.Add(1)
		go func() {
			defer monitors.Done()
			cfg.demo.RunReaders(monCtx, series, clk, demo.ReaderHooks{PVESync: pveSync, PVEHostOf: pve.hostOf,
				CoolSync: coolSync, CoolHostOf: cool.hostOf, Report: incidents.Report}, log)
		}()
	}
	lifecycleEvent := "started"
	if !previous.Clean {
		lifecycleEvent = "restarted"
	}
	if err := notifier.EnqueueStart(ctx, lifecycleEvent, away, settleUntil); err != nil {
		log.Error("queueing the start message failed", "err", err)
	}
	goBackground(func(ctx context.Context) { // after a crash, the next start knows how long Epiak was away, to the half minute
		t := clk.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C():
				if err := lifecycle.Alive(cfg.dataDir, clk.Now()); err != nil {
					log.Warn("recording that Epiak runs failed", "err", err)
				}
			}
		}
	})
	if cfg.demo == nil { // spec 111: once, the absences of before this version, from the check series
		started := clk.Now()
		goBackground(func(ctx context.Context) {
			lookBack(ctx, &absence.LookBack{DB: database, Samples: engine, Oldest: func() (time.Time, bool) {
				if o := series.Overview().RawOldest; o != nil {
					return *o, true
				}
				return time.Time{}, false
			}}, started, log)
		})
	}

	srv := server.New(log, catalog)
	// GET /healthz, what `epiak healthcheck` asks: the server answers, the incident engine still
	// ticks (it opens incidents and sends messages) and the database still reads.
	srv.Health(func(ctx context.Context) error {
		if !incidents.Alive(clk.Now()) {
			return errors.New("the incident engine has not run in the last 30 seconds")
		}
		var tables int
		if err := database.Read().QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&tables); err != nil {
			log.Warn("health check: the database does not answer", "err", err)
			return errors.New("the database does not answer")
		}
		return nil
	})
	// Live changes for the UI and any client of GET /events (spec 004, research R4).
	hub := events.NewHub(64)
	// Spec 010: the AI provider and the features that call it; nothing is called until an
	// administrator sets a provider and switches a feature on.
	bundles := &knowledge.Builder{Retriever: retriever, Catalog: catalog, Reason: renderer.Reason, Name: renderer.Name,
		States: func() map[string]incident.ObjectState { return incidents.Objects(clk.Now()) }, Cause: finder.signal}
	aiStore := &ai.Store{DB: database, Clock: clk, Sealer: sealer, Location: windows.Location}
	aiRunner := &ai.Runner{Store: aiStore, Client: &ai.Client{Clock: clk}, DB: database, Clock: clk, Log: log, Audit: auditLog,
		Language: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, database) }}
	assist := &ai.Assist{Runner: aiRunner, Store: aiStore, Bundles: bundles, Knowledge: kstore, Causes: causeStore, DB: database,
		Catalog: catalog, Clock: clk, Log: log, Audit: auditLog, Graph: incidents.Graph, Name: renderer.Name, Threshold: draftThreshold, Query: engine,
		PromQL: engine, // spec 072: names and a checking run for a query written from a question
		CauseWritten: func(ctx context.Context, id int64) {
			if incidents.FromSettling(id) {
				return // the summary after an outage said it: no probable-cause message (spec 101, FR-018)
			}
			causeEdit(ctx, database, notifier, id, log)
		},
		Drafted: func(id int64) { hub.Publish(events.Event{Type: events.Knowledge, Data: map[string]int64{"id": id}}) }}
	// Spec 090: the watch that tells whether a fix held, without any model; the model's proposals
	// are kept for a person to accept.
	var drafter *knowledge.Drafter
	watches := &fixwatch.Service{DB: database, Clock: clk, Log: log, Query: engine, Threshold: thresholdStore.Get, Checks: inv.Enabled,
		Graph: incidents.Graph, Catalog: catalog, Name: renderer.Name, Watched: renderer.Watched, Audit: auditLog, Canonical: aliases.Canonical,
		Language: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, database) },
		Notify: func(ctx context.Context, id int64, texts map[string]string) {
			watchMessage(ctx, database, notifier, id, texts, log)
		},
		HeldFix: func(ctx context.Context, id int64) {
			if err := drafter.Refresh(ctx, id); err != nil {
				log.Error("writing the held fix into the draft failed", "incident", id, "err", err)
			}
		},
		Changed: func(id int64) { publishIncident(context.Background(), database, hub, id) }}
	assist.Proposed = func(ctx context.Context, id int64, w ai.WatchIdea, model string) {
		if err := watches.Propose(ctx, id, w.Condition, w.Fact, w.Value, w.Minutes, w.Times, model); err != nil {
			log.Info("the model's watch proposal was not kept", "incident", id, "err", err)
		}
	}
	finder.found = assist.CauseFound
	// Spec 104 (proof of concept): accesses that let the AI into a host over SSH. Nothing connects
	// until an administrator gives an access and switches the feature on; what runs is decided by
	// Epiak's classification, never by the model.
	hostAccess := &hostaccess.Store{DB: database, Clock: clk, Sealer: sealer}
	// Spec 109: an agent plugin thinks, Epiak acts. Without one there is no investigation and no
	// conversation; with one, the investigation asks it for each move.
	brains := agentBrains(plugReaders)
	agentModels := &agentloop.AIModels{Runner: aiRunner, Store: aiStore}
	incidentContext := func(ctx context.Context, id int64) (string, error) {
		bu, err := bundles.ForIncident(ctx, id, knowledge.InstallationLanguage(ctx, database))
		if err != nil {
			return "", err
		}
		return bundles.Markdown(bu), nil
	}
	investigations := &investigate.Service{DB: database, Clock: clk, Log: log, Audit: auditLog, Access: hostAccess,
		Thinker: &investigate.PluginThinker{Brains: brains, Models: agentModels,
			Lang: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, database) }},
		Enabled: func(ctx context.Context) bool { _, ok := brains.Agent(ctx); return ok },
		HostOf:  incidents.HostOf, CapReached: aiStore.CapReachedNow, Context: incidentContext,
		Recheck: func(ctx context.Context, host, by string) { verifier.AfterAction(ctx, host, 0, "ai_repair", by) },
		Watch: func(ctx context.Context, id int64, _ string) {
			if err := watches.Taken(ctx, id); err != nil {
				log.Info("the repair's fix is not watched", "incident", id, "err", err)
			}
		},
		Draft: func(ctx context.Context, id int64, title, body string, fields map[string]string) {
			host, _ := incidentHost(ctx, database, incidents.HostOf, id)
			in := knowledge.Input{Type: knowledge.Resolution, Title: title, Body: body, Fields: fields, Incidents: []int64{id}}
			if host != "" {
				in.Subjects = []string{"host:" + host}
			}
			if _, err := kstore.CreateByAI(ctx, "epiak", in); err != nil {
				log.Error("the repair's knowledge draft was not written", "incident", id, "err", err)
			}
		}}
	investigations.Notify = func(ctx context.Context, id int64, host string, commands []string, ok bool) {
		code := "repair_auto_ran"
		if !ok {
			code = "repair_auto_failed"
		}
		texts := map[string]string{}
		for _, lang := range []string{"en", "pt-BR"} {
			texts[lang] = catalog.Message(lang, code, map[string]any{"host": host, "commands": strings.Join(commands, "; ")})
		}
		watchMessage(ctx, database, notifier, id, texts, log)
	}
	conversations := chat.New(database, clk)
	agentLoop := &agentloop.Service{Store: conversations, Brains: brains, Models: agentModels, Hosts: &agentloop.HostBridge{Inv: investigations},
		Words: catalog, Audit: auditLog, Log: log, Context: incidentContext}
	// Spec 115: Epibot studies at night into a notebook of its own, and a conversation reads what
	// settled, while an administrator has it on.
	notes := notebook.New(database, clk, location)
	learnings := &study.LearningStore{DB: database, Clock: clk}
	nights := &study.Night{DB: database, Notebook: notes, Brains: brains, CapReached: aiStore.CapReachedNow, Learning: learnings.Get,
		Clock: clk, Loc: location, Wake: make(chan struct{}, 1), Changed: func() { hub.Publish(events.Event{Type: api.StudyEvent}) },
		Lang: func(ctx context.Context) string { return knowledge.InstallationLanguage(ctx, database) },
		FeatureOn: func(ctx context.Context) bool {
			f, err := aiStore.Feature(ctx, ai.Agent)
			return err == nil && f.Enabled
		},
		Ask: func(ctx context.Context, system, user string, schema json.RawMessage) (string, int, int, error) {
			return agentModels.Ask(agentloop.WithTrigger(ctx, study.Trigger), ai.Agent, system, user, schema, 0)
		}}
	agentLoop.Notes = func(ctx context.Context, incident int64, host, page, words string) (string, error) {
		if l, err := learnings.Get(ctx); err != nil || !l.Enabled {
			return "", err
		}
		return study.Notes(ctx, database, notes, incident, host, page, words)
	}
	agentLoop.Open = func(_ context.Context, p agentloop.Person) (string, error) {
		return openBlock(incidents.Open(), renderer, p.Language, location()), nil
	}
	if n, err := agentLoop.Recover(ctx); err != nil {
		log.Error("clearing the conversations a restart left working failed", "err", err)
	} else if n > 0 {
		log.Info("conversations a restart left working were put back to idle", "count", n)
	}
	goBackground(func(ctx context.Context) { // conversations are kept 30 days after their last entry
		t := clk.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			if _, err := agentLoop.Prune(ctx); err != nil && ctx.Err() == nil {
				log.Error("pruning conversations failed", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C():
			}
		}
	})
	if err := investigations.Interrupted(ctx); err != nil {
		log.Error("closing the AI's interrupted sessions failed", "err", err)
	}
	goBackground(func(ctx context.Context) {
		investigations.RunAuto(ctx, 15*time.Second, func(ctx context.Context, id int64, host string) bool {
			if incidents.FromSettling(id) {
				return false
			}
			h, err := inv.GetHost(ctx, host)
			return err == nil && !h.Disabled && !h.StoppedNormal
		})
	})
	goBackground(finder.run)
	goBackground(aiRunner.Run)
	goBackground(assist.RunSummaries)
	// Spec 044: the health report and the weekly check-up; both are off until an administrator
	// switches them on in Settings.
	healthStore := &healthreport.Store{DB: database, Clock: clk}
	store.OnZoneChange = healthStore.RebaseTx // a new zone moves every slot: nothing shifts or doubles
	healthReports := &healthreport.Service{Store: healthStore, Clock: clk, Log: log, AI: aiStore, Runner: aiRunner, Notify: notifier,
		Builder: &healthreport.Builder{DB: database, Query: engine, Log: log,
			OwnHost: func(ctx context.Context) (string, error) { return inv.OwnHost(ctx, agentproto.MachineID()) },
			Name:    func(name string) string { return renderer.Name(knowledge.InstallationLanguage(ctx, database), name) },
			Agents:  agentsBehind(agents)},
		Writer: &healthreport.Writer{Catalog: catalog, BaseURL: func() string { return current().PublicURL }},
		Retention: func(ctx context.Context) time.Duration {
			keep, _ := historyRetention(store)(ctx)
			return keep
		}}
	assist.HealthUser = healthReports.LatestMarkdown
	goBackground(healthReports.Run)
	goBackground(func(ctx context.Context) { // call records follow the incidents' history (ADR-0007)
		t := clk.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			if keep, err := historyRetention(store)(ctx); err == nil {
				if err := aiStore.Prune(ctx, clk.Now().Add(-keep)); err != nil && ctx.Err() == nil {
					log.Error("pruning AI call records failed", "err", err)
				}
				if _, err := incident.Prune(ctx, database, clk.Now().Add(-keep)); err != nil && ctx.Err() == nil {
					log.Error("pruning incident history failed", "err", err)
				}
				if _, err := agentsrv.PruneHistory(ctx, database, clk.Now().Add(-keep)); err != nil && ctx.Err() == nil {
					log.Error("pruning agent history failed", "err", err)
				}
				if _, err := windows.PruneEnded(ctx, clk.Now().Add(-keep)); err != nil && ctx.Err() == nil {
					log.Error("pruning ended maintenance windows failed", "err", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C():
			}
		}
	})
	drafter = &knowledge.Drafter{Store: kstore, Catalog: catalog, Graph: incidents.Graph, Threshold: draftThreshold,
		Reason: renderer.Reason, Name: renderer.Name, Audit: auditLog, Log: log, Held: watches.HeldLine,
		Changed: func(id int64) { hub.Publish(events.Event{Type: events.Knowledge, Data: map[string]int64{"id": id}}) }}
	// The watches tell the drafter when a fix held: they start once it exists (review of spec 090,
	// finding 8).
	goBackground(watches.Run)
	incidents.Observe(func(ev events.Event) {
		hub.Publish(ev)
		finder.observe(ev)
		watches.Observe(ev)
		if c, ok := ev.Data.(incident.IncidentChange); ok && c.State == "resolved" {
			drafter.Nudge() // write its draft now rather than at the next poll
			assist.Nudge()
		}
	})
	goBackground(func(ctx context.Context) { // draft titles written before names were worded (once, then nothing left to do)
		if n, err := drafter.WordTitles(ctx); err != nil && ctx.Err() == nil {
			log.Error("wording knowledge draft titles failed", "err", err)
		} else if n > 0 {
			log.Info("knowledge draft titles reworded", "count", n)
		}
	})
	goBackground(drafter.Run)
	panelStore := panels.New(database, clk)
	statusStore := statuspages.New(database, clk)
	goBackground(func(ctx context.Context) { // revoked panel accesses are kept 90 days for the audit, then deleted
		t := clk.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			if err := panelStore.Prune(ctx); err != nil && ctx.Err() == nil {
				log.Error("pruning panel accesses failed", "err", err)
			}
			if err := statusStore.Prune(ctx); err != nil && ctx.Err() == nil {
				log.Error("pruning status pages failed", "err", err)
			}
			if err := authn.PruneLoginFailures(ctx); err != nil && ctx.Err() == nil {
				log.Error("pruning login failures failed", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C():
			}
		}
	})
	restAPI := &api.API{Server: srv, Auth: authn, Audit: auditLog, Settings: store, Certs: certs, TrustedProxies: cfg.trustedProxies,
		Targets: targetStore, Collect: collector, Backups: backups, Clock: clk, Log: log,
		DB: database, Inventory: inv, Windows: windows, Checks: scheduler, Engine: incidents, Channels: channels,
		Notify: notifier, Renderer: renderer, Changed: mon.apply, Applying: &mon.mu, Aliases: aliases, Thresholds: thresholdStore, Backtest: evaluator, Packages: pkgs, Query: engine, Forecasts: forecaster,
		Proxmox: clusters, ProxmoxReaders: readers, Coolify: coolStore, CoolifyReaders: coolReaders, Plugins: plugStore, PluginReaders: plugReaders,
		Containers: ctrs, MachineID: agentproto.MachineID(), // spec 111: the host whose agent runs here is Epiak's own
		PackageChanged: func(ctx context.Context, host string) {
			agents.SendPackage(ctx, host)
			if err := collector.Reload(ctx); err != nil {
				log.Error("reloading the targets after a package change failed", "err", err)
			}
		},
		Config: &configio.Service{DB: database, Targets: targetStore, Settings: store, Inventory: inv, Windows: windows,
			Thresholds: thresholdStore, Channels: channels, Proxmox: clusters, Coolify: coolStore, Plugins: plugStore, HostPackages: hostPackages(pkgs), AI: aiStore, Offsite: offsiteStore, HealthReport: healthStore, Learning: learnings, StatusPages: statusStore, Discovery: discoveryStore},
		Restart: func() {
			select {
			case restart <- struct{}{}:
			default:
			}
		},
		Health: api.Health{Started: clk.Now(), PreviousStopClean: previous.Clean, Storage: series.Overview, Demo: cfg.demo != nil},
		Agents: agents, Ports: ports, Services: services, AgentDist: dist, Events: hub, Panels: panelStore, Charts: charts.New(database, clk, engine.Validate), Views: views.New(database, clk),
		Knowledge: kstore, Retriever: retriever, Bundles: bundles,
		Causes: causeStore, CauseWords: causeWords, Watch: watches, KernelFaults: &kernelFaults{finder: faults, clock: clk, evaluate: evaluator.Once}, AI: aiStore, AIRunner: aiRunner, Assist: assist, Offsite: offsiteStore,
		HostAccess: hostAccess, Investigations: investigations, Agent: agentLoop, Conversations: conversations,
		Heartbeat: heartbeats, HealthReports: healthReports, Study: nights, Learnings: learnings,
		StatusPages: statusStore, StatusLimit: &statuspages.Limiter{Clock: clk},
		StatusBuilder: &statuspages.Builder{DB: database, Clock: clk, Inventory: inv, States: incidents, Series: engine},
		RemoteWrite:   &remotewrite.Receiver{Writer: series, Clock: clk}, Traffic: traffic, Discovery: discoveries}
	// The agent's read tools run as the people who ask.
	agentLoop.Tools, agentLoop.Zone = api.NewAgentTools(restAPI, catalog), location
	// Spec 114: what an agent asks for is a plan, run through the API's own routes as the person.
	planService := plans.New(database, clk, restAPI.PlanCaller(), restAPI.PlanEvents())
	restAPI.Plans, agentLoop.Plans = planService, restAPI
	notifier.Plans, notifier.PlanDecided = planService, restAPI.PlanDecidedInTelegram
	if err := planService.Recover(ctx); err != nil {
		log.Error("closing the plans a restart left running failed", "err", err)
	}
	// The engine and the notifier start once what they call is set: an incident of the first moments
	// reaches the probable cause and the watches, a Telegram press held over a restart its plan (#667).
	for _, run := range []func(context.Context){incidents.Run, notifier.Run} {
		monitors.Add(1)
		go func() { defer monitors.Done(); run(monCtx) }()
	}
	// Spec 115: after a general study, what Epiak proposes for the team's knowledge and, once a week,
	// a message about it. The nights start here, once there is where to put what they propose.
	agentName := func(ctx context.Context) string {
		if b, ok := brains.Agent(ctx); ok {
			if named, ok := b.(interface{ Name() string }); ok {
				return named.Name()
			}
		}
		return "Epibot"
	}
	tidier := &tidy.Service{Knowledge: kstore, Plans: planService, Rewrite: assist.Rewrite, CapReached: aiStore.CapReachedNow, Who: study.Trigger, Agent: agentName, Log: log}
	nights.After = func(ctx context.Context, kind string, out notebook.Outcome) {
		made, err := tidier.Run(ctx)
		if err != nil && ctx.Err() == nil {
			log.Error("preparing the weekly proposals failed", "err", err)
		}
		if made > 0 {
			hub.Publish(events.Event{Type: api.PlanEvent})
		}
		if kind != study.KindGeneral { // asked for by hand: who asked is looking at it
			return
		}
		learned, err := notes.Learned(ctx, out.Night)
		if err != nil {
			log.Error("reading what the week's study learned failed", "err", err)
		}
		err = notifier.SendStudySummary(ctx, notify.StudySummary{Agent: agentName(ctx), Added: out.Counts.Added,
			Changed: out.Counts.Corrected + out.Counts.Joined + out.Counts.Archived, Learned: learned, Proposals: made})
		if err != nil && ctx.Err() == nil {
			log.Error("sending the week's study to Telegram failed", "err", err)
		}
	}
	goBackground(func(ctx context.Context) { nights.Keep(ctx, log) })
	goBackground(func(ctx context.Context) { // a plan waits its time; decided ones are kept as long as conversations
		expire, prune := clk.NewTicker(time.Minute), clk.NewTicker(24*time.Hour)
		defer expire.Stop()
		defer prune.Stop()
		clean := func() {
			if _, err := planService.Prune(ctx, agentloop.Retention); err != nil && ctx.Err() == nil {
				log.Error("pruning plans failed", "err", err)
			}
		}
		clean() // a server restarted every day prunes too
		for {
			select {
			case <-ctx.Done():
				return
			case <-expire.C():
				if err := restAPI.ExpirePlans(ctx); err != nil && ctx.Err() == nil {
					log.Error("expiring plans failed", "err", err)
				}
				if err := notifier.SendWaitingPlans(ctx); err != nil && ctx.Err() == nil { // FR-006: two minutes unanswered
					log.Error("sending waiting plans to Telegram failed", "err", err)
				}
			case <-prune.C():
				clean()
			}
		}
	})
	packageChanged.Store(restAPI) // discovery's hosts tell the API from here on
	restAPI.Register()
	(&promapi.API{Engine: engine, Authenticate: restAPI.Authenticate, PanelMay: restAPI.PanelMay, Metadata: collector.Metadata, Clock: clk, Log: log}).Register(srv.Handle)
	srv.Fallback(webui.Handler(srv.NotFound(), catalog))
	agents.Register(srv.Handle)
	dist.Register(srv.Handle)
	srv.OnShutdown(agents.CloseAll)
	srv.OnShutdown(hub.CloseAll)
	srv.Wrap(metrics.Instrument)
	srv.Wrap(server.HSTS(func() bool { return !certs.Info().SelfSigned })) // spec 082: only on TLS

	ln = secured(ln, cfg, certs, agents, log)
	agents.Listening(clk.Now()) // agents are answered from here
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	var result error
	select {
	case err := <-serveErr:
		return err
	case <-stopAsked:
	case <-restart:
		result = errRestart
	}
	log.Info("stopping")
	// The HTTP server and the stop message have a deadline each, both within a container's 30-second
	// grace: a long request that uses up the server's cannot take the message's (#669).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// A failed HTTP shutdown does not skip the ordered stop below; the error is returned at the end.
	var shutdownErr error
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("shutting down the server failed", "err", err)
		shutdownErr = err
	}
	// An intentional stop is announced, and the shutdown waits a little for it (FR-029).
	stopCtx, cancelStop := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelStop()
	if err := notifier.EnqueueLifecycle(stopCtx, "stopping", 0); err != nil {
		log.Error("queueing the stop message failed", "err", err)
	}
	notifier.Flush(stopCtx, 10*time.Second)
	scheduler.Stop()
	stopMonitoring()
	monitors.Wait()
	agentLoop.Wait() // a conversation's step in the middle is finished within its bounds
	// and so is the item of a plan running in the background
	planService.Wait()
	collector.Stop() // marks every series stale before the storage closes
	// The readers write series too, and mark theirs stale when they stop: they stop here, before the
	// storage closes, not in their deferred Stop, which runs after it (the deferred calls then find
	// nothing left to stop).
	readers.Stop()
	coolReaders.Stop()
	plugReaders.Stop()
	stopCollect()
	<-rollupsDone // a rollup block being written is finished or abandoned before closing
	stopBackground()
	background.Wait()
	<-automaticDone
	backups.Wait()
	if err := series.Close(); err != nil {
		return err
	}
	if err := database.Close(); err != nil {
		return err
	}
	if err := lifecycle.Stop(cfg.dataDir, clk.Now()); err != nil {
		return err
	}
	return errors.Join(result, shutdownErr)
}

// lookBack runs the look back of spec 111 once and says what it did; it never stops the start.
func lookBack(ctx context.Context, lb *absence.LookBack, now time.Time, log *slog.Logger) {
	out, err := lb.Run(ctx, now)
	switch {
	case err != nil && ctx.Err() == nil:
		log.Warn("looking back for the times Epiak was away failed; nothing was recorded", "err", err)
	case out.Ran:
		log.Info("looked back for the times Epiak was away", "found", out.Found, "queries", out.Queries,
			"took", out.Took.Round(time.Millisecond), "complete", out.Complete)
	}
}

// historyRetention is how long the audit log and incidents are kept: the history setting, or the
// total retention while it follows that (ADR-0007).
func historyRetention(store *settings.Store) func(context.Context) (time.Duration, error) {
	return func(ctx context.Context) (time.Duration, error) {
		s, err := store.Get(ctx)
		if err != nil {
			return 0, err
		}
		return s.HistoryRetention(), nil
	}
}

// storeRetention reads the retention settings at each rollup run (ADR-0003).
func storeRetention(store *settings.Store) func(context.Context) (tsstore.Retention, error) {
	return func(ctx context.Context) (tsstore.Retention, error) {
		s, err := store.Get(ctx)
		if err != nil {
			return tsstore.Retention{}, err
		}
		return tsstore.Retention{RawDays: int(s.RawRetentionDays), TotalDays: int(s.TotalRetentionDays)}, nil
	}
}

// queryLimits gives the query limits of the settings at each query (ADR-0010): those kept in
// memory once loaded (#386), read from the store before.
func queryLimits(store *settings.Store, cached *atomic.Pointer[settings.Settings]) func(context.Context) (query.Limits, error) {
	return func(ctx context.Context) (query.Limits, error) {
		var s settings.Settings
		if c := cached.Load(); c != nil {
			s = *c
		} else {
			var err error
			if s, err = store.Get(ctx); err != nil {
				return query.Limits{}, err
			}
		}
		return query.Limits{
			Timeout:     time.Duration(s.QueryTimeoutS) * time.Second,
			MaxSamples:  int(s.QueryMaxSamples),
			Concurrency: int(s.QueryConcurrency),
		}, nil
	}
}

// secured makes the open listener serve HTTPS, or plain HTTP when explicitly asked (FR-001a, FR-001b).
func secured(ln net.Listener, cfg config, certs *tlscert.Store, agents *agentsrv.Service, log *slog.Logger) net.Listener {
	if cfg.insecureHTTP {
		log.Warn("serving plain HTTP without TLS; use this only behind a reverse proxy that terminates TLS",
			"listen", cfg.listen)
		log.Warn("agents connect with mutual TLS and cannot pass a proxy that terminates TLS; they need Epiak's own TLS port")
		return ln
	}
	info := certs.Info()
	log.Info("serving HTTPS", "listen", cfg.listen, "self_signed", info.SelfSigned,
		"fingerprint_sha256", info.Fingerprint, "public_key_pin", info.PublicKeyPin, "not_after", info.NotAfter)
	return tls.NewListener(ln, agents.TLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}, certs.GetCertificate))
}

// checkDataDir creates the data directory and refuses to start when it is not writable, instead
// of starting half-working (spec edge case).
func checkDataDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("data directory %s: %w", dir, err)
	}
	probe, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("data directory %s is not writable: %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("data directory %s: %w", dir, err)
	}
	return nil
}

// loadSealer opens the key that seals the database's secrets, and makes one only beside no database:
// a database opens its secrets with its own key alone, and a new key would take the place where
// that one must go back (#670).
func loadSealer(dataDir string) (*secrets.Sealer, error) {
	key, database := filepath.Join(dataDir, "secret.key"), filepath.Join(dataDir, "epiak.db")
	if _, err := os.Stat(database); err == nil {
		if _, err := os.Stat(key); errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is missing beside the database %s: the database's secrets open only with the key made with it; "+
				"copy that file back from where the database came from, or restore a backup", key, database)
		}
	}
	return secrets.LoadOrCreate(key)
}

// incidentHost is the host an incident is about, by its root (spec 104).
func incidentHost(ctx context.Context, database *db.DB, hostOf func(string) (string, bool), id int64) (string, bool) {
	var root string
	if err := database.Read().QueryRowContext(ctx, `SELECT root FROM incidents WHERE id = ?`, id).Scan(&root); err != nil {
		return "", false
	}
	return hostOf(root)
}

// openBlock builds the context block of incidents open right now, sorted most severe first and then
// oldest first, titled in the person's language with the same sentence builder the API uses.
func openBlock(open []incident.Snapshot, r *notify.Renderer, lang string, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	lang = r.Catalog.Negotiate(lang, "")
	sorted := slices.Clone(open)
	slices.SortFunc(sorted, func(a, b incident.Snapshot) int {
		return cmp.Or(
			cmp.Compare(severityOrder(a.Severity), severityOrder(b.Severity)),
			a.OpenedAt.Compare(b.OpenedAt),
			cmp.Compare(a.ID, b.ID),
		)
	})
	shown := sorted
	more := 0
	if len(shown) > agentloop.MaxOpenRows {
		more = len(shown) - agentloop.MaxOpenRows
		shown = shown[:agentloop.MaxOpenRows]
	}
	rows := make([]agentloop.OpenRow, len(shown))
	for i, s := range shown {
		by := ""
		if s.AcknowledgedBy != nil {
			by = *s.AcknowledgedBy
		}
		rows[i] = agentloop.OpenRow{
			ID:       s.ID,
			Severity: s.Severity,
			Title:    r.Situation(lang, s),
			Since:    s.OpenedAt.In(loc).Format("2006-01-02 15:04"),
			By:       by,
		}
	}
	return agentloop.OpenBlock(rows, more)
}

func severityOrder(s string) int {
	switch s {
	case inventory.Critical:
		return 0
	case inventory.High:
		return 1
	case inventory.Medium:
		return 2
	case inventory.Info:
		return 3
	default:
		return 4
	}
}

// agentPorts are the ports agents reach Epiak on: the one it listens on and the one of the agent
// address, when that is set (#409).
func agentPorts(listen string, s *settings.Settings) []int {
	var out []int
	if _, p, err := net.SplitHostPort(listen); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	if s != nil && s.AgentURL != "" {
		if u, err := url.Parse(s.AgentURL); err == nil {
			p := u.Port()
			if p == "" {
				p = "443"
			}
			if n, err := strconv.Atoi(p); err == nil && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}
