// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// row is one counted incident: merged incidents are never loaded, as they count inside the
// incident they joined (FR-013).
type row struct {
	id                                  int64
	root, name, severity, state, reason string
	maintenance, notified               bool
	opened                              time.Time
	acked, resolved                     *time.Time
	resolution                          string
	changes, impacts                    int
}

func (r row) open() bool { return r.state != "resolved" }

// delivery is one message sent to a channel about an incident.
type delivery struct {
	root string
	sent time.Time
}

// loadRows returns the incidents that matter to [from, to): opened in it, resolved in it, or open
// now, plus those opened up to 24 hours after it, which decide whether a fix held.
func loadRows(ctx context.Context, d *db.DB, from, to time.Time) ([]row, error) {
	f, t, after := db.FormatTime(from), db.FormatTime(to), db.FormatTime(to.Add(refireWindow))
	rows, err := d.Read().QueryContext(ctx, `SELECT id, root, root_name, severity, state, reason, maintenance, notified,
		acknowledged_at, opened_at, resolved_at, IFNULL(resolution, ''), changes,
		(SELECT COUNT(*) FROM incident_impacts i WHERE i.incident_id = incidents.id)
		FROM incidents
		WHERE IFNULL(resolution, '') != 'merged'
		AND ((opened_at >= ? AND opened_at < ?) OR (resolved_at >= ? AND resolved_at < ?) OR state != 'resolved')
		ORDER BY opened_at, id`, f, after, f, t)
	if err != nil {
		return nil, fmt.Errorf("insights: incidents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []row
	for rows.Next() {
		var r row
		var acked, resolved sql.NullString
		var opened string
		if err := rows.Scan(&r.id, &r.root, &r.name, &r.severity, &r.state, &r.reason, &r.maintenance, &r.notified,
			&acked, &opened, &resolved, &r.resolution, &r.changes, &r.impacts); err != nil {
			return nil, err
		}
		if r.opened, err = db.ParseTime(opened); err != nil {
			return nil, err
		}
		r.acked, r.resolved = parseNull(acked), parseNull(resolved)
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadDeliveries returns the messages sent about incidents in [from, to); tests are left out.
func loadDeliveries(ctx context.Context, d *db.DB, from, to time.Time) ([]delivery, error) {
	rows, err := d.Read().QueryContext(ctx, `SELECT i.root, d.sent_at FROM deliveries d
		JOIN incidents i ON i.id = d.incident_id
		WHERE d.state = 'sent' AND d.event != 'test' AND d.sent_at >= ? AND d.sent_at < ?`,
		db.FormatTime(from), db.FormatTime(to))
	if err != nil {
		return nil, fmt.Errorf("insights: deliveries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []delivery
	for rows.Next() {
		var dl delivery
		var sent string
		if err := rows.Scan(&dl.root, &sent); err != nil {
			return nil, err
		}
		if dl.sent, err = db.ParseTime(sent); err != nil {
			return nil, err
		}
		out = append(out, dl)
	}
	return out, rows.Err()
}

// oldest is the opening of the oldest incident kept, or nil with no incident at all.
func oldest(ctx context.Context, d *db.DB) (*time.Time, error) {
	var v sql.NullString
	if err := d.Read().QueryRowContext(ctx, `SELECT MIN(opened_at) FROM incidents`).Scan(&v); err != nil {
		return nil, fmt.Errorf("insights: oldest: %w", err)
	}
	return parseNull(v), nil
}

func parseNull(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t, err := db.ParseTime(v.String)
	if err != nil {
		return nil
	}
	return &t
}
