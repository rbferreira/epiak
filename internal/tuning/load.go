// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package tuning

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// loadTargets reads the checks, the hosts' ping checks and the thresholds the rules can tune. A
// check of a host is keyed by its host ("host:<name>", the root of the host's incidents), so its
// incidents are tuned through the host's ping check (R4). A host without a ping check gets none.
func loadTargets(ctx context.Context, d *db.DB) (map[string]*target, error) {
	out := map[string]*target{}
	checks := map[int64]*target{}

	rows, err := d.Read().QueryContext(ctx, `SELECT c.id, c.name, c.confirm_s, c.enabled, IFNULL(h.name, '')
		FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`)
	if err != nil {
		return nil, fmt.Errorf("tuning: checks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name, host string
		var confirm int64
		var enabled bool
		if err := rows.Scan(&id, &name, &confirm, &enabled, &host); err != nil {
			return nil, err
		}
		t := &target{name: name, link: fmt.Sprintf("/checks/%d", id), enabled: enabled,
			current: float64(confirm), key: fmt.Sprintf("check:%d", id)}
		if host != "" {
			t.name = host + " · " + name
		}
		checks[id] = t
		out[t.key] = t
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hosts, err := d.Read().QueryContext(ctx, `SELECT name, IFNULL(host_check_id, 0) FROM hosts WHERE IFNULL(host_check_id, 0) != 0`)
	if err != nil {
		return nil, fmt.Errorf("tuning: hosts: %w", err)
	}
	defer func() { _ = hosts.Close() }()
	for hosts.Next() {
		var name string
		var ping int64
		if err := hosts.Scan(&name, &ping); err != nil {
			return nil, err
		}
		c := checks[ping]
		if c == nil {
			continue // the ping check is gone: nothing to tune
		}
		out["host:"+name] = &target{key: "host:" + name, name: name, link: c.link,
			enabled: c.enabled, current: c.current}
	}
	if err := hosts.Err(); err != nil {
		return nil, err
	}

	ths, err := d.Read().QueryContext(ctx, `SELECT id, package, name, op, value, for_s, enabled, unit FROM thresholds`)
	if err != nil {
		return nil, fmt.Errorf("tuning: thresholds: %w", err)
	}
	defer func() { _ = ths.Close() }()
	for ths.Next() {
		var id, forS int64
		var pkg, name, op, unit string
		var value float64
		var enabled bool
		if err := ths.Scan(&id, &pkg, &name, &op, &value, &forS, &enabled, &unit); err != nil {
			return nil, err
		}
		out[fmt.Sprintf("threshold:%d", id)] = &target{threshold: true, key: fmt.Sprintf("threshold:%d", id),
			name: pkg + " · " + name, link: "/settings/thresholds", enabled: enabled, current: float64(forS),
			op: op, value: value, percent: unit == thresholds.Percent}
	}
	return out, ths.Err()
}

// loadIncidents attaches the incidents of [from, to) to their targets. Merged incidents and those
// opened during maintenance are not counted (spec 002: maintenance is not flapping).
func loadIncidents(ctx context.Context, d *db.DB, from, to time.Time, targets map[string]*target) error {
	rows, err := d.Read().QueryContext(ctx, `SELECT root, opened_at, resolved_at, IFNULL(resolution, ''), changes, maintenance
		FROM incidents WHERE opened_at >= ? AND opened_at < ? AND IFNULL(resolution, '') != 'merged'`,
		db.FormatTime(from), db.FormatTime(to))
	if err != nil {
		return fmt.Errorf("tuning: incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var root, opened, resolution string
		var resolved *string
		var changes int
		var maintenance bool
		if err := rows.Scan(&root, &opened, &resolved, &resolution, &changes, &maintenance); err != nil {
			return err
		}
		if maintenance {
			continue
		}
		o, err := db.ParseTime(opened)
		if err != nil {
			return err
		}
		i := inc{opened: o, recovered: resolution == "recovered", changes: changes}
		if resolved != nil {
			r, err := db.ParseTime(*resolved)
			if err != nil {
				return err
			}
			i.resolved = &r
		}
		key, blips := keyOf(root)
		t := targets[key]
		if t == nil {
			continue
		}
		if blips {
			t.blips = append(t.blips, i)
		} else {
			t.own = append(t.own, i)
		}
	}
	return rows.Err()
}

// keyOf returns the target key of an incident root and whether it is a micro-outage root:
// "check:3/blips" is check:3 with blips, and "threshold:7/ab12" is threshold:7.
func keyOf(root string) (string, bool) {
	base, blips := strings.CutSuffix(root, "/blips")
	if strings.HasPrefix(base, "threshold:") {
		if i := strings.Index(base, "/"); i >= 0 {
			base = base[:i]
		}
	}
	return base, blips
}
