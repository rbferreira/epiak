// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package investigate runs the AI's sessions on a host (spec 104): the deep diagnosis of User
// Story 2 and the repairs of User Stories 3 and 4. The thinker (a model) only proposes; every
// command passes Epiak's own classification (internal/hostcmd) before it runs, and the user, the
// host, the mode and the bounds come from the access and this package, never from the model.
package investigate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostcmd"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Bounds of a session (User Story 2, scenario 5). Each command's own bounds (60 s, 8 KiB) are
// hostaccess'.
const (
	MaxCommands = 15
	MaxDuration = 10 * time.Minute
)

// End reasons of a session.
const (
	EndFinding     = "finding" // the AI said what is wrong
	EndCommands    = "bound_commands"
	EndTime        = "bound_time"
	EndCap         = "bound_cap"    // the month's token cap
	EndModel       = "model_failed" // the model could not be asked or did not answer usably
	EndConnect     = "connect_failed"
	EndHostKey     = "host_key_changed"
	EndNotReady    = "not_ready"   // no access, the feature off, the host key not approved
	EndInterrupted = "interrupted" // Epiak stopped meanwhile
)

// Errors.
var (
	ErrNotFound = errors.New("investigate: not found")
	ErrRunning  = errors.New("investigate: a session is already running for this incident")
	ErrNoHost   = errors.New("investigate: the incident is not about a host")
	ErrClosed   = errors.New("investigate: the incident is closed")
	ErrNoAgent  = errors.New("investigate: no agent plugin is on")
)

// Shell is one connection to a host (hostaccess.Conn).
type Shell interface {
	Run(ctx context.Context, command string) (hostaccess.Output, error)
	Close() error
}

// Step is one command the AI asked for, run or refused.
type Step struct {
	ID       int64     `json:"id"`
	Phase    string    `json:"phase"` // diagnosis, repair
	Command  string    `json:"command"`
	Reason   string    `json:"reason" i18n:"external"`
	Class    string    `json:"class"`
	Rule     string    `json:"rule"`
	Ran      bool      `json:"ran"`
	Refusal  string    `json:"refusal,omitempty"` // the rule that refused it
	Exit     *int      `json:"exit,omitempty"`
	Output   string    `json:"output,omitempty" i18n:"external"` // left out for a viewer
	Cut      int       `json:"cut"`
	Duration int64     `json:"duration_ms"`
	At       time.Time `json:"at"`
}

// Service runs and keeps the sessions.
type Service struct {
	DB      *db.DB
	Clock   clock.Clock
	Log     *slog.Logger
	Audit   *audit.Log
	Access  *hostaccess.Store
	Thinker Thinker
	// Enabled says whether an agent plugin is on: without one there is no investigation (spec 109,
	// User Story 3). nil: always.
	Enabled func(ctx context.Context) bool
	// Dial opens the session's one connection; nil: hostaccess.Dial.
	Dial func(ctx context.Context, t hostaccess.Target) (Shell, error)
	// HostOf names the host of an object key (incident.Engine.HostOf).
	HostOf func(key string) (string, bool)
	// Context is the incident's context document, what the probable cause receives; nil: none.
	Context func(ctx context.Context, incidentID int64) (string, error)
	// CapReached says whether the month's token cap is reached; nil: never.
	CapReached func(ctx context.Context) bool
	// After a repair ran: Recheck re-runs the incident's checks at once (internal/verify), Watch
	// starts watching the fix (spec 090), Draft leaves a knowledge draft. Each may be nil.
	Recheck func(ctx context.Context, host string, by string)
	Watch   func(ctx context.Context, incidentID int64, by string)
	Draft   func(ctx context.Context, incidentID int64, title, body string, fields map[string]string)
	// Notify, when set, says one sentence about an automatic repair on the incident's
	// conversation (User Story 4, scenario 4): the host, the commands, and whether they ran.
	Notify func(ctx context.Context, incidentID int64, host string, commands []string, ok bool)

	wg sync.WaitGroup
}

func (s *Service) dial(ctx context.Context, t hostaccess.Target) (Shell, error) {
	if s.Dial != nil {
		return s.Dial(ctx, t)
	}
	return hostaccess.Dial(ctx, t)
}

// Wait waits for the sessions running in the background, for tests and a clean stop.
func (s *Service) Wait() { s.wg.Wait() }

// incident is what a session needs of its incident.
type incident struct {
	id          int64
	root        string
	state       string
	maintenance bool
	merged      bool
}

func (s *Service) incident(ctx context.Context, id int64) (incident, error) {
	var i incident
	var merged sql.NullInt64
	err := s.DB.Read().QueryRowContext(ctx, `SELECT id, root, state, maintenance, merged_into FROM incidents WHERE id = ?`, id).
		Scan(&i.id, &i.root, &i.state, &i.maintenance, &merged)
	if errors.Is(err, sql.ErrNoRows) {
		return incident{}, ErrNotFound
	}
	i.merged = merged.Valid
	return i, err
}

// Start opens a session for an open incident of a host with an access, and runs it in the
// background. by is the person who asked, or "auto".
func (s *Service) Start(ctx context.Context, incidentID int64, by string) (int64, error) {
	if s.Enabled != nil && !s.Enabled(ctx) {
		return 0, ErrNoAgent
	}
	inc, err := s.incident(ctx, incidentID)
	if err != nil {
		return 0, err
	}
	if inc.state == "resolved" || inc.merged {
		return 0, ErrClosed
	}
	host, ok := s.HostOf(inc.root)
	if !ok || host == "" {
		return 0, ErrNoHost
	}
	t, err := s.Access.For(ctx, host)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO investigations (incident_id, host, access_id, mode, trigger, state, started_at)
			VALUES (?, ?, ?, ?, ?, 'running', ?)`, incidentID, host, t.AccessID, t.Mode, by, db.FormatTime(s.Clock.Now()))
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return ErrRunning
			}
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return 0, err
	}
	s.audit(ctx, by, "investigation.started", incidentID, map[string]any{"session": id, "host": host, "mode": t.Mode})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(context.WithoutCancel(ctx), id, incidentID, by, t)
	}()
	return id, nil
}

// actorKind is "system" for what Epiak did by itself.
func (s *Service) audit(ctx context.Context, by, action string, incidentID int64, detail map[string]any) {
	s.auditTo(ctx, by, action, "incident:"+itoa(incidentID), detail)
}

// auditTo is audit on any object: a conversation's commands and proposals have no incident.
func (s *Service) auditTo(ctx context.Context, by, action, object string, detail map[string]any) {
	if s.Audit == nil {
		return
	}
	e := audit.Entry{ActorKind: audit.ActorUser, ActorName: by, Action: action, Object: object, Detail: detail}
	if by == "auto" || by == "" {
		e.ActorKind, e.ActorName = audit.ActorSystem, "epiak"
	}
	if err := s.Audit.Record(context.WithoutCancel(ctx), e); err != nil && s.Log != nil {
		s.Log.Error("audit record failed", "action", action, "err", err)
	}
}

// run is the session's loop: ask, classify, run what the policy accepts, and stop at a finding or
// a bound.
func (s *Service) run(ctx context.Context, id, incidentID int64, by string, t hostaccess.Target) {
	ctx, cancel := context.WithTimeout(ctx, MaxDuration)
	defer cancel()
	b := Brief{IncidentID: incidentID, Host: t.Host, Mode: t.Mode, Trigger: by}
	if s.Context != nil {
		if doc, err := s.Context(ctx, incidentID); err == nil {
			b.Context = doc
		} else if s.Log != nil {
			s.Log.Warn("the incident's context could not be built", "incident", incidentID, "err", err)
		}
	}
	shell, err := s.dial(ctx, t)
	if err != nil {
		reason := EndConnect
		var hk *hostaccess.HostKeyError
		if errors.As(err, &hk) {
			reason = EndHostKey
		}
		s.end(ctx, id, incidentID, by, "failed", reason, nil, Usage{})
		return
	}
	defer func() { _ = shell.Close() }()
	var steps []Step
	var usage Usage
	sudo := t.Mode != hostaccess.Diagnose
	seen := map[string]bool{}
	for {
		if ctx.Err() != nil {
			s.end(ctx, id, incidentID, by, "done", EndTime, s.lastFinding(ctx, b, steps, &usage), usage)
			return
		}
		if s.CapReached != nil && s.CapReached(ctx) {
			s.end(ctx, id, incidentID, by, "done", EndCap, nil, usage)
			return
		}
		if len(steps) >= MaxCommands {
			s.end(ctx, id, incidentID, by, "done", EndCommands, s.lastFinding(ctx, b, steps, &usage), usage)
			return
		}
		move, u, err := s.Thinker.Next(ctx, b, steps)
		usage = addUsage(usage, u)
		if err != nil {
			reason := EndModel
			if ctx.Err() != nil {
				reason = EndTime
			} else if s.CapReached != nil && s.CapReached(ctx) {
				reason = EndCap // the move itself took the month over the cap
			}
			s.end(ctx, id, incidentID, by, "failed", reason, nil, usage)
			return
		}
		if move.Finding != nil {
			s.end(ctx, id, incidentID, by, "done", EndFinding, s.checkEvidence(move.Finding, steps), usage)
			return
		}
		step := Step{Phase: "diagnosis", Command: move.Command, Reason: move.Reason, At: s.Clock.Now()}
		v := hostcmd.Classify(move.Command)
		step.Class, step.Rule = v.Class.String(), v.Rule
		ok, rule := hostcmd.ForDiagnosis(v, sudo)
		if ok && seen[move.Command] {
			ok, rule = false, "duplicate"
		}
		if !ok {
			step.Refusal = rule
			s.audit(ctx, by, "investigation.refused", incidentID, map[string]any{"session": id, "command": move.Command,
				"class": step.Class, "rule": rule})
		} else {
			s.runStep(ctx, shell, &step)
			seen[move.Command] = step.Ran
			s.audit(ctx, by, "investigation.command", incidentID, map[string]any{"session": id, "command": move.Command,
				"class": step.Class, "exit": step.Exit})
		}
		if err := s.saveStep(ctx, id, &step); err != nil && s.Log != nil {
			s.Log.Error("saving a step failed", "session", id, "err", err)
		}
		steps = append(steps, step)
	}
}

// runStep runs one command and keeps its output, redacted, as data.
func (s *Service) runStep(ctx context.Context, shell Shell, step *Step) {
	o, err := shell.Run(ctx, step.Command)
	step.Duration = o.Duration.Milliseconds()
	if err != nil { // it did not run: nothing leans on it, and it may be asked again
		step.Refusal = "not_run"
		step.Output = "Epiak could not run the command: " + err.Error()
		return
	}
	step.Ran = true
	text, _ := secrets.RedactOutput(o.Text)
	step.Output, step.Cut = text, o.Cut
	if !o.TimedOut && o.Exit >= 0 {
		e := o.Exit
		step.Exit = &e
	}
}

// lastFinding asks the thinker once more, with no command left to run, for what it learned. A
// bound of time leaves no time for it.
func (s *Service) lastFinding(ctx context.Context, b Brief, steps []Step, usage *Usage) *Finding {
	if ctx.Err() != nil || len(steps) == 0 {
		return nil
	}
	b.Last = true
	move, u, err := s.Thinker.Next(ctx, b, steps)
	*usage = addUsage(*usage, u)
	if err != nil || move.Finding == nil {
		return nil
	}
	return s.checkEvidence(move.Finding, steps)
}

// checkEvidence keeps only the steps that exist and ran: a finding cannot lean on a refused
// command or on a step the model invented.
func (s *Service) checkEvidence(f *Finding, steps []Step) *Finding {
	var kept []int
	seen := map[int]bool{}
	for _, n := range f.Evidence {
		if n >= 1 && n <= len(steps) && steps[n-1].Ran && !seen[n] {
			kept = append(kept, n)
			seen[n] = true
		}
	}
	f.Evidence = kept
	return f
}

func addUsage(a, b Usage) Usage {
	if b.Model != "" {
		a.Model = b.Model
	}
	a.TokensIn += b.TokensIn
	a.TokensOut += b.TokensOut
	return a
}

func (s *Service) saveStep(ctx context.Context, id int64, st *Step) error {
	return s.DB.Write(context.WithoutCancel(ctx), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO investigation_steps (investigation_id, phase, command, reason, class, rule, ran,
			refusal, exit_code, output, cut_bytes, duration_ms, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, st.Phase, st.Command, st.Reason, st.Class, st.Rule, st.Ran, nullable(st.Refusal), st.Exit, st.Output, st.Cut,
			st.Duration, db.FormatTime(st.At))
		if err != nil {
			return err
		}
		st.ID, err = res.LastInsertId()
		return err
	})
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// end closes a session with its finding, writes the timeline line, and proposes the repair when
// the mode allows one.
func (s *Service) end(ctx context.Context, id, incidentID int64, by, state, reason string, f *Finding, u Usage) {
	ctx = context.WithoutCancel(ctx)
	var finding any
	if f != nil {
		b, _ := json.Marshal(f)
		finding = string(b)
	}
	now := s.Clock.Now()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE investigations SET state = ?, end_reason = ?, finding = ?, model = ?, tokens_in = ?,
			tokens_out = ?, ended_at = ? WHERE id = ?`, state, reason, finding, u.Model, u.TokensIn, u.TokensOut, db.FormatTime(now), id); err != nil {
			return err
		}
		detail := map[string]any{"session": id, "end": reason}
		if f != nil {
			detail["problem"] = clip(f.Problem, 300)
		}
		return timeline(ctx, tx, incidentID, now, "ai_investigated", by, detail)
	})
	if err != nil && s.Log != nil {
		s.Log.Error("ending a session failed", "session", id, "err", err)
	}
	s.audit(ctx, by, "investigation.ended", incidentID, map[string]any{"session": id, "end": reason, "state": state})
	if f != nil && len(f.Repair) > 0 {
		s.propose(ctx, id, incidentID, by, f)
	}
}

// timeline writes one line on an incident's timeline.
func timeline(ctx context.Context, tx *sql.Tx, incidentID int64, at time.Time, kind, actor string, detail map[string]any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id, at, kind, actor, detail) VALUES (?, ?, ?, ?, ?)`,
		incidentID, db.FormatTime(at), kind, actor, string(b))
	return err
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Interrupted closes the sessions Epiak's restart left running: their goroutine is gone.
func (s *Service) Interrupted(ctx context.Context) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE investigations SET state = 'failed', end_reason = ?, ended_at = ? WHERE state = 'running'`,
			EndInterrupted, db.FormatTime(s.Clock.Now()))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'failed' WHERE state = 'running'`)
		return err
	})
}
