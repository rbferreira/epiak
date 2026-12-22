// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/healthreport"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/offsite"
	"github.com/rbferreira/epiak/internal/plugin"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/settings"
	tsstore "github.com/rbferreira/epiak/internal/store"
	"github.com/rbferreira/epiak/internal/targets"
)

// Keys of Epiak's own objects (spec 002, research R2, R14).
const (
	keyBackup  = "epiak:backup"
	keyRollups = "epiak:rollups"
	keyClock   = "epiak:clock" // the clock is behind the newest stored sample: every new one is refused (#682)
)

func channelKey(name string) string { return "epiak:channel/" + name }

// monitoring holds the parts of spec 002 and keeps them in step with the configuration.
type monitoring struct {
	inv      *inventory.Store
	windows  *inventory.Windows
	targets  *targets.Store
	channels *notify.Store
	settings *settings.Store
	engine   *incident.Engine
	notify   *notify.Service
	agents   *agentsrv.Service
	clusters *proxmox.Store
	coolify  *coolify.Store
	plugins  *plugin.Store
	// Spec 081: containers and their engines, sub-objects of their hosts.
	containers *containers.Store
	reload     []func(context.Context) error // check scheduler, collection
	log        *slog.Logger

	mu   sync.Mutex    // one reconfiguration at a time
	kick chan struct{} // applySoon's pending request

	// landings gives where each check's runs connect, by check id (spec 116, FR-030); nil: nowhere known.
	landings     func() map[int64]string
	landingMu    sync.Mutex
	landingAsked bool // a landing apply is already waiting for its delay
}

// landingDelay is how long a change of where checks land waits before the engine is reloaded: a
// restart of one host changes the landing of all its neighbours' checks within a few runs.
var landingDelay = 10 * time.Second

// landingSoon is told that where some check lands changed. It asks for an apply, at most once every
// landingDelay however often it is told.
func (m *monitoring) landingSoon() {
	m.landingMu.Lock()
	defer m.landingMu.Unlock()
	if m.landingAsked {
		return
	}
	m.landingAsked = true
	time.AfterFunc(landingDelay, func() {
		m.landingMu.Lock()
		m.landingAsked = false
		m.landingMu.Unlock()
		m.applySoon()
	})
}

// engineSettings reads the engine's numbers from the settings.
func engineSettings(s settings.Settings) incident.Settings {
	sec := func(n int64) time.Duration { return time.Duration(n) * time.Second }
	return incident.Settings{FlapChanges: int(s.FlapChanges), FlapWindow: sec(s.FlapWindowS), FlapQuiet: sec(s.FlapQuietS),
		RemindCritical: sec(s.ReminderCriticalS), RemindHigh: sec(s.ReminderHighS), BlipCount: int(s.BlipCount),
		BlipWindow: sec(s.BlipWindowS), BlipSeverity: s.BlipSeverity,
		EscalationCount: int(s.EscalationCount), EscalationWindow: sec(s.EscalationWindowS)}
}

// nodes describes every monitored object for the engine. What is probed from the server, and the
// readers of Proxmox clusters and Coolify instances, depend on the hosts named as Epiak's path to
// the network (specs 019 and 038).
func (m *monitoring) nodes(ctx context.Context, vantage []string) ([]inventory.Node, error) {
	nodes, err := m.inv.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	ts, err := m.targets.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		if !t.Enabled {
			continue
		}
		n := inventory.Node{Key: t.Key(), Name: t.Name, Severity: inventory.High, ConfirmS: t.ConfirmS,
			Flapping: true, Reminders: true}
		if t.Host != "" {
			n.Parents, n.Quiet, n.Host = []string{"host:" + t.Host}, true, t.Host
		}
		nodes = append(nodes, n)
	}
	nodes = append(nodes,
		inventory.Node{Key: keyBackup, Name: "Epiak", Severity: inventory.Medium},
		inventory.Node{Key: keyRollups, Name: "Epiak", Severity: inventory.Medium},
		inventory.Node{Key: keyClock, Name: "Epiak", Severity: inventory.High}) // no metric is stored: no limit can fire
	chans, err := m.channels.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range chans {
		nodes = append(nodes, inventory.Node{Key: channelKey(c.Name), Name: "Epiak", Severity: inventory.Medium})
	}
	// A reader reads through the address its URL names: its object depends on the host of that
	// address by the landing rule below, so that host's restart window covers it too (#650).
	landed := map[string]string{}
	if m.clusters != nil {
		// A cluster's reader: down when the API stops answering, the parent of the members whose
		// state comes from it (spec 005, data-model.md).
		cs, err := m.clusters.List(ctx)
		if err != nil {
			return nil, err
		}
		release := map[string]int64{}
		for _, c := range cs {
			if c.Enabled {
				nodes = append(nodes, inventory.Node{Key: proxmox.Key(c.Name), Name: c.Name, Severity: inventory.High,
					ConfirmS: inventory.DefaultConfirmS, Flapping: true, Reminders: true, Probe: true})
				release[proxmox.Key(c.Name)] = 2 * c.IntervalS
				if u, err := url.Parse(c.URL); err == nil {
					landed[proxmox.Key(c.Name)] = u.Hostname()
				}
			}
		}
		releaseAfterReads(nodes, release)
	}
	if m.coolify != nil {
		// An instance's reader, as a cluster's is (spec 012).
		cs, err := m.coolify.List(ctx)
		if err != nil {
			return nil, err
		}
		release := map[string]int64{}
		for _, c := range cs {
			if c.Enabled {
				nodes = append(nodes, inventory.Node{Key: coolify.Key(c.Name), Name: c.Name, Severity: inventory.High,
					ConfirmS: inventory.DefaultConfirmS, Flapping: true, Reminders: true, Probe: true})
				release[coolify.Key(c.Name)] = 2 * c.IntervalS
				if u, err := url.Parse(c.URL); err == nil {
					landed[coolify.Key(c.Name)] = u.Hostname()
				}
			}
		}
		releaseAfterReads(nodes, release)
	}
	if m.plugins != nil {
		// A plugin's discovery, as a cluster's reader is (spec 067): down when it fails or is too slow.
		cs, err := m.plugins.List(ctx)
		if err != nil {
			return nil, err
		}
		release := map[string]int64{}
		for _, c := range cs {
			if c.Active {
				nodes = append(nodes, inventory.Node{Key: plugin.Key(c.Name), Name: c.Name, Severity: inventory.High,
					ConfirmS: inventory.DefaultConfirmS, Flapping: true, Reminders: true, Probe: true})
				release[plugin.Key(c.Name)] = 2 * int64(c.Limits.IntervalS)
			}
		}
		releaseAfterReads(nodes, release)
	}
	if m.containers != nil {
		cs, err := m.containers.Nodes(ctx)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, cs...)
	}
	if m.agents != nil {
		as, err := m.agents.Nodes(ctx)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, as...)
	}
	// After the readers are in, so a failing cluster or instance is held under the path as well
	// (spec 038): their APIs are reached over it.
	nodes = inventory.WithVantage(nodes, vantage)
	// Last: a check that lands on another host's address depends on that host too, and so does a
	// reader on the host its URL names, unless that would make a cycle with what is in by now
	// (spec 116, FR-030).
	if m.landings != nil {
		for id, ip := range m.landings() {
			landed[fmt.Sprintf("check:%d", id)] = ip
		}
	}
	if len(landed) > 0 {
		hosts, err := m.inv.ListHosts(ctx)
		if err != nil {
			return nil, err
		}
		nodes, _ = inventory.WithLandings(nodes, landed, inventory.HostAddresses(hosts))
	}
	return nodes, nil
}

// apply brings the engine, the schedulers and the notifier in line with the configuration.
func (m *monitoring) apply(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// A reader that removed a host took its windows with it; the cache must not hand them to a new host of
	// the same name.
	if err := m.windows.Load(ctx); err != nil {
		m.log.Error("loading the maintenance windows failed", "err", err)
	}
	s, err := m.settings.Get(ctx)
	if err == nil {
		var nodes []inventory.Node
		if nodes, err = m.nodes(ctx, s.VantageHosts); err == nil {
			err = m.engine.Reload(ctx, nodes, engineSettings(s))
		}
	}
	if err != nil {
		m.log.Error("applying the monitoring configuration failed", "err", err)
	}
	for _, r := range m.reload {
		if err := r(ctx); err != nil {
			m.log.Error("reloading after a change failed", "err", err)
		}
	}
	m.notify.Wake()
}

// applySoon asks for an apply without waiting for it. Requests made while an apply runs are served
// by one more apply after it: 500 agents enrolling at once cost a few applies, not 500, each of which
// reads every check (spec 003, found by profiling the 500-agent benchmark).
func (m *monitoring) applySoon() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// runApplies serves applySoon until ctx ends.
func (m *monitoring) runApplies(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
			m.apply(ctx)
		}
	}
}

// watch reports Epiak's own problems every minute: a failing automatic backup, failing rollups
// (FR-030), a clock so far behind the stored samples that new ones are refused (#682). Failing
// channels report themselves through the notifier.
func watch(ctx context.Context, clk clock.Clock, engine *incident.Engine, backups *backup.Service, off *offsite.Store, series *tsstore.Store) {
	t := clk.NewTicker(time.Minute)
	defer t.Stop()
	for {
		now := clk.Now()
		if st, err := backups.Automatic(ctx); err == nil {
			last, _ := off.LastStatus(ctx) // on a read error, no status: the local backup still reports
			failing, reason := backupFailure(st, last)
			engine.Report(keyBackup, failing, reason, now)
		}
		// Nothing is known before the first run since the start: a pass would close an open incident
		// that the next run opens again (#641).
		if rs := series.Status(); rs.LastRun != nil {
			failing, reason := rollupsFailure(rs)
			engine.Report(keyRollups, failing, reason, now)
		}
		behind := series.ClockBehind()
		engine.Report(keyClock, behind > 0, i18n.Coded("clock_behind", strconv.Itoa(int(behind.Seconds()))), now)
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

// rollupsFailure is whether the rollups signal is raised, and why: a window that keeps failing
// (spec 091) names itself; otherwise the last run's error, while no run has succeeded since.
func rollupsFailure(rs tsstore.RollupStatus) (bool, string) {
	if len(rs.Failing) > 0 {
		f := rs.Failing[0]
		return true, i18n.Coded("rollups_window", f.Resolution, f.WindowStart.Format(time.RFC3339), f.Error)
	}
	if rs.LastError != "" && (rs.LastSuccess == nil || rs.LastRun == nil || rs.LastRun.After(*rs.LastSuccess)) {
		return true, i18n.Coded("rollups", rs.LastError)
	}
	return false, ""
}

// releaseAfterReads gives each member whose state comes from a cluster's reader the release time
// of that reader: until the next read it still shows its node's outage, so it fails for two reads
// again before it counts on its own (spec 005, research R10, T043).
func releaseAfterReads(nodes []inventory.Node, release map[string]int64) {
	for i := range nodes {
		for _, p := range nodes[i].Parents {
			if r := release[p]; r > nodes[i].ReleaseS {
				nodes[i].ReleaseS = r
			}
		}
	}
}

// agentsBehind lists the agents that run a version other than the server's, for the weekly
// check-up (spec 044). An agent that is not connected still counts: its version is the last it
// reported.
func agentsBehind(agents *agentsrv.Service) func(context.Context) ([]healthreport.OldAgent, error) {
	return func(ctx context.Context) ([]healthreport.OldAgent, error) {
		list, err := agents.List(ctx)
		if err != nil {
			return nil, err
		}
		var out []healthreport.OldAgent
		for _, a := range list {
			if a.Behind {
				out = append(out, healthreport.OldAgent{Host: a.Host, Version: a.Version})
			}
		}
		return out, nil
	}
}

// backupFailure is whether the backup signal is raised, and why. The off-site copy shares the
// backup's signal: one object, "Epiak", and the reason says which part failed (spec 040). A local
// failure comes first: without a local backup there is nothing to copy.
func backupFailure(st backup.AutomaticStatus, last *offsite.Status) (bool, string) {
	if st.Failing {
		return true, i18n.Coded("backup", st.LastError)
	}
	if last != nil && !last.OK {
		return true, i18n.Coded("backup_offsite", last.Error)
	}
	return false, i18n.Coded("backup", st.LastError)
}
