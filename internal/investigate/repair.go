// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostcmd"
)

// Bounds of repairs (User Story 3, scenario 2; User Story 4, scenario 3).
const (
	ProposalLife      = time.Hour
	AutoPerIncident   = 1
	AutoPerHostPerDay = 3
)

// Errors of a proposal.
var (
	ErrNoProposal  = errors.New("investigate: no proposal waits for a person")
	ErrExpired     = errors.New("investigate: the proposal expired")
	ErrModeChanged = errors.New("investigate: the access no longer allows repairs on this host")
)

// ProposalCommand is one command of a proposal with Epiak's own classification.
type ProposalCommand struct {
	Command string `json:"command"`
	What    string `json:"what"`
	Class   string `json:"class"`
	Rule    string `json:"rule"`
	Alone   bool   `json:"alone,omitempty"`
}

// propose keeps the finding's repair as a proposal: every command classified again by Epiak; one
// that never runs refuses the whole proposal, and a reboot must be its only command. On a host
// whose access repairs by itself, a proposal of safe repairs runs at once, inside the bounds.
func (s *Service) propose(ctx context.Context, sessionID, incidentID int64, by string, f *Finding) {
	var host, mode string
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT host, mode FROM investigations WHERE id = ?`, sessionID).Scan(&host, &mode); err != nil {
		return
	}
	if mode == hostaccess.Diagnose {
		return
	}
	cmds, refusal, automatic := classifyRepair(f.Repair)
	state := "waiting"
	if refusal != "" {
		state = "refused"
	}
	now := s.Clock.Now()
	raw, _ := json.Marshal(cmds)
	var pid int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO repair_proposals (investigation_id, incident_id, host, commands, expect, risk, state,
			refusal, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sessionID, incidentID, host, string(raw), f.Expect, f.Risk,
			state, nullable(refusal), db.FormatTime(now), db.FormatTime(now.Add(ProposalLife)))
		if err != nil {
			return err
		}
		pid, err = res.LastInsertId()
		return err
	})
	if err != nil {
		if s.Log != nil {
			s.Log.Error("keeping a proposal failed", "session", sessionID, "err", err)
		}
		return
	}
	s.audit(ctx, by, "repair.proposed", incidentID, map[string]any{"session": sessionID, "commands": commandsOf(cmds),
		"state": state, "rule": refusal})
	if state != "waiting" || mode != hostaccess.RepairAuto || !automatic || !s.autoAllowed(ctx, incidentID, host) {
		return
	}
	if err := s.decide(ctx, pid, "auto", true); err != nil {
		return
	}
	s.repair(ctx, pid, sessionID, incidentID, host, cmds, "auto", true)
}

// classifyRepair classifies the commands of a repair: the rule that refuses it, if any, and
// whether every command may run without a person.
func classifyRepair(repair []ProposedAction) ([]ProposalCommand, string, bool) {
	var cmds []ProposalCommand
	refusal, automatic := "", true
	downloads, executes := false, false
	for _, r := range repair {
		v := hostcmd.Classify(r.Command)
		downloads, executes = downloads || v.Downloads, executes || v.Executes
		cmds = append(cmds, ProposalCommand{Command: r.Command, What: r.What, Class: v.Class.String(), Rule: v.Rule, Alone: v.Alone})
		if ok, rule := hostcmd.ForRepair(v); !ok && refusal == "" {
			refusal = rule
		}
		if v.Alone && len(repair) > 1 && refusal == "" {
			refusal = hostcmd.RulePower
		}
		if ok, _ := hostcmd.ForAutomatic(v); !ok {
			automatic = false
		}
	}
	// A download in one command and what executes it in another are the same as both in one.
	if downloads && executes && refusal == "" {
		refusal = hostcmd.RuleDownloadExecute
	}
	return cmds, refusal, automatic
}

func commandsOf(cmds []ProposalCommand) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.Command
	}
	return out
}

// autoAllowed: one automatic attempt per incident, three per host per day.
func (s *Service) autoAllowed(ctx context.Context, incidentID int64, host string) bool {
	var perIncident, perHost int
	since := db.FormatTime(s.Clock.Now().Add(-24 * time.Hour))
	err := s.DB.Read().QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM repair_proposals WHERE automatic = 1 AND incident_id = ?),
		(SELECT COUNT(*) FROM repair_proposals WHERE automatic = 1 AND host = ? AND decided_at >= ?)`, incidentID, host, since).
		Scan(&perIncident, &perHost)
	return err == nil && perIncident < AutoPerIncident && perHost < AutoPerHostPerDay
}

// decide moves a waiting proposal to running, by a person or by Epiak.
func (s *Service) decide(ctx context.Context, pid int64, by string, automatic bool) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if automatic {
			// The bounds are counted in the transaction that takes one of them: two incidents of one
			// host that finish together cannot both see room for the last.
			var perIncident, perHost int
			since := db.FormatTime(s.Clock.Now().Add(-24 * time.Hour))
			if err := tx.QueryRowContext(ctx, `SELECT
				(SELECT COUNT(*) FROM repair_proposals a WHERE a.automatic = 1 AND a.incident_id = p.incident_id),
				(SELECT COUNT(*) FROM repair_proposals a WHERE a.automatic = 1 AND a.host = p.host AND a.decided_at >= ?)
				FROM repair_proposals p WHERE p.id = ?`, since, pid).Scan(&perIncident, &perHost); err != nil {
				return err
			}
			if perIncident >= AutoPerIncident || perHost >= AutoPerHostPerDay {
				return ErrNoProposal
			}
		}
		now := db.FormatTime(s.Clock.Now())
		res, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'running', decided_by = ?, decided_at = ?, automatic = ?
			WHERE id = ? AND state = 'waiting' AND expires_at > ?`, by, now, automatic, pid, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoProposal
		}
		return nil
	})
}

type proposalRow struct {
	id, sessionID, incidentID int64
	conversationID            int64
	host, state               string
	cmds                      []ProposalCommand
	expires                   time.Time
}

func (s *Service) proposal(ctx context.Context, sessionID int64) (proposalRow, error) {
	var p proposalRow
	var raw, expires string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT id, investigation_id, incident_id, host, state, commands, expires_at
		FROM repair_proposals WHERE investigation_id = ?`, sessionID).Scan(&p.id, &p.sessionID, &p.incidentID, &p.host, &p.state, &raw, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return proposalRow{}, ErrNoProposal
	}
	if err != nil {
		return proposalRow{}, err
	}
	p.expires, _ = db.ParseTime(expires)
	if err := json.Unmarshal([]byte(raw), &p.cmds); err != nil {
		return proposalRow{}, err
	}
	return p, nil
}

// conversationProposal reads a proposal of a conversation; one of another conversation, or of a
// session, is not found.
func (s *Service) conversationProposal(ctx context.Context, conversationID, pid int64) (proposalRow, error) {
	var p proposalRow
	var raw, expires string
	var incident sql.NullInt64
	err := s.DB.Read().QueryRowContext(ctx, `SELECT id, incident_id, host, state, commands, expires_at FROM repair_proposals
		WHERE id = ? AND conversation_id = ?`, pid, conversationID).Scan(&p.id, &incident, &p.host, &p.state, &raw, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return proposalRow{}, ErrNoProposal
	}
	if err != nil {
		return proposalRow{}, err
	}
	p.conversationID, p.incidentID = conversationID, incident.Int64
	p.expires, _ = db.ParseTime(expires)
	if err := json.Unmarshal([]byte(raw), &p.cmds); err != nil {
		return proposalRow{}, err
	}
	return p, nil
}

// Approve runs a waiting proposal a person approved, in the background.
func (s *Service) Approve(ctx context.Context, sessionID int64, by string) error {
	p, err := s.proposal(ctx, sessionID)
	if err != nil {
		return err
	}
	if p.state != "waiting" {
		return ErrNoProposal
	}
	if s.Clock.Now().After(p.expires) {
		_ = s.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'expired' WHERE id = ? AND state = 'waiting'`, p.id)
			return err
		})
		return ErrExpired
	}
	t, err := s.Access.For(ctx, p.host)
	if err != nil {
		return err
	}
	if t.Mode == hostaccess.Diagnose {
		return ErrModeChanged
	}
	if err := s.decide(ctx, p.id, by, false); err != nil {
		return err
	}
	s.audit(ctx, by, "repair.approved", p.incidentID, map[string]any{"session": sessionID, "commands": commandsOf(p.cmds)})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.repair(context.WithoutCancel(ctx), p.id, sessionID, p.incidentID, p.host, p.cmds, by, false)
	}()
	return nil
}

// Decline closes a waiting proposal with an optional reason.
func (s *Service) Decline(ctx context.Context, sessionID int64, reason, by string) error {
	p, err := s.proposal(ctx, sessionID)
	if err != nil {
		return err
	}
	reason = clip(strings.TrimSpace(reason), 500)
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'declined', decided_by = ?, decided_at = ?, decline_reason = ?
			WHERE id = ? AND state = 'waiting'`, by, db.FormatTime(s.Clock.Now()), nullable(reason), p.id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoProposal
		}
		return timeline(ctx, tx, p.incidentID, s.Clock.Now(), "repair_declined", by, map[string]any{"session": sessionID, "reason": reason})
	})
	if err != nil {
		return err
	}
	s.audit(ctx, by, "repair.declined", p.incidentID, map[string]any{"session": sessionID, "reason": reason})
	return nil
}

// repair runs the commands of a decided proposal in order over one connection, stopping at the
// first that fails. Each command is classified again now: what runs is what Epiak accepts at
// this moment, whatever was decided an hour ago.
//
// A conversation's proposal has no session (sessionID 0): what its commands did is kept on the
// proposal, and incidentID is the incident it was about, or 0.
func (s *Service) repair(ctx context.Context, pid, sessionID, incidentID int64, host string, cmds []ProposalCommand, by string, automatic bool) {
	ctx, cancel := context.WithTimeout(ctx, MaxDuration)
	defer cancel()
	object := "incident:" + itoa(incidentID)
	if sessionID == 0 {
		object = "proposal:" + itoa(pid)
	}
	var outcome []Outcome
	ok, ran, stop := true, []string{}, ""
	t, err := s.Access.For(ctx, host)
	switch {
	case err != nil:
		ok, stop = false, "not_ready"
	case t.Mode == hostaccess.Diagnose || automatic && t.Mode != hostaccess.RepairAuto:
		ok, stop = false, "mode_changed"
	}
	if ok { // the whole proposal again, as it is read now
		repairs := make([]ProposedAction, len(cmds))
		for i, c := range cmds {
			repairs[i] = ProposedAction{Command: c.Command, What: c.What}
		}
		if _, refusal, _ := classifyRepair(repairs); refusal != "" {
			ok, stop = false, refusal
		}
	}
	var shell Shell
	if ok {
		if shell, err = s.dial(ctx, t); err != nil {
			ok, stop = false, "connect_failed"
		} else {
			defer func() { _ = shell.Close() }()
		}
	}
	for _, c := range cmds {
		if !ok {
			break
		}
		v := hostcmd.Classify(c.Command)
		allowed, rule := hostcmd.ForRepair(v)
		if allowed && automatic {
			allowed, rule = hostcmd.ForAutomatic(v)
		}
		if allowed && v.Alone && len(cmds) > 1 {
			allowed, rule = false, hostcmd.RulePower
		}
		step := Step{Phase: "repair", Command: c.Command, Reason: c.What, Class: v.Class.String(), Rule: v.Rule, At: s.Clock.Now()}
		if !allowed {
			step.Refusal, ok, stop = rule, false, rule
		} else {
			s.runStep(ctx, shell, &step)
			ran = append(ran, c.Command)
			if step.Exit == nil || *step.Exit != 0 {
				ok, stop = false, "command_failed"
			}
		}
		if sessionID != 0 {
			_ = s.saveStep(ctx, sessionID, &step)
		} else {
			outcome = append(outcome, outcomeOf(&step))
		}
		s.auditTo(ctx, by, "repair.command", object, map[string]any{"session": sessionID, "command": c.Command, "class": step.Class,
			"exit": step.Exit, "rule": step.Refusal, "automatic": automatic})
	}
	state := "ran"
	if !ok {
		state = "failed"
	}
	ctx = context.WithoutCancel(ctx)
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		var kept any
		if sessionID == 0 {
			b, _ := json.Marshal(outcome)
			kept = string(b)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = ?, outcome = ? WHERE id = ?`, state, kept, pid); err != nil {
			return err
		}
		if incidentID == 0 {
			return nil
		}
		return timeline(ctx, tx, incidentID, s.Clock.Now(), "repair_ran", by, map[string]any{"session": sessionID, "commands": ran,
			"ok": ok, "automatic": automatic, "stopped": stop, "host": host})
	})
	if err != nil && s.Log != nil {
		s.Log.Error("recording a repair failed", "session", sessionID, "err", err)
	}
	s.auditTo(ctx, by, "repair.ended", object, map[string]any{"session": sessionID, "ok": ok, "stopped": stop, "automatic": automatic})
	if !ok {
		if automatic && s.Notify != nil {
			s.Notify(ctx, incidentID, host, ran, false)
		}
		return
	}
	if s.Recheck != nil {
		s.Recheck(ctx, host, by)
	}
	if s.Watch != nil && incidentID != 0 {
		s.Watch(ctx, incidentID, by)
	}
	if s.Draft != nil && incidentID != 0 {
		fields := map[string]string{"fix": strings.Join(commandsOf(cmds), "\n")}
		f := s.repairFinding(ctx, sessionID, pid)
		if f != nil {
			fields["symptom"], fields["cause"] = f.Problem, f.Fix
		}
		s.Draft(ctx, incidentID, draftTitle(f, host), draftBody(f, cmds, by, automatic), fields)
	}
	if automatic && s.Notify != nil {
		s.Notify(ctx, incidentID, host, ran, true)
	}
}

// repairFinding is what a repair was for: the finding of its session or, for a repair proposed in a
// conversation, which has no session, the problem its proposal states.
func (s *Service) repairFinding(ctx context.Context, sessionID, pid int64) *Finding {
	if f := s.finding(ctx, sessionID); f != nil {
		return f
	}
	var problem string
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT problem FROM repair_proposals WHERE id = ?`, pid).Scan(&problem); err != nil || problem == "" {
		return nil
	}
	return &Finding{Problem: problem}
}

func draftTitle(f *Finding, host string) string {
	if f != nil {
		return clip(host+": "+firstSentence(f.Problem), 120)
	}
	return host
}

// draftBody is the knowledge draft of a repair: the finding and the commands, for a person to
// confirm (User Story 3, scenario 4).
func draftBody(f *Finding, cmds []ProposalCommand, by string, automatic bool) string {
	var w strings.Builder
	if f != nil {
		fmt.Fprintf(&w, "%s\n\n", f.Problem)
		if f.Fix != "" {
			fmt.Fprintf(&w, "%s\n\n", f.Fix)
		}
	}
	who := by
	if automatic {
		who = "Epiak, by itself"
	}
	fmt.Fprintf(&w, "Repair run over SSH (approved by %s):\n\n", who)
	for _, c := range cmds {
		fmt.Fprintf(&w, "    %s\n", c.Command)
		if c.What != "" {
			fmt.Fprintf(&w, "      %s\n", c.What)
		}
	}
	return w.String()
}

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i+1]
	}
	return s
}

func (s *Service) finding(ctx context.Context, sessionID int64) *Finding {
	var raw sql.NullString
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT finding FROM investigations WHERE id = ?`, sessionID).Scan(&raw); err != nil || !raw.Valid {
		return nil
	}
	var f Finding
	if json.Unmarshal([]byte(raw.String), &f) != nil {
		return nil
	}
	return &f
}
