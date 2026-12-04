// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/db"
)

// ErrUnknownAction means the host's agent declares no action of that name.
var ErrUnknownAction = errors.New("agentsrv: unknown action")

// ErrNoRun means there is no action run of that id.
var ErrNoRun = errors.New("agentsrv: no such action run")

// ErrBadDiagnostic means the name or the parameter of a diagnostic is not one the catalog allows.
var ErrBadDiagnostic = errors.New("agentsrv: bad diagnostic")

// ErrDiagnosticsUnsupported means the host's agent does not list that diagnostic: it predates them.
var ErrDiagnosticsUnsupported = errors.New("agentsrv: the agent cannot run that diagnostic")

// ErrNoIncident means there is no incident of the id a diagnostic was asked for.
var ErrNoIncident = errors.New("agentsrv: no such incident")

// Action states of a run on the server: the agent's, plus sent and agent_offline.
const (
	RunSent         = "sent"
	RunAgentOffline = "agent_offline"
)

// staleRun is how long a run may stay sent or running before it is closed as agent_offline: the
// longest action timeout and a margin for the agent to answer.
const staleRun = time.Hour + 10*time.Minute

// Action is one the host's agent declared (contracts/rest-api.yaml).
type Action struct {
	Name     string `json:"name"`
	TimeoutS int64  `json:"timeout_s"`
	File     string `json:"file"`
}

// Run is one request to run an action.
type Run struct {
	ID          int64      `json:"id"`
	Host        string     `json:"host"`
	Action      string     `json:"action"`
	RequestedBy string     `json:"requested_by"`
	RequestedAt time.Time  `json:"requested_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	State       string     `json:"state"`
	ExitCode    *int       `json:"exit_code"`
	Output      string     `json:"output" i18n:"external"`
	// IncidentID is the incident a diagnostic was asked from (spec 045); absent for an action.
	IncidentID *int64 `json:"incident_id,omitempty"`
}

// syncActions replaces the host's declared actions with those of the files it loaded. The
// command stays on the host; the server keeps only names (research R13).
func (s *Service) syncActions(ctx context.Context, tx *sql.Tx, host string, files []agentproto.File) error {
	id, err := hostID(ctx, tx, host)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_actions WHERE host_id = ?`, id); err != nil {
		return err
	}
	for _, f := range files {
		if f.State != agentproto.FileLoaded {
			continue
		}
		for _, a := range f.Actions {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_actions (host_id, name, timeout_s, file) VALUES (?, ?, ?, ?)`,
				id, a.Name, min(max(a.TimeoutS, 1), 3600), f.Path); err != nil {
				return err
			}
		}
	}
	return nil
}

// Actions lists the actions the host's agent declared, by name.
func (s *Service) Actions(ctx context.Context, host string) ([]Action, error) {
	id, err := hostID(ctx, s.cfg.DB.Read(), host)
	if err != nil {
		return nil, err
	}
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT name, timeout_s, file FROM agent_actions WHERE host_id = ? ORDER BY name`, id)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: actions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Action{}
	for rows.Next() {
		var a Action
		if err := rows.Scan(&a.Name, &a.TimeoutS, &a.File); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RunAction asks the host's agent to run an action by its name (FR-014). Only the name and the
// run's id travel; an unknown name is refused here. A host whose agent is not connected gets a
// run in state agent_offline. The caller records the request in the audit log, with who asked.
func (s *Service) RunAction(ctx context.Context, host, action, by string) (Run, error) {
	id, err := hostID(ctx, s.cfg.DB.Read(), host)
	if err != nil {
		return Run{}, err
	}
	var n int
	if err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_actions WHERE host_id = ? AND name = ?`, id, action).Scan(&n); err != nil {
		return Run{}, fmt.Errorf("agentsrv: run action: %w", err)
	}
	if n == 0 {
		return Run{}, ErrUnknownAction
	}
	now := s.cfg.Clock.Now()
	var runID int64
	err = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO action_runs (host, action, requested_by, requested_at, state)
			VALUES (?, ?, ?, ?, ?)`, host, action, by, db.FormatTime(now), RunSent)
		if err != nil {
			return err
		}
		runID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Run{}, fmt.Errorf("agentsrv: run action: %w", err)
	}
	if err := s.Send(host, agentproto.Request{Type: agentproto.TypeRunAction, RunID: runID, Action: action}); err != nil {
		if _, err := s.finishRun(ctx, host, agentproto.ActionResult{RunID: runID, State: RunAgentOffline}); err != nil {
			return Run{}, err
		}
	}
	return s.GetRun(ctx, runID)
}

// finishRun records what the agent said about a run of its own host. A run of another host is
// not touched, so one agent cannot write another's results. changed says whether a run was
// updated: a result for a run that has ended, or that is another host's, changes nothing.
func (s *Service) finishRun(ctx context.Context, host string, r agentproto.ActionResult) (changed bool, err error) {
	switch r.State {
	case agentproto.ActionRunning, agentproto.ActionDone, agentproto.ActionTimedOut, agentproto.ActionRefused, RunAgentOffline:
	default:
		return false, nil
	}
	var finished any
	if r.State != agentproto.ActionRunning {
		finished = db.FormatTime(s.cfg.Clock.Now())
	}
	var exit any
	if r.ExitCode != nil {
		exit = *r.ExitCode
	}
	output := clip(r.Output, 4<<10)
	err = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE action_runs SET state = ?, finished_at = ?, exit_code = ?, output = ?
			WHERE id = ? AND host = ? AND state IN ('sent', 'running')`, r.State, finished, exit, output, r.RunID, host)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if changed = n > 0; !changed {
			return nil
		}
		if r.State == agentproto.ActionRunning {
			return nil
		}
		return s.diagnosticEnded(ctx, tx, r.RunID, r.State, r.ExitCode, output)
	})
	return changed && err == nil, err
}

// diagnosticEnded writes the timeline entry of a diagnostic that was asked from an incident, once,
// as the run ends: what was run, how it ended and what it printed (spec 045, FR-006).
func (s *Service) diagnosticEnded(ctx context.Context, tx *sql.Tx, runID int64, state string, exit *int, output string) error {
	var incident sql.NullInt64
	var action, by string
	err := tx.QueryRowContext(ctx, `SELECT incident_id, action, requested_by FROM action_runs WHERE id = ?`, runID).Scan(&incident, &action, &by)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !incident.Valid) {
		return nil // an action, not a diagnostic from an incident
	}
	if err != nil {
		return err
	}
	name, param, _ := strings.Cut(strings.TrimPrefix(action, agentproto.DiagnosePrefix), ":")
	detail := map[string]any{"action": name, "state": state, "run_id": runID}
	if param != "" {
		detail["param"] = param
	}
	if exit != nil {
		detail["exit_code"] = *exit
	}
	if output != "" {
		detail["output"] = output
	}
	d, _ := json.Marshal(detail)
	_, err = tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, 'diagnostic', ?, ?)`,
		incident.Int64, db.FormatTime(s.cfg.Clock.Now()), by, string(d))
	return err
}

// recordActions takes the agent's reports on runs.
func (s *Service) recordActions(ctx context.Context, host string, results []agentproto.ActionResult) {
	for _, r := range results {
		changed, err := s.finishRun(ctx, host, r)
		if err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving an action result failed", "host", host, "run", r.RunID, "err", err)
			continue
		}
		if !changed {
			continue // not this host's run, or one that had already ended: nothing happened
		}
		if (r.State == agentproto.ActionDone || r.State == agentproto.ActionTimedOut) && s.cfg.AfterAction != nil {
			if run, err := s.GetRun(ctx, r.RunID); err == nil && run.Host == host && !strings.HasPrefix(run.Action, agentproto.DiagnosePrefix) {
				go s.cfg.AfterAction(context.WithoutCancel(ctx), host, run)
			}
		}
		switch r.State {
		case agentproto.ActionRefused:
			s.audit(ctx, "action.refused", host, map[string]any{"run_id": r.RunID, "reason": "unknown_on_host"})
		case agentproto.ActionDone, agentproto.ActionTimedOut:
			detail := map[string]any{"run_id": r.RunID, "state": r.State}
			if r.ExitCode != nil {
				detail["exit_code"] = *r.ExitCode
			}
			s.audit(ctx, "action.finished", host, detail)
		}
	}
}

// closeStaleRuns ends runs whose agent never answered.
func (s *Service) closeStaleRuns(ctx context.Context) {
	now := s.cfg.Clock.Now()
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE action_runs SET state = ?, finished_at = ? WHERE state IN ('sent', 'running') AND requested_at < ?`,
			RunAgentOffline, db.FormatTime(now), db.FormatTime(now.Add(-staleRun)))
		return err
	})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "closing unanswered action runs failed", "err", err)
	}
}

const runColumns = `id, host, action, requested_by, requested_at, finished_at, state, exit_code, output, incident_id`

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var requested string
	var finished sql.NullString
	var exit, incident sql.NullInt64
	if err := row.Scan(&r.ID, &r.Host, &r.Action, &r.RequestedBy, &requested, &finished, &r.State, &exit, &r.Output, &incident); err != nil {
		return r, err
	}
	if incident.Valid {
		r.IncidentID = &incident.Int64
	}
	var err error
	if r.RequestedAt, err = db.ParseTime(requested); err != nil {
		return r, err
	}
	if finished.Valid {
		t, err := db.ParseTime(finished.String)
		if err != nil {
			return r, err
		}
		r.FinishedAt = &t
	}
	if exit.Valid {
		code := int(exit.Int64)
		r.ExitCode = &code
	}
	return r, nil
}

// GetRun returns one run.
func (s *Service) GetRun(ctx context.Context, id int64) (Run, error) {
	r, err := scanRun(s.cfg.DB.Read().QueryRowContext(ctx, `SELECT `+runColumns+` FROM action_runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNoRun
	}
	return r, err
}

// Runs returns the latest runs, newest first, of one host or all.
func (s *Service) Runs(ctx context.Context, host string, limit int) ([]Run, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT `+runColumns+` FROM action_runs WHERE ? = '' OR host = ?
		ORDER BY id DESC LIMIT ?`, host, host, limit)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// audit records what host's agent did.
func (s *Service) audit(ctx context.Context, action, host string, detail map[string]any) {
	if s.cfg.Audit == nil {
		return
	}
	if err := s.cfg.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "agent:" + host, Action: action,
		Object: "host:" + host, Detail: detail}); err != nil {
		s.cfg.Log.ErrorContext(ctx, "audit record failed", "action", action, "err", err)
	}
}

// RunDiagnostic asks the host's agent for one of its shipped, read-only diagnostics (spec 045). The
// name and the parameter are checked against the catalog here, so nothing else is ever sent; an
// agent that does not list the diagnostic is refused, so no run waits for an answer that cannot
// come. incident, when not zero, is the incident whose timeline gets the output. A host whose agent
// is not connected gets a run in state agent_offline, as an action does. The caller records the
// request in the audit log, with who asked.
func (s *Service) RunDiagnostic(ctx context.Context, host, name, param, by string, incident int64) (Run, error) {
	if !agentproto.ValidDiagnostic(name, param) {
		return Run{}, ErrBadDiagnostic
	}
	if _, err := hostID(ctx, s.cfg.DB.Read(), host); err != nil {
		return Run{}, err
	}
	if incident != 0 {
		var n int
		if err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM incidents WHERE id = ?`, incident).Scan(&n); err != nil {
			return Run{}, fmt.Errorf("agentsrv: run diagnostic: %w", err)
		}
		if n == 0 {
			return Run{}, ErrNoIncident
		}
	}
	s.mu.Lock()
	connected := s.streams[host] != nil
	var can []string
	if l := s.contact[host]; l != nil {
		can = l.diagnostics
	}
	s.mu.Unlock()
	if connected && !slices.Contains(can, name) {
		return Run{}, ErrDiagnosticsUnsupported
	}
	action := agentproto.DiagnosePrefix + name
	if param != "" {
		action += ":" + param
	}
	var inc any
	if incident != 0 {
		inc = incident
	}
	var runID int64
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO action_runs (host, action, requested_by, requested_at, state, incident_id)
			VALUES (?, ?, ?, ?, ?, ?)`, host, action, by, db.FormatTime(s.cfg.Clock.Now()), RunSent, inc)
		if err != nil {
			return err
		}
		runID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Run{}, fmt.Errorf("agentsrv: run diagnostic: %w", err)
	}
	req := agentproto.Request{Type: agentproto.TypeDiagnose, RunID: runID, Diagnostic: name, Param: param}
	if !connected || s.Send(host, req) != nil {
		if _, err := s.finishRun(ctx, host, agentproto.ActionResult{RunID: runID, State: RunAgentOffline}); err != nil {
			return Run{}, err
		}
	}
	return s.GetRun(ctx, runID)
}
