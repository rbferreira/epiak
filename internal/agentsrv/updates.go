// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
)

// Binaries tells the checksum of the agent binary the server serves: agentdist.
type Binaries interface {
	Checksum(arch string) (string, error)
}

// Update errors.
var (
	ErrUpToDate      = errors.New("agentsrv: the agent already runs the server's version")
	ErrNoBinary      = errors.New("agentsrv: no agent binary for the host's architecture")
	ErrUpdateRunning = errors.New("agentsrv: an update of this agent is in progress")
)

// Update states (data-model.md).
const (
	UpdatePending = "pending"
	UpdateDone    = "done"
	UpdateFailed  = "failed"
)

// Waves (FR-019, research R14).
const (
	waveWait = 5 * time.Minute // how long the first wave has to come back with the new version
	firstMax = 10
)

// AgentUpdate is one host's update (contracts/rest-api.yaml).
type AgentUpdate struct {
	ID          int64      `json:"id"`
	Host        string     `json:"host"`
	FromVersion string     `json:"from_version"`
	ToVersion   string     `json:"to_version"`
	Wave        int        `json:"wave"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	// Error is a coded reason ("@update_no_binary|arm64", see i18n.Coded) that the API words in the
	// reader's language; an agent older than the codes sends plain text, shown as it is.
	Error     string `json:"error" i18n:"coded"`
	ErrorCode string `json:"error_code,omitempty"` // the code of Error, set by the API
}

// UpdateHost updates one host's agent to the server's version now (manual, wave 0).
func (s *Service) UpdateHost(ctx context.Context, host string) (AgentUpdate, error) {
	ag, err := s.Get(ctx, host)
	if err != nil {
		return AgentUpdate{}, err
	}
	if ag.Version == s.cfg.Version {
		return AgentUpdate{}, ErrUpToDate
	}
	if ag.Update != nil && *ag.Update != "" && !isFailure(*ag.Update) {
		return AgentUpdate{}, ErrUpdateRunning
	}
	if !s.Connected(host) {
		return AgentUpdate{}, ErrOffline
	}
	if _, err := s.checksum(ag.Arch); err != nil {
		return AgentUpdate{}, err
	}
	id, err := s.insertUpdate(ctx, host, ag.Version, 0, 0, true)
	if err != nil {
		return AgentUpdate{}, err
	}
	s.startUpdate(ctx, id, host, ag.Arch)
	return s.getUpdate(ctx, id)
}

// UpdateBehind updates every agent older than the server in two waves: about a tenth of them
// first (at least 1, at most 10), the rest once all of the first are back on the new version and
// none failed (FR-019). Agents not connected now are left for a later request.
func (s *Service) UpdateBehind(ctx context.Context) ([]AgentUpdate, error) {
	as, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	waiting, err := s.hostsWithPendingUpdate(ctx)
	if err != nil {
		return nil, err
	}
	var behind []Agent
	for _, a := range as {
		// A host already planned, waiting for its wave, is not planned again.
		if a.Behind && a.Connected && !waiting[a.Host] && (a.Update == nil || isFailure(*a.Update)) {
			behind = append(behind, a)
		}
	}
	return s.plan(ctx, behind, len(as))
}

func (s *Service) plan(ctx context.Context, behind []Agent, total int) ([]AgentUpdate, error) {
	out := []AgentUpdate{}
	if len(behind) == 0 {
		return out, nil
	}
	sort.Slice(behind, func(i, j int) bool { return behind[i].Host < behind[j].Host })
	ready := 0 // hosts whose architecture has a binary
	for _, a := range behind {
		if _, err := s.checksum(a.Arch); err == nil {
			ready++
		}
	}
	if ready == 0 {
		return nil, ErrNoBinary
	}
	first := min(max((total+9)/10, 1), firstMax, ready)
	plan := s.cfg.Clock.Now().UnixMilli()
	i := 0
	for _, a := range behind {
		if _, err := s.checksum(a.Arch); err != nil {
			// Not planned: reported as failed with the reason, so the other hosts go on.
			id, err := s.insertUpdate(ctx, a.Host, a.Version, 0, 0, false)
			if err != nil {
				return nil, err
			}
			s.failUpdate(ctx, id, a.Host, i18n.Coded("update_no_binary", a.Arch))
			u, err := s.getUpdate(ctx, id)
			if err != nil {
				return nil, err
			}
			out = append(out, u)
			continue
		}
		wave := 1
		if i >= first {
			wave = 2
		}
		i++
		id, err := s.insertUpdate(ctx, a.Host, a.Version, wave, plan, wave == 1)
		if err != nil {
			return nil, err
		}
		if wave == 1 {
			s.startUpdate(ctx, id, a.Host, a.Arch)
		}
		u, err := s.getUpdate(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

func isFailure(state string) bool { return len(state) >= 6 && state[:6] == "failed" }

func (s *Service) checksum(arch string) (string, error) {
	if s.cfg.Binaries == nil {
		return "", ErrNoBinary
	}
	sum, err := s.cfg.Binaries.Checksum(arch)
	if err != nil {
		return "", ErrNoBinary
	}
	return sum, nil
}

func (s *Service) insertUpdate(ctx context.Context, host, from string, wave int, plan int64, started bool) (int64, error) {
	var id int64
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		var start, planID any
		if started {
			start = db.FormatTime(s.cfg.Clock.Now())
		}
		if plan != 0 {
			planID = plan
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO agent_updates (host, from_version, to_version, wave, plan, state, started_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, host, from, s.cfg.Version, wave, planID, UpdatePending, start)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("agentsrv: update: %w", err)
	}
	return id, nil
}

// startUpdate sends the request; an agent that cannot be reached fails the update at once, and so
// does an architecture without a binary.
func (s *Service) startUpdate(ctx context.Context, id int64, host, arch string) {
	sum, err := s.checksum(arch)
	if err != nil {
		s.failUpdate(ctx, id, host, i18n.Coded("update_no_binary", arch))
		return
	}
	s.setUpdateState(ctx, host, UpdatePending)
	if err := s.Send(host, agentproto.Request{Type: agentproto.TypeUpdate, UpdateID: id, Version: s.cfg.Version, SHA256: sum}); err != nil {
		s.failUpdate(ctx, id, host, i18n.Coded("update_not_connected"))
	}
}

func (s *Service) setUpdateState(ctx context.Context, host, state string) {
	var v any = state
	if state == "" {
		v = nil
	}
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET update_state = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`, v, host)
		return err
	})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "saving an agent's update state failed", "host", host, "err", err)
	}
}

func (s *Service) failUpdate(ctx context.Context, id int64, host, reason string) {
	changed := false
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE agent_updates SET state = ?, error = ?, finished_at = ? WHERE id = ? AND state = ?`,
			UpdateFailed, reason, db.FormatTime(s.cfg.Clock.Now()), id, UpdatePending)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return nil
	})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "saving a failed update failed", "host", host, "err", err)
	}
	if err == nil && !changed {
		return // the update had already settled: its state stands
	}
	s.setUpdateState(ctx, host, "failed: "+reason)
	s.cfg.Log.WarnContext(ctx, "agent update failed", "host", host, "update", id, "reason", reason)
}

// recordUpdate takes the agent's report on an update of its own host.
func (s *Service) recordUpdate(ctx context.Context, host string, r *agentproto.UpdateResult) {
	if r == nil {
		return
	}
	var owner string
	err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT host FROM agent_updates WHERE id = ? AND state = ?`, r.UpdateID, UpdatePending).Scan(&owner)
	if err != nil || owner != host {
		return // not this host's, or already settled
	}
	switch r.State {
	case agentproto.UpdateFailed:
		s.failUpdate(ctx, r.UpdateID, host, r.Error)
	case agentproto.UpdateDownloading, agentproto.UpdateTrial:
		s.setUpdateState(ctx, host, r.State)
	}
}

// connectedAs settles a pending update when the agent comes back on the version it was updating
// to: that is the update's success.
func (s *Service) connectedAs(ctx context.Context, host, version string) {
	var n int64
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE agent_updates SET state = ?, finished_at = ? WHERE host = ? AND state = ?
			AND started_at IS NOT NULL AND to_version = ?`, UpdateDone, db.FormatTime(s.cfg.Clock.Now()), host, UpdatePending, version)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "saving a finished update failed", "host", host, "err", err)
		return
	}
	if n > 0 {
		s.setUpdateState(ctx, host, "")
		s.cfg.Log.InfoContext(ctx, "agent updated", "host", host, "version", version)
	}
}

// advanceWaves runs every minute: a first wave not back within waveWait fails; a second wave goes
// once its first wave is all done, or is stopped when any of it failed. With automatic updates
// on, connected agents behind the server get a plan of their own, once per server version.
func (s *Service) advanceWaves(ctx context.Context) {
	now := s.cfg.Clock.Now()
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT id, host FROM agent_updates WHERE state = ? AND started_at IS NOT NULL
		AND started_at < ?`, UpdatePending, db.FormatTime(now.Add(-waveWait)))
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "checking agent updates failed", "err", err)
		return
	}
	type late struct {
		id   int64
		host string
	}
	var lates []late
	for rows.Next() {
		var l late
		if rows.Scan(&l.id, &l.host) == nil {
			lates = append(lates, l)
		}
	}
	_ = rows.Close()
	for _, l := range lates {
		s.failUpdate(ctx, l.id, l.host, i18n.Coded("update_late", "5"))
	}

	plans, err := s.waitingPlans(ctx)
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "checking agent update waves failed", "err", err)
		return
	}
	for _, p := range plans {
		var pending, failed int
		err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT IFNULL(SUM(state = 'pending'), 0), IFNULL(SUM(state = 'failed'), 0)
			FROM agent_updates WHERE plan = ? AND wave = 1`, p).Scan(&pending, &failed)
		if err != nil || pending > 0 {
			continue
		}
		s.releaseWave(ctx, p, failed > 0)
	}

	if s.cfg.AutoUpdate != nil && s.cfg.AutoUpdate(ctx) {
		s.autoPlan(ctx)
	}
}

func (s *Service) waitingPlans(ctx context.Context) ([]int64, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT DISTINCT plan FROM agent_updates WHERE wave = 2 AND state = ?
		AND started_at IS NULL`, UpdatePending)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var p int64
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// releaseWave sends a plan's second wave, or stops it when the first one had a failure.
func (s *Service) releaseWave(ctx context.Context, plan int64, stop bool) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT u.id, u.host, a.arch, u.to_version FROM agent_updates u
		JOIN hosts h ON h.name = u.host JOIN agents a ON a.host_id = h.id
		WHERE u.plan = ? AND u.wave = 2 AND u.state = ? AND u.started_at IS NULL`, plan, UpdatePending)
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "releasing an update wave failed", "err", err)
		return
	}
	type item struct {
		id             int64
		host, arch, to string
	}
	var items []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.host, &it.arch, &it.to) == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()
	now := db.FormatTime(s.cfg.Clock.Now())
	for _, it := range items {
		// A plan of the server's previous version would send this version's binary under a row that
		// waits for the old one, and a good update would end as late (#705).
		if stop || it.to != s.cfg.Version {
			reason := i18n.Coded("update_not_started")
			if !stop {
				reason = i18n.Coded("update_superseded", s.cfg.Version)
			}
			_ = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `UPDATE agent_updates SET state = ?, error = ?, finished_at = ? WHERE id = ?`,
					UpdateFailed, reason, now, it.id)
				return err
			})
			continue
		}
		_ = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE agent_updates SET started_at = ? WHERE id = ?`, now, it.id)
			return err
		})
		s.startUpdate(ctx, it.id, it.host, it.arch)
	}
}

// autoPlan updates, in waves, the connected agents behind the server that were never tried on
// this version: an agent that failed once waits for a person.
func (s *Service) autoPlan(ctx context.Context) {
	as, err := s.List(ctx)
	if err != nil {
		return
	}
	tried, err := s.hostsUpdatedTo(ctx, s.cfg.Version)
	if err != nil {
		return
	}
	waiting, err := s.hostsWithPendingUpdate(ctx)
	if err != nil {
		return
	}
	var behind []Agent
	for _, a := range as {
		if a.Behind && a.Connected && !tried[a.Host] && !waiting[a.Host] {
			behind = append(behind, a)
		}
	}
	if len(behind) == 0 {
		return
	}
	if _, err := s.plan(ctx, behind, len(as)); err != nil {
		s.cfg.Log.ErrorContext(ctx, "planning automatic agent updates failed", "err", err)
	}
}

// hostsWithPendingUpdate is the hosts that have an update planned and not yet settled.
func (s *Service) hostsWithPendingUpdate(ctx context.Context) (map[string]bool, error) {
	return s.hostSet(ctx, `SELECT DISTINCT host FROM agent_updates WHERE state = ?`, UpdatePending)
}

// hostsUpdatedTo is the hosts that were ever tried on a version.
func (s *Service) hostsUpdatedTo(ctx context.Context, version string) (map[string]bool, error) {
	return s.hostSet(ctx, `SELECT DISTINCT host FROM agent_updates WHERE to_version = ?`, version)
}

func (s *Service) hostSet(ctx context.Context, query string, arg any) (map[string]bool, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: updates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = true
	}
	return out, rows.Err()
}

const updateColumns = `id, host, from_version, to_version, wave, state, started_at, finished_at, error`

func scanUpdate(row interface{ Scan(...any) error }) (AgentUpdate, error) {
	var u AgentUpdate
	var started, finished sql.NullString
	if err := row.Scan(&u.ID, &u.Host, &u.FromVersion, &u.ToVersion, &u.Wave, &u.State, &started, &finished, &u.Error); err != nil {
		return u, err
	}
	for _, p := range []struct {
		in  sql.NullString
		out **time.Time
	}{{started, &u.StartedAt}, {finished, &u.FinishedAt}} {
		if p.in.Valid {
			t, err := db.ParseTime(p.in.String)
			if err != nil {
				return u, err
			}
			*p.out = &t
		}
	}
	return u, nil
}

func (s *Service) getUpdate(ctx context.Context, id int64) (AgentUpdate, error) {
	return scanUpdate(s.cfg.DB.Read().QueryRowContext(ctx, `SELECT `+updateColumns+` FROM agent_updates WHERE id = ?`, id))
}

// Updates returns the latest updates, newest first, of one host or all.
func (s *Service) Updates(ctx context.Context, host string, limit int) ([]AgentUpdate, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT `+updateColumns+` FROM agent_updates WHERE ? = '' OR host = ?
		ORDER BY id DESC LIMIT ?`, host, host, limit)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: updates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []AgentUpdate{}
	for rows.Next() {
		u, err := scanUpdate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
