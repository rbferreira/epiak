// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package chartevents gathers what happened to one object in a range, for its charts (spec 043).
// It only reads: the incidents, maintenance windows, action runs, agent updates and audit entries
// are written by the parts that own them.
package chartevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/containers"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Event kinds.
const (
	IncidentOpened   = "incident_opened"
	IncidentResolved = "incident_resolved"
	Maintenance      = "maintenance"
	ActionRun        = "action_run"
	AgentUpdate      = "agent_update"
	ConfigChange     = "config_change"
	// Reboot and OOMKill are the host events of spec 087: Detail says how the machine went down
	// (shutdown) or what the kernel stopped (process, scope, count).
	Reboot  = "reboot"
	OOMKill = "oom_kill"
	// Shutdown is what the agent said at the start of a shutdown (spec 116); Detail has the kind.
	Shutdown = "shutdown"
	// Part 2: what the server raised from the lists the agent reported (a port opened or closed,
	// the firewall stopped, started, lost rules or changed).
	PortOpened       = "port_opened"
	PortClosed       = "port_closed"
	FirewallDisabled = "firewall_disabled"
	FirewallEnabled  = "firewall_enabled"
	FirewallWeakened = "firewall_weakened"
	FirewallChanged  = "firewall_changed"
)

// hostEventKinds are the host events drawn on a host's charts.
var hostEventKinds = []string{Reboot, Shutdown, OOMKill, PortOpened, PortClosed, FirewallDisabled, FirewallEnabled, FirewallWeakened, FirewallChanged}

// Most is how many events one answer holds.
const Most = 500

// MaxRange is the longest range one answer covers.
const MaxRange = 400 * 24 * time.Hour

// ErrObject is returned for an object that is neither a host nor a check.
var ErrObject = errors.New("chartevents: object is neither host:<name> nor check:<id>")

// Event is one thing that happened. The UI words it from Kind and Detail.
type Event struct {
	At     time.Time      `json:"at"`
	Until  *time.Time     `json:"until,omitempty"` // a stretch (maintenance); nil while it goes on or for a moment
	Kind   string         `json:"kind"`
	Actor  string         `json:"actor,omitempty"`
	Detail map[string]any `json:"detail,omitempty" i18n:"data"`
}

// Collector reads the events.
type Collector struct {
	DB      *db.DB
	Windows *inventory.Windows
}

// configActions are the audit entries that change how an object is watched. Maintenance and
// actions have marks of their own, so their audit lines are not repeated.
var configActions = []string{"host.create", "host.update", "host.renamed", "check.create", "check.update"}

// Collect returns the events of object (host:<name> or check:<id>) between from and to, oldest
// first, at most Most. Entries of the audit log are included only when audit is true.
func (c *Collector) Collect(ctx context.Context, object string, from, to time.Time, audit bool) ([]Event, error) {
	keys, host, err := keysOf(object)
	if err != nil {
		return nil, err
	}
	var out []Event
	steps := []func() ([]Event, error){
		func() ([]Event, error) { return c.incidents(ctx, keys, from, to) },
		func() ([]Event, error) { return c.maintenance(ctx, keys, from, to) },
	}
	if host != "" {
		steps = append(steps,
			func() ([]Event, error) { return c.actions(ctx, host, from, to) },
			func() ([]Event, error) { return c.updates(ctx, host, from, to) },
			func() ([]Event, error) { return c.hostEvents(ctx, host, from, to) },
		)
	}
	if audit {
		steps = append(steps, func() ([]Event, error) { return c.audit(ctx, keys, host, from, to) })
	}
	for _, step := range steps {
		es, err := step()
		if err != nil {
			return nil, err
		}
		out = append(out, es...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > Most {
		out = out[len(out)-Most:] // the most recent ones
	}
	return out, nil
}

// keysOf returns the object keys whose incidents belong on the object's charts, and the host's
// name when the object is a host.
func keysOf(object string) (keys []string, host string, err error) {
	switch {
	case strings.HasPrefix(object, "host:") && len(object) > len("host:"):
		name := strings.TrimPrefix(object, "host:")
		return []string{object, "agent:" + name}, name, nil
	case strings.HasPrefix(object, "check:") && len(object) > len("check:"):
		return []string{object}, "", nil
	}
	return nil, "", ErrObject
}

func in(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func anys(keys []string) []any {
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = k
	}
	return out
}

func (c *Collector) incidents(ctx context.Context, keys []string, from, to time.Time) ([]Event, error) {
	args := append(anys(keys), anys(keys)...)
	f, t := db.FormatTime(from), db.FormatTime(to)
	args = append(args, f, t, f, t)
	rows, err := c.DB.Read().QueryContext(ctx, `SELECT id, severity, opened_at, resolved_at, IFNULL(resolution, '') FROM incidents
		WHERE (root IN (`+in(len(keys))+`) OR id IN (SELECT incident_id FROM incident_impacts WHERE object IN (`+in(len(keys))+`)))
		AND ((opened_at >= ? AND opened_at < ?) OR (resolved_at >= ? AND resolved_at < ?))
		ORDER BY id DESC LIMIT ?`, append(args, Most)...)
	if err != nil {
		return nil, fmt.Errorf("chartevents: incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var id int64
		var sev, opened, resolution string
		var resolved *string
		if err := rows.Scan(&id, &sev, &opened, &resolved, &resolution); err != nil {
			return nil, fmt.Errorf("chartevents: incidents: %w", err)
		}
		if at, err := db.ParseTime(opened); err == nil && !at.Before(from) && at.Before(to) {
			out = append(out, Event{At: at, Kind: IncidentOpened, Detail: map[string]any{"id": id, "severity": sev}})
		}
		if resolved != nil {
			if at, err := db.ParseTime(*resolved); err == nil && !at.Before(from) && at.Before(to) {
				d := map[string]any{"id": id, "severity": sev}
				if resolution != "" {
					d["resolution"] = resolution
				}
				out = append(out, Event{At: at, Kind: IncidentResolved, Detail: d})
			}
		}
	}
	return out, rows.Err()
}

func (c *Collector) maintenance(ctx context.Context, keys []string, from, to time.Time) ([]Event, error) {
	if c.Windows == nil {
		return nil, nil
	}
	ws, err := c.Windows.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("chartevents: maintenance: %w", err)
	}
	loc := c.Windows.Location()
	var out []Event
	for _, w := range ws {
		if w.Object != keys[0] {
			continue // a host's window, not its agent's
		}
		for _, r := range w.Runs(from, to, loc) {
			e := Event{At: r.StartsAt, Until: r.EndsAt, Kind: Maintenance, Actor: w.CreatedBy, Detail: map[string]any{"id": w.ID, "window": w.Kind}}
			if w.Note != "" {
				e.Detail["note"] = w.Note
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func (c *Collector) actions(ctx context.Context, host string, from, to time.Time) ([]Event, error) {
	rows, err := c.DB.Read().QueryContext(ctx, `SELECT action, requested_by, requested_at, state FROM action_runs
		WHERE host = ? AND requested_at >= ? AND requested_at < ? ORDER BY id DESC LIMIT ?`,
		host, db.FormatTime(from), db.FormatTime(to), Most)
	if err != nil {
		return nil, fmt.Errorf("chartevents: actions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var action, by, at, state string
		if err := rows.Scan(&action, &by, &at, &state); err != nil {
			return nil, fmt.Errorf("chartevents: actions: %w", err)
		}
		t, err := db.ParseTime(at)
		if err != nil {
			continue
		}
		out = append(out, Event{At: t, Kind: ActionRun, Actor: by, Detail: map[string]any{"action": action, "state": state}})
	}
	return out, rows.Err()
}

func (c *Collector) updates(ctx context.Context, host string, from, to time.Time) ([]Event, error) {
	rows, err := c.DB.Read().QueryContext(ctx, `SELECT from_version, to_version, state, started_at FROM agent_updates
		WHERE host = ? AND started_at IS NOT NULL AND started_at >= ? AND started_at < ? ORDER BY id DESC LIMIT ?`,
		host, db.FormatTime(from), db.FormatTime(to), Most)
	if err != nil {
		return nil, fmt.Errorf("chartevents: updates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var fromV, toV, state, at string
		if err := rows.Scan(&fromV, &toV, &state, &at); err != nil {
			return nil, fmt.Errorf("chartevents: updates: %w", err)
		}
		t, err := db.ParseTime(at)
		if err != nil {
			continue
		}
		out = append(out, Event{At: t, Kind: AgentUpdate, Detail: map[string]any{"from": fromV, "to": toV, "state": state}})
	}
	return out, rows.Err()
}

// hostEvents are the reboots, OOM kills, ports opened and closed and firewall changes of the host
// (spec 087), and what its containers did (spec 081, FR-026). Kinds this version does not draw (the
// count of what the cap left out, kinds of a later version) are not returned. The machine's own
// events and its containers' are capped apart: a host whose containers churn does not push a reboot
// off the chart.
func (c *Collector) hostEvents(ctx context.Context, host string, from, to time.Time) ([]Event, error) {
	own, err := c.hostEventsOf(ctx, host, hostEventKinds, from, to)
	if err != nil {
		return nil, err
	}
	theirs, err := c.hostEventsOf(ctx, host, containers.EventKinds, from, to)
	return append(own, theirs...), err
}

func (c *Collector) hostEventsOf(ctx context.Context, host string, kinds []string, from, to time.Time) ([]Event, error) {
	args := []any{host}
	for _, k := range kinds {
		args = append(args, k)
	}
	args = append(args, db.FormatTime(from), db.FormatTime(to), Most)
	rows, err := c.DB.Read().QueryContext(ctx, `SELECT e.at, e.kind, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? AND e.kind IN (`+in(len(kinds))+`) AND e.at >= ? AND e.at < ? ORDER BY e.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("chartevents: host events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var at, kind, detail string
		if err := rows.Scan(&at, &kind, &detail); err != nil {
			return nil, fmt.Errorf("chartevents: host events: %w", err)
		}
		t, err := db.ParseTime(at)
		if err != nil {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(detail), &d)
		out = append(out, Event{At: t, Kind: kind, Detail: d})
	}
	return out, rows.Err()
}

func (c *Collector) audit(ctx context.Context, keys []string, host string, from, to time.Time) ([]Event, error) {
	// Threshold overrides name the threshold as the object and the host in the detail.
	q := `SELECT at, actor_name, action, detail FROM audit_log
		WHERE at >= ? AND at < ? AND ((object IN (` + in(len(keys)) + `) AND action IN (` + in(len(configActions)) + `))`
	args := []any{db.FormatTime(from), db.FormatTime(to)}
	args = append(args, anys(keys)...)
	args = append(args, anys(configActions)...)
	if host != "" {
		// The host is in the detail: filtered here, not after the limit cut other hosts' rows in.
		q += ` OR (action IN ('threshold.override', 'threshold.override_removed')
			AND CASE WHEN json_valid(detail) THEN json_extract(detail, '$.host') END = ?)`
		args = append(args, host)
	}
	q += `) ORDER BY id DESC LIMIT ?`
	rows, err := c.DB.Read().QueryContext(ctx, q, append(args, Most*2)...)
	if err != nil {
		return nil, fmt.Errorf("chartevents: audit: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Event
	for rows.Next() {
		var at, actor, action, detail string
		if err := rows.Scan(&at, &actor, &action, &detail); err != nil {
			return nil, fmt.Errorf("chartevents: audit: %w", err)
		}
		t, err := db.ParseTime(at)
		if err != nil {
			continue
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(detail), &d)
		if strings.HasPrefix(action, "threshold.") {
			if h, _ := d["host"].(string); h != host {
				continue
			}
		}
		out = append(out, Event{At: t, Kind: ConfigChange, Actor: actor, Detail: map[string]any{"action": action, "fields": d["fields"]}})
	}
	return out, rows.Err()
}
