// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/keep"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// installThresholds defines every package's thresholds in the store: a new version of a package
// updates them, and a user's adjustments stay (FR-004).
func installThresholds(ctx context.Context, set *packages.Set, store *thresholds.Store) error {
	for _, p := range set.All() {
		for _, t := range p.Thresholds {
			if err := store.Define(ctx, thresholds.Definition{Package: p.ID, Name: t.Name, Expr: t.Expr, Op: t.Op,
				Unit: t.Unit, Severity: t.Severity, Value: t.Value, ForS: t.ForS}); err != nil {
				return fmt.Errorf("package %s, threshold %s: %w", p.ID, t.Name, err)
			}
		}
	}
	return nil
}

// packageFor is what a host's agent runs and keeps (spec 005, research R4). A host whose package
// Epiak chooses has an agent, since its agent is asking, so it is Linux even before the next
// automatic pass records it.
func packageFor(set *packages.Set, inv *inventory.Store) func(context.Context, string) (agentproto.Package, error) {
	return func(ctx context.Context, host string) (agentproto.Package, error) {
		h, err := inv.GetHost(ctx, host)
		if err != nil {
			return agentproto.Package{}, err
		}
		id := h.Package
		if h.PackageChosenBy == inventory.ChosenAuto {
			id = packages.Auto(true, false, false)
		}
		if id == nil {
			return set.Get("").ForAgent(), nil // nil package: none
		}
		p := set.Get(*id)
		if p == nil {
			return agentproto.Package{}, fmt.Errorf("package %q is not shipped with this version", *id)
		}
		return p.ForAgent(), nil
	}
}

// vectorer runs an instant query: query.Engine.
type vectorer interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// assignPackages records the package Epiak chooses for each host from its sources (FR-003), and
// sends a changed one to the host's agent. An administrator's choice is never touched.
func assignPackages(inv *inventory.Store, agents *agentsrv.Service, q vectorer, now func() time.Time, log *slog.Logger,
	reloadTargets func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		hosts, err := inv.ListHosts(ctx)
		if err != nil {
			return err
		}
		withAgent := map[string]bool{}
		as, err := agents.List(ctx)
		if err != nil {
			return err
		}
		for _, a := range as {
			withAgent[a.Host] = true
		}
		// node_exporter's series from a target attached to the host; a failed query only means
		// no target counts this time.
		withNode := map[string]bool{}
		if samples, err := q.Vector(ctx, `count by (host) (node_boot_time_seconds{host!=""})`, now()); err == nil {
			for _, s := range samples {
				withNode[s.Labels["host"]] = true
			}
		} else {
			log.Warn("finding the hosts with node_exporter series failed", "err", err)
		}
		// windows_exporter's, the same way (spec 022).
		withWindows := map[string]bool{}
		if samples, err := q.Vector(ctx, `count by (host) (windows_system_boot_time_timestamp{host!=""})`, now()); err == nil {
			for _, s := range samples {
				withWindows[s.Labels["host"]] = true
			}
		} else {
			log.Warn("finding the hosts with windows_exporter series failed", "err", err)
		}
		want := make(map[string]*string, len(hosts))
		for _, h := range hosts {
			want[h.Name] = packages.Auto(withAgent[h.Name], withNode[h.Name], withWindows[h.Name])
		}
		changed, err := inv.AutoPackages(ctx, want)
		if err != nil {
			return err
		}
		for _, h := range changed {
			log.Info("package chosen", "host", h, "package", ptr(want[h]))
			agents.SendPackage(ctx, h)
		}
		if len(changed) > 0 {
			return reloadTargets(ctx) // a target of a host whose package changed filters anew
		}
		return nil
	}
}

// keepFor gives the collection of targets the package rules of a target's host (research R5).
func keepFor(set *packages.Set, inv *inventory.Store) func(string) (*keep.Set, string) {
	return func(host string) (*keep.Set, string) {
		h, err := inv.GetHost(context.Background(), host)
		if err != nil || h.Package == nil {
			return nil, ""
		}
		p := set.Get(*h.Package)
		if p == nil {
			return nil, ""
		}
		return p.KeepSet(), fmt.Sprintf("%s/%d", p.ID, p.Version)
	}
}

func ptr(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

// hostPackages are the packages a host's own source can be given: the configuration file's
// choices are checked against them.
func hostPackages(set *packages.Set) []string {
	var out []string
	for _, p := range set.All() {
		if p.Source == packages.SourceHost {
			out = append(out, p.ID)
		}
	}
	return out
}
