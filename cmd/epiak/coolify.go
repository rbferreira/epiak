// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/inventory"
)

// coolHosts is each instance's member → host map the readers label series with, refreshed after
// every change of the inventory a reader makes.
type coolHosts struct {
	inv *inventory.Store
	m   atomic.Pointer[map[string]map[string]string]
}

func (p *coolHosts) refresh(ctx context.Context) error {
	m, err := p.inv.CoolifyHosts(ctx)
	if err != nil {
		return err
	}
	p.m.Store(&m)
	return nil
}

func (p *coolHosts) hostOf(instance, id string) string {
	if m := p.m.Load(); m != nil {
		return (*m)[instance][id]
	}
	return ""
}

// coolifySync keeps the inventory in step with each read (spec 012), records what it changed, and
// reports the state of the members no ping decides: a server Coolify marks unreachable or
// unusable, and a resource that is not up after it was seen running. A resource never seen running
// stays quiet (as a guest of Proxmox VE does, spec 005 T041).
func coolifySync(inv *inventory.Store, hosts *coolHosts, auditLog *audit.Log,
	report func(string, bool, string, time.Time),
	changed func(), log *slog.Logger) func(context.Context, string, *coolify.Snapshot) error {
	gone := &absences{}
	return func(ctx context.Context, instance string, s *coolify.Snapshot) error {
		// As for Proxmox VE (#364): a read without a single server, or a single resource, while the
		// inventory still follows some changes nothing.
		known, err := inv.CoolifyHosts(ctx)
		if err != nil {
			return err
		}
		if emptied(known[instance], coolify.KindServer+"/", len(s.Servers), len(s.Resources)) {
			log.Warn("coolify: a read without its servers or resources changed nothing", "instance", instance,
				"servers", len(s.Servers), "resources", len(s.Resources))
			return nil
		}
		members := inventory.CoolifyMembers(s)
		ids := make([]string, len(members))
		for i, m := range members {
			ids[i] = m.ID
		}
		// A member that leaves is let go after leaveAfter reads without it, never on a read that
		// skipped entries it did not understand: they may be the ones missing.
		ch, err := inv.SyncCoolifyHolding(ctx, instance, members, gone.hold(instance, known[instance], ids, s.Skipped > 0))
		if err != nil {
			return err
		}
		for _, p := range ch.Problems {
			log.Warn("coolify: a dependency was not set", "instance", instance, "problem", p)
		}
		if !ch.Empty() {
			actor := "coolify:" + instance
			rec := func(action string, names []string) {
				for _, n := range names {
					_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: actor,
						Action: action, Object: "host:" + n, Source: "coolify"})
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
		servers := map[string]coolify.Server{}
		for _, sv := range s.Servers {
			servers[sv.ID()] = sv
		}
		resources := map[string]coolify.Resource{}
		for _, r := range s.Resources {
			resources[r.ID()] = r
		}
		for _, id := range ch.ClusterState {
			failing, reason := false, ""
			if sv, ok := servers[id]; ok {
				if sv.Down() {
					failing, reason = true, "@coolify_server_unreachable"
				}
			} else if r, ok := resources[id]; ok {
				if r.State == "starting" {
					continue // a deploy, or a start in progress: not a failure, and not a recovery either
				}
				if !r.Up() && ch.Ran[id] && !ch.StoppedOK[id] { // spec 020: stopped is normal for it
					status := r.Status
					if status == "" {
						status = r.State
					}
					failing, reason = true, "@coolify_status|"+status
				}
			} else {
				continue
			}
			report("host:"+ch.Hosts[id], failing, reason, s.At)
		}
		return nil
	}
}
