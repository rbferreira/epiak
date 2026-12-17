// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package incident

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// ErrNotFound is returned for an unknown incident.
var ErrNotFound = errors.New("incident: not found")

// Filter selects incidents for List.
type Filter struct {
	State  string // open (open and unstable), resolved, or all
	Object string // root or impacted object key
	// Host is a host's name: the incidents of the host itself and of everything on it. On are the
	// keys of what is on it now; what is gone is known by the host its key or its coded name names.
	Host  string
	On    []string
	Since time.Time
	Until time.Time // incidents that opened before it; zero for no bound
	Limit int
	// ByResolved orders by when the incident ended, newest first, instead of by when it opened:
	// the last incident to end is not always among the last to open.
	ByResolved bool
}

// Event is one line of an incident's timeline.
type Event struct {
	// ID is the event's row: its fact id in the context document is "event:<ID>" (spec 090).
	ID     int64          `json:"id"`
	At     time.Time      `json:"at"`
	Kind   string         `json:"kind"`
	Actor  string         `json:"actor"`
	Detail map[string]any `json:"detail" i18n:"data"`
}

// Detail is an incident with every object it listed and its timeline.
type Detail struct {
	Snapshot
	Impacted []Impact `json:"impacted"`
	Timeline []Event  `json:"timeline"`
}

const listColumns = `id, root, root_name, severity, state, reason, maintenance, IFNULL(acknowledged_by, ''),
	acknowledged_at, opened_at, resolved_at, resolution, merged_into, changes,
	(SELECT COUNT(*) FROM incident_impacts i WHERE i.incident_id = incidents.id AND i.recovered_at IS NULL),
	IFNULL((SELECT e.detail FROM incident_events e WHERE e.incident_id = incidents.id AND e.kind = 'resolved'
		ORDER BY e.id DESC LIMIT 1), '')`

func scanSnapshot(row interface{ Scan(...any) error }) (Snapshot, error) {
	var s Snapshot
	var ackBy string
	var ackAt, resolved, resolution sql.NullString
	var merged sql.NullInt64
	var opened, end string
	if err := row.Scan(&s.ID, &s.Root, &s.RootName, &s.Severity, &s.State, &s.Reason, &s.Maintenance, &ackBy, &ackAt,
		&opened, &resolved, &resolution, &merged, &s.Changes, &s.ImpactedCount, &end); err != nil {
		return s, err
	}
	if end != "" { // how it ended, for the closing sentence (spec 099)
		var d struct {
			By          string `json:"by"`
			Back        string `json:"back"`
			RecoveryS   int64  `json:"recovery_s"`
			RemovedHost string `json:"removed_host"`
		}
		if json.Unmarshal([]byte(end), &d) == nil {
			s.EndBy, s.EndBack, s.EndRecoveryS, s.EndRemovedHost = d.By, d.Back, d.RecoveryS, d.RemovedHost
		}
	}
	s.OpenedAt, _ = db.ParseTime(opened)
	if ackBy != "" {
		s.AcknowledgedBy = &ackBy
	}
	if ackAt.Valid {
		t, _ := db.ParseTime(ackAt.String)
		s.AcknowledgedAt = &t
	}
	if resolved.Valid {
		t, _ := db.ParseTime(resolved.String)
		s.ResolvedAt = &t
	}
	if resolution.Valid {
		s.Resolution = &resolution.String
	}
	if merged.Valid {
		s.MergedInto = &merged.Int64
	}
	return s, nil
}

// List returns incidents, newest first.
func List(ctx context.Context, d *db.DB, f Filter) ([]Snapshot, error) {
	if f.Limit <= 0 {
		f.Limit = 100
		if f.State == "" || f.State == "open" { // what is open now is never cut short
			f.Limit = 1000
		}
	}
	f.Limit = min(f.Limit, 1000)
	q := `SELECT ` + listColumns + ` FROM incidents WHERE 1 = 1`
	var args []any
	switch f.State {
	case "", "open":
		q += ` AND state != 'resolved'`
	case "resolved":
		q += ` AND state = 'resolved'`
	}
	if f.Object != "" {
		q += ` AND (root = ? OR id IN (SELECT incident_id FROM incident_impacts WHERE object = ?))`
		args = append(args, f.Object, f.Object)
	}
	if f.Host != "" {
		key, container, on := "host:"+f.Host, "container:"+f.Host+"/", f.On
		if on == nil {
			on = []string{}
		}
		keys, err := json.Marshal(on)
		if err != nil {
			return nil, fmt.Errorf("incident: list: %w", err)
		}
		// "@linux_oom|web1|db" names its host between the first two bars.
		q += ` AND (root = ? OR id IN (SELECT incident_id FROM incident_impacts WHERE object = ?)
			OR root IN (SELECT value FROM json_each(?)) OR substr(root, 1, length(?)) = ?
			OR (substr(root_name, 1, 1) = '@' AND instr(root_name, '|') > 0
				AND substr(root_name || '|', instr(root_name, '|'), length(?) + 2) = '|' || ? || '|'))`
		args = append(args, key, key, string(keys), container, container, f.Host, f.Host)
	}
	if !f.Since.IsZero() { // still open, or resolved after since
		q += ` AND (resolved_at IS NULL OR resolved_at >= ?)`
		args = append(args, db.FormatTime(f.Since))
	}
	if !f.Until.IsZero() {
		q += ` AND opened_at < ?`
		args = append(args, db.FormatTime(f.Until))
	}
	if f.ByResolved {
		q += ` ORDER BY resolved_at DESC, id DESC LIMIT ?`
	} else {
		q += ` ORDER BY id DESC LIMIT ?`
	}
	args = append(args, f.Limit)
	rows, err := d.Read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("incident: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Snapshot{}
	for rows.Next() {
		s, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Get returns one incident with its impacted objects and timeline.
func Get(ctx context.Context, d *db.DB, id int64) (Detail, error) {
	s, err := scanSnapshot(d.Read().QueryRowContext(ctx, `SELECT `+listColumns+` FROM incidents WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, ErrNotFound
	}
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Snapshot: s, Impacted: []Impact{}, Timeline: []Event{}}
	rows, err := d.Read().QueryContext(ctx, `SELECT object, name, since, recovered_at FROM incident_impacts
		WHERE incident_id = ? ORDER BY since, name`, id)
	if err != nil {
		return Detail{}, err
	}
	for rows.Next() {
		var imp Impact
		var since string
		var rec sql.NullString
		if err := rows.Scan(&imp.Object, &imp.Name, &since, &rec); err != nil {
			_ = rows.Close()
			return Detail{}, err
		}
		imp.Since, _ = db.ParseTime(since)
		if rec.Valid {
			t, _ := db.ParseTime(rec.String)
			imp.RecoveredAt = &t
		}
		out.Impacted = append(out.Impacted, imp)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	rows, err = d.Read().QueryContext(ctx, `SELECT id, at, kind, actor, detail FROM incident_events WHERE incident_id = ? ORDER BY id`, id)
	if err != nil {
		return Detail{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e Event
		var at, detail string
		if err := rows.Scan(&e.ID, &at, &e.Kind, &e.Actor, &detail); err != nil {
			return Detail{}, err
		}
		e.At, _ = db.ParseTime(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out.Timeline = append(out.Timeline, e)
	}
	return out, rows.Err()
}
