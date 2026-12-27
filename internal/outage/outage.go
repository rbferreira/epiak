// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package outage keeps the possible power cuts (spec 119): machines apart from each other that
// restarted without a clean shutdown while Epiak was away. An outage is worked out from the stored
// series after a start that settles (spec 101), kept with the hosts that went down, and answers the
// incident engine, which opens nothing for a restart that belongs to one.
package outage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/query"
)

const (
	// watchFor is how long after a start its outage may still be found, and is looked at closely: as
	// long as a restart without a clean shutdown is held against a host (package linux,
	// reboot_unclean).
	watchFor = time.Hour
	// keepLooking is how long a host that did not come back is waited for.
	keepLooking = 30 * 24 * time.Hour
	// sameBoot is how far apart two readings of one boot may be: a machine without a battery for its
	// clock starts with the wrong time and corrects it.
	sameBoot = 2 * time.Minute

	closely, seldom = 15 * time.Second, 5 * time.Minute
)

// Host is a host that went down in an outage.
type Host struct {
	Host    string     `json:"host"`
	Machine string     `json:"machine,omitempty"` // the host it runs on; empty for a machine of its own
	Unclean bool       `json:"unclean"`           // its agent said the shutdown was not clean
	BackAt  *time.Time `json:"back_at"`           // when it started again; null while it has not
}

// Outage is a possible power cut.
type Outage struct {
	ID        int64     `json:"id"`
	StartedAt time.Time `json:"started_at"` // when Epiak was last known alive before it
	EndedAt   time.Time `json:"ended_at"`   // when Epiak came back
	Hosts     []Host    `json:"hosts"`
}

// Querier is the part of the query engine the service needs.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// Service finds, keeps and answers for the outages.
type Service struct {
	DB    *db.DB
	Query Querier
	Clock clock.Clock
	Log   *slog.Logger

	mu       sync.Mutex
	from, to time.Time            // the absence of the start being watched; zero when none
	list     []Outage             // of the last keepLooking, newest first
	boots    map[string]time.Time // when each host last started, as last read
	looked   time.Time
}

var _ incident.Outages = (*Service)(nil)

// Load reads the outages kept, before the engine asks about them.
func (s *Service) Load(ctx context.Context) error {
	list, err := List(ctx, s.DB, s.Clock.Now().Add(-keepLooking), s.Clock.Now(), 100)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.list = list
	s.mu.Unlock()
	return nil
}

// Watch looks for an outage in Epiak's absence from from to to, the one a settling start ended.
// Power that comes and goes is one outage: when the run before was shorter than a settling, the
// absence that preceded it is part of this one.
func (s *Service) Watch(ctx context.Context, from, to time.Time) error {
	for {
		var earlier string
		err := s.DB.Read().QueryRowContext(ctx, `SELECT started_at FROM absences WHERE how = 'unclean' AND started_at < ?1 AND ended_at <= ?1 AND ended_at > ?2
			ORDER BY started_at DESC LIMIT 1`, db.FormatTime(from), db.FormatTime(from.Add(-incident.SettleMax))).Scan(&earlier)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return fmt.Errorf("outage: %w", err)
		}
		if from, err = db.ParseTime(earlier); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.from, s.to = from, to
	s.mu.Unlock()
	return nil
}

// Covers says whether host's last restart belongs to an outage: it went down in one and either has
// not been seen back yet, or has not started again since it came back.
func (s *Service) Covers(host string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.list {
		for _, h := range o.Hosts {
			if h.Host != host {
				continue
			}
			return h.BackAt == nil || at.Sub(*h.BackAt) < watchFor+seldom && !s.boots[host].After(h.BackAt.Add(sameBoot))
		}
	}
	return false
}

// Current is what the summary of the settling says of the outage it closes; nil when there is none.
func (s *Service) Current() *incident.OutageSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.list {
		if s.to.IsZero() || !o.EndedAt.Equal(s.to) {
			continue
		}
		sum := &incident.OutageSummary{StartedAt: o.StartedAt}
		for _, h := range o.Hosts {
			if h.BackAt == nil {
				continue
			}
			sum.HostsBack++
			if h.Machine == "" {
				sum.Machines = append(sum.Machines, h.Host)
			}
		}
		return sum
	}
	return nil
}

// Run looks until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := s.Clock.NewTicker(closely)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			if !s.due() {
				continue
			}
			if err := s.Look(ctx); err != nil && ctx.Err() == nil {
				s.Log.Error("looking for a power cut failed", "err", err)
			}
		}
	}
}

// due says whether there is something to look at now: closely in the first hour after an outage's
// start, seldom while a host of one is not back.
func (s *Service) due() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Clock.Now()
	if !s.to.IsZero() && now.Sub(s.to) < watchFor {
		return true
	}
	for _, o := range s.list {
		if now.Sub(o.EndedAt) < watchFor {
			return true
		}
		if now.Sub(s.looked) >= seldom && slices.ContainsFunc(o.Hosts, func(h Host) bool { return h.BackAt == nil || now.Sub(*h.BackAt) < watchFor }) {
			return true
		}
	}
	return false
}

// Look brings the outages up to date with what the hosts report now, and records the one being
// watched for when two machines apart from each other show it.
func (s *Service) Look(ctx context.Context) error {
	now := s.Clock.Now()
	s.mu.Lock()
	from, to := s.from, s.to
	s.looked = now
	s.mu.Unlock()
	if err := s.Load(ctx); err != nil { // hosts renamed or removed since
		return err
	}
	s.mu.Lock()
	list := slices.Clone(s.list)
	s.mu.Unlock()

	boots := map[string]time.Time{}
	changed := false
	for _, o := range list {
		if o.EndedAt.Equal(to) {
			from = time.Time{} // recorded already
		}
		c, err := s.update(ctx, o, now, boots)
		if err != nil {
			return err
		}
		changed = changed || c
	}
	if !to.IsZero() && !from.IsZero() && now.Sub(to) < watchFor {
		c, err := s.find(ctx, from, to, now)
		if err != nil {
			return err
		}
		changed = changed || c
	}
	if changed {
		if err := s.Load(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.boots = boots
	s.mu.Unlock()
	return nil
}

// update writes what changed in o: a host that came back, one that says its shutdown was not
// clean, and one that turns out to have stayed on. It adds to boots what it read.
func (s *Service) update(ctx context.Context, o Outage, now time.Time, boots map[string]time.Time) (bool, error) {
	open := now.Sub(o.EndedAt) < watchFor || slices.ContainsFunc(o.Hosts, func(h Host) bool { return h.BackAt == nil || now.Sub(*h.BackAt) < watchFor })
	if !open {
		return false, nil
	}
	started, err := s.started(ctx, now, o.EndedAt)
	if err != nil {
		return false, err
	}
	clean, err := s.clean(ctx, now, o.EndedAt)
	if err != nil {
		return false, err
	}
	changed := false
	for _, h := range o.Hosts {
		boot, ok := started[h.Host]
		if !ok {
			continue
		}
		wasClean, said := clean[h.Host]
		unclean := said && !wasClean
		if boots[h.Host].Before(boot) {
			boots[h.Host] = boot
		}
		switch {
		case !boot.After(o.StartedAt): // it stayed on; Epiak only had not heard from it yet
			err = s.exec(ctx, `DELETE FROM outage_hosts WHERE outage_id = ? AND host_id = (SELECT id FROM hosts WHERE name = ?)`, o.ID, h.Host)
		case h.BackAt == nil,
			// Power that comes and goes for a few minutes is still this outage.
			boot.After(h.BackAt.Add(sameBoot)) && boot.Before(o.EndedAt.Add(incident.SettleMax)),
			unclean && !h.Unclean && !boot.After(h.BackAt.Add(sameBoot)):
			err = s.exec(ctx, `UPDATE outage_hosts SET back_at = ?, unclean = ? WHERE outage_id = ? AND host_id = (SELECT id FROM hosts WHERE name = ?)`,
				db.FormatTime(boot), unclean, o.ID, h.Host)
		default:
			continue
		}
		if err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// find records the outage of the absence from from to to, when there is one (FR-001, FR-003).
func (s *Service) find(ctx context.Context, from, to, now time.Time) (bool, error) {
	before, err := s.started(ctx, from, time.Time{})
	if err != nil {
		return false, err
	}
	started, err := s.started(ctx, now, to)
	if err != nil {
		return false, err
	}
	clean, err := s.clean(ctx, now, to)
	if err != nil {
		return false, err
	}
	machineOf, err := s.machines(ctx, from)
	if err != nil {
		return false, err
	}
	var hosts []Host
	apart := map[string]bool{}
	for host := range before {
		h := Host{Host: host}
		if boot, ok := started[host]; ok {
			if !boot.After(from) {
				continue // it stayed on
			}
			wasClean, said := clean[host]
			h.BackAt, h.Unclean = &boot, said && !wasClean
		}
		machine := host
		if m, ok := machineOf[host]; ok {
			machine, h.Machine = m, m
		}
		// A guest killed by a node that was shut down properly, or that did not stop at all, says
		// nothing of the power.
		boot, known := started[machine]
		if h.Unclean && !clean[machine] && (!known || boot.After(from)) {
			apart[machine] = true
		}
		hosts = append(hosts, h)
	}
	if len(apart) < 2 {
		return false, nil
	}
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO outages (started_at, ended_at) VALUES (?, ?)
			ON CONFLICT (started_at) DO UPDATE SET ended_at = excluded.ended_at RETURNING id`, db.FormatTime(from), db.FormatTime(to)).Scan(&id); err != nil {
			return err
		}
		for _, h := range hosts {
			var back any
			if h.BackAt != nil {
				back = db.FormatTime(*h.BackAt)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO outage_hosts (outage_id, host_id, machine_id, unclean, back_at)
				SELECT ?, id, (SELECT id FROM hosts WHERE name = ?), ?, ? FROM hosts WHERE name = ?
				ON CONFLICT (outage_id, host_id) DO UPDATE SET unclean = excluded.unclean, back_at = excluded.back_at`,
				id, h.Machine, h.Unclean, back, h.Host); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("outage: %w", err)
	}
	s.Log.Info("possible power cut recorded", "from", from, "to", to, "hosts", len(hosts), "machines", len(apart))
	return true, nil
}

func (s *Service) exec(ctx context.Context, q string, args ...any) error {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	})
	if err != nil {
		return fmt.Errorf("outage: %w", err)
	}
	return nil
}

// since keeps the samples of a selector taken after a moment, so that what a host said before Epiak
// went away does not count as what it says now.
func since(selector string, after time.Time) string {
	if after.IsZero() {
		return selector
	}
	return fmt.Sprintf(`(%s and timestamp(%s) > %.3f)`, selector, selector, float64(after.UnixMilli())/1000)
}

// started is when each host that reported around at, after the moment after, started: by its agent
// or exporter, and by its Proxmox VE cluster. A container's agent reads the start of its node; the
// cluster knows the container's own, which is later.
func (s *Service) started(ctx context.Context, at, after time.Time) (map[string]time.Time, error) {
	const uptime = `pve_uptime_seconds{host!="",id=~"(node|qemu|lxc)/.+"}`
	expr := `max by (host) (` + since(`node_boot_time_seconds{host!=""}`, after) +
		` or ` + since(`windows_system_boot_time_timestamp{host!=""}`, after) +
		` or ((timestamp(` + uptime + `) - ` + uptime + `) and ` + since(uptime, after) + ` > 0))`
	samples, err := s.Query.Vector(ctx, expr, at)
	if err != nil {
		return nil, fmt.Errorf("outage: when the hosts started: %w", err)
	}
	out := make(map[string]time.Time, len(samples))
	for _, x := range samples {
		out[x.Labels["host"]] = time.UnixMilli(int64(x.Value * 1000)).UTC()
	}
	return out, nil
}

// clean is whether each host's last shutdown was clean, by what its agent said after the moment
// after. A host whose agent cannot tell (a container's) is not in it.
func (s *Service) clean(ctx context.Context, at, after time.Time) (map[string]bool, error) {
	samples, err := s.Query.Vector(ctx, `min by (host) (`+since(`epiak_last_shutdown_clean{host!=""}`, after)+`)`, at)
	if err != nil {
		return nil, fmt.Errorf("outage: how the hosts stopped: %w", err)
	}
	out := make(map[string]bool, len(samples))
	for _, x := range samples {
		out[x.Labels["host"]] = x.Value != 0
	}
	return out, nil
}

// machines is the node each guest of a Proxmox VE cluster ran on at a moment: the node's host, or
// "cluster/node" when it has none, which still tells two machines apart.
// shortcut: a VM whose hypervisor no cluster reads counts as a machine, add its hypervisor when an
// agent says which one it runs on.
func (s *Service) machines(ctx context.Context, at time.Time) (map[string]string, error) {
	guests, err := s.Query.Vector(ctx, `pve_guest_info{host!=""}`, at)
	if err != nil {
		return nil, fmt.Errorf("outage: where the guests run: %w", err)
	}
	nodes, err := s.Query.Vector(ctx, `pve_node_info{host!=""}`, at)
	if err != nil {
		return nil, fmt.Errorf("outage: the nodes: %w", err)
	}
	hostOf := map[string]string{}
	for _, n := range nodes {
		hostOf[n.Labels["cluster"]+"/"+n.Labels["name"]] = n.Labels["host"]
	}
	out := make(map[string]string, len(guests))
	for _, g := range guests {
		node := g.Labels["cluster"] + "/" + g.Labels["node"]
		if h, ok := hostOf[node]; ok {
			node = h
		}
		out[g.Labels["host"]] = node
	}
	return out, nil
}

// List returns the outages that began between from and to, newest first, at most limit, each with its
// hosts: the machines first, in the order they came back, then what runs on them.
func List(ctx context.Context, d *db.DB, from, to time.Time, limit int) ([]Outage, error) {
	rows, err := d.Read().QueryContext(ctx, `SELECT o.id, o.started_at, o.ended_at, IFNULL(h.name, ''), IFNULL(m.name, ''), IFNULL(x.unclean, 0), x.back_at
		FROM (SELECT * FROM outages WHERE started_at >= ? AND started_at <= ? ORDER BY started_at DESC LIMIT ?) o
		LEFT JOIN outage_hosts x ON x.outage_id = o.id LEFT JOIN hosts h ON h.id = x.host_id LEFT JOIN hosts m ON m.id = x.machine_id
		ORDER BY o.started_at DESC, x.machine_id IS NOT NULL, x.back_at IS NULL, x.back_at, h.name`, db.FormatTime(from), db.FormatTime(to), limit)
	if err != nil {
		return nil, fmt.Errorf("outage: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Outage{}
	for rows.Next() {
		var o Outage
		var h Host
		var started, ended string
		var back sql.NullString
		if err := rows.Scan(&o.ID, &started, &ended, &h.Host, &h.Machine, &h.Unclean, &back); err != nil {
			return nil, fmt.Errorf("outage: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != o.ID {
			if o.StartedAt, err = db.ParseTime(started); err != nil {
				return nil, err
			}
			if o.EndedAt, err = db.ParseTime(ended); err != nil {
				return nil, err
			}
			o.Hosts = []Host{}
			out = append(out, o)
		}
		if h.Host == "" {
			continue
		}
		if back.Valid {
			t, err := db.ParseTime(back.String)
			if err != nil {
				return nil, err
			}
			h.BackAt = &t
		}
		last := &out[len(out)-1]
		last.Hosts = append(last.Hosts, h)
	}
	return out, rows.Err()
}
