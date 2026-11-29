// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package containers

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

// ConfirmS is how long an engine or a container fails before it counts: two of the agent's
// rounds, so a container recreated between two lists is not a vanishing (spec 081, FR-021).
const ConfirmS = 120

// Reasons of the engine states (spec 081, FR-023).
var (
	ReasonUnreachable = i18n.Coded("docker_unreachable")
	ReasonVanished    = i18n.Coded("container_vanished")
)

// object is one container as the engine objects need it.
type object struct {
	host, name, linked string
	gone, expected     bool
}

// objects reads every container that is an engine object: not gone, or gone and expected.
func (s *Store) objects(ctx context.Context) ([]object, []string, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name, c.name, c.gone_at IS NOT NULL, c.expected,
		IFNULL((SELECT l.name FROM hosts l WHERE c.coolify_uuid != '' AND l.coolify_id = c.coolify_kind || '/' || c.coolify_uuid
			ORDER BY l.id LIMIT 1), '')
		FROM containers c JOIN hosts h ON h.id = c.host_id WHERE c.gone_at IS NULL OR c.expected = 1 ORDER BY h.name, c.name`)
	if err != nil {
		return nil, nil, fmt.Errorf("containers: objects: %w", err)
	}
	var out []object
	for rows.Next() {
		var o object
		if err := rows.Scan(&o.host, &o.name, &o.gone, &o.expected, &o.linked); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		out = append(out, o)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	hrows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name FROM container_hosts x JOIN hosts h ON h.id = x.host_id ORDER BY h.name`)
	if err != nil {
		return nil, nil, fmt.Errorf("containers: engines: %w", err)
	}
	defer func() { _ = hrows.Close() }()
	var hosts []string
	for hrows.Next() {
		var h string
		if err := hrows.Scan(&h); err != nil {
			return nil, nil, err
		}
		hosts = append(hosts, h)
	}
	return out, hosts, hrows.Err()
}

// Nodes returns the engine objects: each host's engine, under the host, and its containers, under
// the engine and, when linked, under their Coolify resource's host, quiet there (FR-021, FR-024).
func (s *Store) Nodes(ctx context.Context) ([]inventory.Node, error) {
	objs, hosts, err := s.objects(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]inventory.Node, 0, len(hosts)+len(objs))
	for _, h := range hosts {
		out = append(out, inventory.Node{Key: EngineKey(h), Name: i18n.Coded("docker", h), Parents: []string{"host:" + h},
			Severity: inventory.High, ConfirmS: ConfirmS, Flapping: true, Reminders: true, Host: h})
	}
	for _, o := range objs {
		n := inventory.Node{Key: Key(o.host, o.name), Name: i18n.Coded("container", o.host, o.name), Parents: []string{EngineKey(o.host)},
			Severity: inventory.High, ConfirmS: ConfirmS, Flapping: true, Reminders: true, Host: o.host}
		if o.linked != "" && o.linked != o.host {
			n.Parents = append(n.Parents, "host:"+o.linked)
			n.Quiet = true // the Coolify resource is the root (spec 081, FR-024)
		}
		out = append(out, n)
	}
	return out, nil
}

// Querier runs an instant query: query.Engine.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// Monitor reports the engine objects every Interval: an engine from epiak_docker_up, a container
// from its row while its engine is up. A stale list says nothing, so nothing is reported for the
// containers of an engine that is down or silent.
type Monitor struct {
	Store    *Store
	Query    Querier
	Report   func(key string, failing bool, reason string, at time.Time)
	Keep     func(key string) bool // an engine object with an open incident: its row is not pruned
	Clock    clock.Clock
	Log      *slog.Logger
	Interval time.Duration

	lastPrune time.Time
}

// Run reports until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	if m.Interval == 0 {
		m.Interval = time.Minute
	}
	t := m.Clock.NewTicker(m.Interval)
	defer t.Stop()
	for {
		m.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		}
	}
}

// Once reports every engine object now, and prunes once an hour.
func (m *Monitor) Once(ctx context.Context) {
	now := m.Clock.Now()
	up := map[string]bool{}
	samples, err := m.Query.Vector(ctx, `max by (host) (epiak_docker_up)`, now)
	if err != nil {
		m.Log.Warn("containers: reading epiak_docker_up failed", "err", err)
		return // a failed query is not an engine that stopped
	}
	for _, smp := range samples {
		if h := smp.Labels["host"]; h != "" {
			up[h] = smp.Value >= 1
		}
	}
	if err := m.Store.seen(ctx, up, now); err != nil {
		m.Log.Warn("containers: recording the engines failed", "err", err)
	}
	objs, hosts, err := m.Store.objects(ctx)
	if err != nil {
		m.Log.Warn("containers: reading the containers failed", "err", err)
		return
	}
	for _, h := range hosts {
		if v, ok := up[h]; ok {
			reason := ""
			if !v {
				reason = ReasonUnreachable
			}
			m.Report(EngineKey(h), !v, reason, now)
		}
	}
	for _, o := range objs {
		if !up[o.host] {
			continue
		}
		failing := o.gone && o.expected
		reason := ""
		if failing {
			reason = ReasonVanished
		}
		m.Report(Key(o.host, o.name), failing, reason, now)
	}
	if now.Sub(m.lastPrune) >= time.Hour {
		m.lastPrune = now
		if n, err := m.Store.Prune(ctx, m.Keep); err != nil {
			m.Log.Warn("containers: pruning failed", "err", err)
		} else if n > 0 {
			m.Log.Info("containers: removed the ones gone for 30 days", "count", n)
		}
	}
}

// seen records each engine's last answer.
func (s *Store) seen(ctx context.Context, up map[string]bool, now time.Time) error {
	if len(up) == 0 {
		return nil
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		for h, v := range up {
			if _, err := tx.ExecContext(ctx, `UPDATE container_hosts SET seen_at = ?, up = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`,
				db.FormatTime(now), v, h); err != nil {
				return err
			}
		}
		return nil
	})
}
