// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/proxmox"
)

// pveHosts is each cluster's member → host map the readers label series with, refreshed after
// every change of the inventory a reader makes.
type pveHosts struct {
	inv *inventory.Store
	m   atomic.Pointer[map[string]map[string]string]
}

func (p *pveHosts) refresh(ctx context.Context) error {
	m, err := p.inv.ProxmoxHosts(ctx)
	if err != nil {
		return err
	}
	p.m.Store(&m)
	return nil
}

func (p *pveHosts) hostOf(cluster, id string) string {
	if m := p.m.Load(); m != nil {
		return (*m)[cluster][id]
	}
	return ""
}

// emptied says whether a reader's read lost every member of a kind the inventory still follows:
// known are the members the inventory has of this cluster or instance (by id), machines the ids of
// the machines (nodes, servers) start with, and the read has that many machines and the rest (#364).
func emptied(known map[string]string, machines string, readMachines, readOthers int) bool {
	var haveMachines, haveOthers bool
	for id := range known {
		if strings.HasPrefix(id, machines) {
			haveMachines = true
		} else {
			haveOthers = true
		}
	}
	return haveMachines && readMachines == 0 || haveOthers && readOthers == 0
}

// maintenances is in maintenance when any of its parts is.
type maintenances []incident.Maintenance

func (ms maintenances) Active(key string, at time.Time) bool {
	for _, m := range ms {
		if m.Active(key, at) {
			return true
		}
	}
	return false
}

// stoppedFor is how long a read's stopped guests stay in maintenance without a newer read: a
// cluster that stops answering, or is removed, lets them go. An on-demand machine (muted) is not
// let go: the switch says stopped is normal for it, and only a newer read that finds it running
// unmutes it (#254: a reader that lost its certificate turned every on-demand guest into alerts).
const stoppedFor = 30 * time.Minute

// runningFor is how long a read that found a machine running vouches for it: an on-demand host
// that stops answering is off, and silent, unless a reader saw it running this recently (#259).
const runningFor = 5 * time.Minute

// pveStopped holds, by reader ("lab", "plugin:unifi"), the hosts of the guests that were already stopped when the reader
// met them and have not run since, and do not start at boot: templates of a kind, test machines.
// They count as in maintenance, and so does whatever depends on them (spec 005, R10, T041). A
// guest seen running that stops is not here: a shutdown by mistake must be heard.
type pveStopped struct {
	mu sync.Mutex
	m  map[string]stoppedRead

	// Spec 101, FR-013: a guest that ran, is stopped, does not start at boot, and whose node started
	// after it was last seen running stopped because its node did, and stays off by its own
	// configuration. lastRun is when a read last saw each guest running ("cluster/id"); knownSince
	// bounds it for a guest not seen running since this run started (it ran, at the latest, when the
	// previous run was last alive). leftOff, when set, is told each such guest's host.
	lastRun    map[string]time.Time
	knownSince time.Time
	leftOff    func(host string)
}

// sawRunning records that a read found the guest id of cluster running at.
func (p *pveStopped) sawRunning(cluster, id string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastRun == nil {
		p.lastRun = map[string]time.Time{}
	}
	p.lastRun[cluster+"/"+id] = at
}

// leftOffByBoot says whether a stopped guest that ran is off because its node restarted and it is
// not set to start at boot (FR-013). Not known (its start-at-boot setting was not read, or its
// node's uptime): false, and today's rule applies.
func (p *pveStopped) leftOffByBoot(cluster string, g proxmox.Resource, s *proxmox.Snapshot, nodeStart map[string]time.Time) bool {
	if s.Slow == nil {
		return false
	}
	if on, ok := s.Slow.OnBoot[g.ID]; !ok || on {
		return false
	}
	started, ok := nodeStart[g.Node]
	if !ok {
		return false
	}
	p.mu.Lock()
	last, seen := p.lastRun[cluster+"/"+g.ID]
	p.mu.Unlock()
	if !seen {
		last = p.knownSince
	}
	return started.After(last)
}

type stoppedRead struct {
	at    time.Time
	hosts map[string]bool
	muted map[string]bool // spec 020: stopped is normal for them, so what fails is not counted
	// running holds the hosts of the machines the read found running (spec 020, #259).
	running map[string]bool
}

func (p *pveStopped) set(cluster string, at time.Time, hosts, muted, running map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]stoppedRead{}
	}
	p.m[cluster] = stoppedRead{at: at, hosts: hosts, muted: muted, running: running}
}

// Running implements incident.Muter: a reader read the machine running a moment ago.
func (p *pveStopped) Running(key string, at time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.m {
		if r.running[key] && at.Sub(r.at) < runningFor {
			return true
		}
	}
	return false
}

// Muted implements incident.Muter: a machine whose host says "stopped is normal" and that the
// last read found not running. Its failures, and those of what depends on it, are not counted,
// however old that read is.
func (p *pveStopped) Muted(key string, at time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.m {
		if r.muted[key] {
			return true
		}
	}
	return false
}

// Active implements incident.Maintenance.
func (p *pveStopped) Active(key string, at time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range p.m {
		if r.muted[key] || (r.hosts[key] && at.Sub(r.at) < stoppedFor) {
			return true
		}
	}
	return false
}

// proxmoxSync keeps the inventory in step with each read (spec 005, research R10), records what
// it changed, and reports the state of the members no ping decides: a node the cluster sees
// offline; a guest stopped though it starts at boot, or that ran and stopped. A guest that never
// ran here and does not start at boot is in maintenance.
func proxmoxSync(inv *inventory.Store, hosts *pveHosts, stopped *pveStopped, auditLog *audit.Log,
	report func(string, bool, string, time.Time),
	changed func(), log *slog.Logger) func(context.Context, string, *proxmox.Snapshot) error {
	gone := &absences{}
	return func(ctx context.Context, cluster string, s *proxmox.Snapshot) error {
		// A read without a single guest, or a single node, while the inventory still follows some is
		// not believed: a token that lost its rights reads an empty list with a good answer, and
		// every host the reader created would be deleted with its checks (#364). The hosts stay
		// until a read has them again; one deleted on purpose is removed by a person.
		known, err := inv.ProxmoxHosts(ctx)
		if err != nil {
			return err
		}
		if emptied(known[cluster], "node/", len(s.Nodes), len(s.Guests)) {
			log.Warn("proxmox: a read without its nodes or guests changed nothing", "cluster", cluster,
				"nodes", len(s.Nodes), "guests", len(s.Guests))
			return nil
		}
		members := inventory.ProxmoxMembers(s)
		ids := make([]string, len(members))
		for i, m := range members {
			ids[i] = m.ID
		}
		// A member that leaves is let go after leaveAfter reads without it, not at the first.
		held := gone.hold(cluster, known[cluster], ids, false)
		ch, err := inv.SyncProxmoxHolding(ctx, cluster, members, held)
		if err != nil {
			return err
		}
		for _, p := range ch.Problems {
			log.Warn("proxmox: a dependency was not set", "cluster", cluster, "problem", p)
		}
		if !ch.Empty() {
			actor := "proxmox:" + cluster
			rec := func(action string, names []string) {
				for _, n := range names {
					_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: actor,
						Action: action, Object: "host:" + n, Source: "proxmox"})
				}
			}
			rec("host.create", ch.Added)
			rec("host.adopt", ch.Adopted)
			rec("host.move", ch.Moved)
			rec("host.readdress", ch.Readdr)
			rec("host.delete", ch.Removed)
			rec("host.unlink", ch.Unlinked)
			if err := hosts.refresh(ctx); err != nil {
				return err
			}
			changed()
		}
		state := map[string]proxmox.Resource{}
		for _, n := range s.Nodes {
			state[n.ID] = n
		}
		nodeStart := map[string]time.Time{} // when each node started, from its uptime
		for _, n := range s.Nodes {
			if n.Status == "online" && n.Uptime > 0 {
				nodeStart[n.Node] = s.At.Add(-time.Duration(n.Uptime * float64(time.Second)))
			}
		}
		onPurpose, muted, running, leftOff := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, g := range s.Guests {
			state[g.ID] = g
			if g.Status == "running" {
				stopped.sawRunning(cluster, g.ID, s.At)
			}
			if g.Status == "running" && ch.Hosts[g.ID] != "" {
				running["host:"+ch.Hosts[g.ID]] = true
			}
			// Stopped with its node and not set to start at boot: off by its own configuration, read
			// as a guest that is off normally, at any time (spec 101, FR-013).
			if g.Status != "running" && ch.Ran[g.ID] && !ch.StoppedOK[g.ID] && ch.Hosts[g.ID] != "" && stopped.leftOffByBoot(cluster, g, s, nodeStart) {
				onPurpose["host:"+ch.Hosts[g.ID]], leftOff[g.ID] = true, true
				// Kept: the next reads, and the next run of Epiak, see a guest that has not run
				// since its node restarted, which the rule below already reads as off on purpose.
				if err := inv.ProxmoxLeftOff(ctx, ch.Hosts[g.ID]); err != nil {
					return err
				}
				if stopped.leftOff != nil {
					stopped.leftOff(ch.Hosts[g.ID])
				}
			}
			if g.Status != "running" && s.Slow != nil && !s.Slow.OnBoot[g.ID] && !ch.Ran[g.ID] && ch.Hosts[g.ID] != "" {
				onPurpose["host:"+ch.Hosts[g.ID]] = true
			}
			if g.Status != "running" && ch.StoppedOK[g.ID] && ch.Hosts[g.ID] != "" {
				muted["host:"+ch.Hosts[g.ID]] = true // an on-demand machine: stopped is normal (spec 020)
			}
		}
		// A member the read lacks and that stays for now is most often a guest destroyed on purpose:
		// its host is quiet while it waits, or its ping would alert for a machine that is gone.
		for id, stays := range held {
			if name := known[cluster][id]; stays && name != "" {
				onPurpose["host:"+name] = true
			}
		}
		stopped.set(cluster, s.At, onPurpose, muted, running)
		for _, id := range ch.ClusterState {
			r, ok := state[id]
			if !ok {
				continue
			}
			failing, reason := false, ""
			switch {
			case r.Type == "node" && r.Status != "online":
				failing, reason = true, "@proxmox_offline"
			case r.Type != "node" && r.Status != "running" && (ch.StoppedOK[id] || leftOff[id]):
				// stopped is normal, or left off by its own configuration after its node restarted
			case r.Type != "node" && r.Status != "running" && s.Slow != nil && s.Slow.OnBoot[id]:
				failing, reason = true, "@proxmox_stopped"
			case r.Type != "node" && r.Status != "running" && ch.Ran[id]:
				failing, reason = true, "@proxmox_stopped_ran"
			}
			report("host:"+ch.Hosts[id], failing, reason, s.At)
		}
		return nil
	}
}
