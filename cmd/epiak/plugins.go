// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin"
)

// pluginMembers turns a plugin's discovery into the members the inventory follows.
func pluginMembers(objs []plugin.Object) []inventory.PluginMember {
	out := make([]inventory.PluginMember, 0, len(objs))
	for _, o := range objs {
		m := inventory.PluginMember{ID: o.ID, Kind: o.Kind, Name: o.Name, Parent: o.Parent,
			Up: o.State == plugin.StateUp, Down: o.State == plugin.StateDown,
			Addresses: o.Addresses, Identifiers: o.Identifiers}
		if len(o.Addresses) > 0 {
			m.Address = o.Addresses[0]
		}
		out = append(out, m)
	}
	return out
}

// pluginSync keeps the inventory in step with each discovery (spec 067), as coolifySync does for
// an instance: it records what it changed, and reports the state of the members no ping decides.
// An object that is down is failing; stopped raises nothing, and unknown changes nothing: the last report stands. An object that is not up
// and whose host is on demand (spec 020, #254) is muted, as an on-demand Proxmox guest is.
func pluginSync(inv *inventory.Store, stopped *pveStopped, auditLog *audit.Log, report func(string, bool, string, time.Time),
	changed func(), log *slog.Logger) func(context.Context, string, *plugin.Snapshot) (map[string]string, error) {
	return func(ctx context.Context, name string, s *plugin.Snapshot) (map[string]string, error) {
		// As for Proxmox VE and Coolify (#364): a discovery without a single object, while the inventory
		// still follows some, is not believed (a device in setup mode, a lost permission answer with an
		// empty list); the hosts stay until a discovery has them again.
		known, err := inv.PluginHosts(ctx)
		if err != nil {
			return nil, err
		}
		if len(s.Objects) == 0 && len(known[name]) > 0 {
			log.Warn("plugin: a discovery without objects changed nothing", "plugin", name)
			return known[name], nil
		}
		members := pluginMembers(s.Objects)
		ch, err := inv.SyncPlugin(ctx, name, members)
		if err != nil {
			return nil, err
		}
		for _, p := range ch.Problems {
			log.Warn("plugin: a dependency was not set", "plugin", name, "problem", p)
		}
		if !ch.Empty() {
			actor := "plugin:" + name
			rec := func(action string, names []string) {
				for _, n := range names {
					_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: actor,
						Action: action, Object: "host:" + n, Source: "plugin"})
				}
			}
			rec("host.create", ch.Added)
			rec("host.adopt", ch.Adopted)
			rec("host.move", ch.Moved)
			rec("host.readdress", ch.Readdr)
			rec("host.delete", ch.Removed)
			rec("host.unlink", ch.Unlinked)
			auditJoined(ctx, auditLog, ch.Linked)
			changed()
		}
		byID := map[string]plugin.Object{}
		muted, running := map[string]bool{}, map[string]bool{}
		for _, o := range s.Objects {
			byID[o.ID] = o
			if o.State == plugin.StateUp && ch.Hosts[o.ID] != "" {
				running["host:"+ch.Hosts[o.ID]] = true
			}
			if o.State != plugin.StateUp && ch.StoppedOK[o.ID] && ch.Hosts[o.ID] != "" {
				muted["host:"+ch.Hosts[o.ID]] = true
			}
		}
		stopped.set(plugin.Key(name), s.At, nil, muted, running)
		for _, id := range ch.ClusterState {
			o, ok := byID[id]
			if !ok {
				continue
			}
			if o.State == plugin.StateUnknown {
				continue // a read that cannot tell leaves the last report standing
			}
			failing := o.State == plugin.StateDown && !ch.StoppedOK[id]
			reason := ""
			if failing {
				reason = "@plugin_object_down"
			}
			report("host:"+ch.Hosts[id], failing, reason, s.At)
		}
		return ch.Hosts, nil
	}
}

// auditJoined records the hosts the matching joined by itself (spec 069): equal name and address.
func auditJoined(ctx context.Context, auditLog *audit.Log, linked []inventory.Joined) {
	for _, j := range linked {
		_ = auditLog.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "epiak",
			Action: "host.match.link", Object: "host:" + j.Host, Source: "match",
			Detail: map[string]any{"with": j.With, "plugin": j.Plugin, "object": j.Object, "auto": true, "reasons": j.Reasons}})
	}
}
