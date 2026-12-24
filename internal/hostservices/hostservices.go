// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostservices keeps what a host's agent says of its services, and the services a person
// left out of monitoring (spec 118). The limits unit_failed and task_failed of the linux package do
// not watch a service left out (internal/thresholds, Evaluator.Unwatched).
package hostservices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Errors for the API layer and the agent's intake.
var (
	ErrNoHost  = errors.New("hostservices: no such host")
	ErrBadUnit = errors.New("hostservices: not a unit's name")
	ErrTooMany = errors.New("hostservices: a report lists more services than an agent sends")
)

// Store keeps the tables of spec 118.
type Store struct {
	DB    *db.DB
	Clock clock.Clock
}

// ValidUnit says whether u can be a unit's name as Epiak keeps it (FR-005): 1 to 255 letters,
// digits and ":-_.\@". A host says what its units are called, so anything else (a sentence, markup,
// a line break) is not a name and is not stored (the lesson of issue #828).
func ValidUnit(u string) bool {
	if u == "" || len(u) > 255 {
		return false
	}
	for _, r := range u {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == ':' || r == '-' || r == '_' || r == '.' || r == '\\' || r == '@':
		default:
			return false
		}
	}
	return true
}

// cleanState keeps a state as systemd words it, lowercase letters and hyphens, at most 32; anything
// else is not kept, and the service's state is unknown.
func cleanState(s string) string {
	if len(s) > 32 {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '-' {
			return ""
		}
	}
	return s
}

// Save replaces a host's last report with r, cleaned (FR-005): a service whose name is not a unit's
// is dropped, a state that is not one is emptied. A report of a version this server does not know
// is ignored; one that lists more than agentproto.MaxServices is refused with ErrTooMany.
func (s *Store) Save(ctx context.Context, host string, r *agentproto.ServiceReport) error {
	if r == nil || r.Version != agentproto.ServiceReportVersion {
		return nil
	}
	if len(r.Services) > agentproto.MaxServices {
		return ErrTooMany
	}
	clean := agentproto.ServiceReport{Version: r.Version, At: r.At, Omitted: max(r.Omitted, 0), Services: []agentproto.Service{}}
	seen := map[string]bool{}
	for _, sv := range r.Services {
		if !ValidUnit(sv.Unit) || seen[sv.Unit] {
			continue
		}
		seen[sv.Unit] = true
		clean.Services = append(clean.Services, agentproto.Service{Unit: sv.Unit, State: cleanState(sv.State), Scheduled: sv.Scheduled})
	}
	body, err := json.Marshal(clean)
	if err != nil {
		return err
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO host_services (host_id, report, received_at) VALUES (?, ?, ?)
			ON CONFLICT (host_id) DO UPDATE SET report = excluded.report, received_at = excluded.received_at`,
			id, string(body), db.FormatTime(s.Clock.Now()))
		return err
	})
}

func hostID(ctx context.Context, tx *sql.Tx, host string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, host).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoHost
	}
	return id, err
}

// Service is one service of a host's list.
type Service struct {
	Unit      string `json:"unit"`
	State     string `json:"state"` // as the init system says it; "" when unknown or not in the report
	Scheduled bool   `json:"scheduled"`
	// Reported: in the last report. A service left out that the report no longer has stays listed,
	// so the choice can be undone (FR-012).
	Reported    bool       `json:"reported"`
	Watched     bool       `json:"watched"`
	UnwatchedBy string     `json:"unwatched_by,omitempty"`
	UnwatchedAt *time.Time `json:"unwatched_at,omitempty"`
}

// View is a host's services.
type View struct {
	// HasReport is false until the agent has sent a list: an agent from before spec 118 never does.
	HasReport  bool       `json:"has_report"`
	ReceivedAt *time.Time `json:"received_at,omitempty"`
	Omitted    int        `json:"omitted"` // services the agent left out of the report
	Services   []Service  `json:"services"`
}

// List is a host's services: those of its last report in its order (the failed first, then by
// name), then those left out that the report does not have, by name.
func (s *Store) List(ctx context.Context, host string) (View, error) {
	v := View{Services: []Service{}}
	var id int64
	var report, recv sql.NullString
	err := s.DB.Read().QueryRowContext(ctx, `SELECT h.id, s.report, s.received_at FROM hosts h
		LEFT JOIN host_services s ON s.host_id = h.id WHERE h.name = ?`, host).Scan(&id, &report, &recv)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNoHost
	}
	if err != nil {
		return v, err
	}
	off, err := s.unwatchedOf(ctx, id)
	if err != nil {
		return v, err
	}
	if report.Valid {
		var r agentproto.ServiceReport
		if err := json.Unmarshal([]byte(report.String), &r); err != nil {
			return v, err
		}
		t, err := db.ParseTime(recv.String)
		if err != nil {
			return v, err
		}
		v.HasReport, v.ReceivedAt, v.Omitted = true, &t, r.Omitted
		for _, sv := range r.Services {
			row := Service{Unit: sv.Unit, State: sv.State, Scheduled: sv.Scheduled, Reported: true, Watched: true}
			if o, ok := off[sv.Unit]; ok {
				row.Watched, row.UnwatchedBy, row.UnwatchedAt = false, o.UnwatchedBy, o.UnwatchedAt
				delete(off, sv.Unit)
			}
			v.Services = append(v.Services, row)
		}
	}
	rest := make([]Service, 0, len(off))
	for _, o := range off {
		rest = append(rest, o)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Unit < rest[j].Unit })
	v.Services = append(v.Services, rest...)
	return v, nil
}

func (s *Store) unwatchedOf(ctx context.Context, id int64) (map[string]Service, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT unit, unwatched_by, unwatched_at FROM host_unwatched_services WHERE host_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]Service{}
	for rows.Next() {
		var unit, by, at string
		if err := rows.Scan(&unit, &by, &at); err != nil {
			return nil, err
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return nil, err
		}
		out[unit] = Service{Unit: unit, UnwatchedBy: by, UnwatchedAt: &t}
	}
	return out, rows.Err()
}

// SetWatched leaves a service of a host out of monitoring, or brings it back, and returns whether
// anything changed (FR-006). The service need not be in the host's report: an agent from before
// spec 118 sends none, and the incident's page still offers the choice (FR-010).
func (s *Store) SetWatched(ctx context.Context, host, unit, by string, watched bool) (bool, error) {
	if !ValidUnit(unit) {
		return false, ErrBadUnit
	}
	var changed bool
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		var res sql.Result
		if watched {
			res, err = tx.ExecContext(ctx, `DELETE FROM host_unwatched_services WHERE host_id = ? AND unit = ?`, id, unit)
		} else {
			res, err = tx.ExecContext(ctx, `INSERT INTO host_unwatched_services (host_id, unit, unwatched_by, unwatched_at) VALUES (?, ?, ?, ?)
				ON CONFLICT (host_id, unit) DO NOTHING`, id, unit, by, db.FormatTime(s.Clock.Now()))
		}
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return nil
	})
	return changed, err
}

// Unwatched is, by host, the services left out of monitoring.
func (s *Store) Unwatched(ctx context.Context) (map[string]map[string]bool, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name, u.unit FROM host_unwatched_services u JOIN hosts h ON h.id = u.host_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var host, unit string
		if err := rows.Scan(&host, &unit); err != nil {
			return nil, err
		}
		if out[host] == nil {
			out[host] = map[string]bool{}
		}
		out[host][unit] = true
	}
	return out, rows.Err()
}
