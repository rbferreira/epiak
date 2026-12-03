// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostaccess"
	"github.com/rbferreira/epiak/internal/hostcmd"
)

// What a conversation needs of the hosts (spec 109). Every command still passes the same
// classification (internal/hostcmd) as a session's: nothing here decides what may run.

// recoveredAfter is how long after a repair ran an incident still open is said not to have
// recovered.
const recoveredAfter = 10 * time.Minute

// HostMode is a host an agent may look into and what its access allows.
type HostMode struct {
	Name string
	Mode string // the effective mode: hostaccess.Diagnose, RepairAsk or RepairAuto
}

// Hosts lists the hosts whose access is ready: the feature on, a host key approved and a Test that
// passed, the same conditions as hostaccess.Store.For.
func (s *Service) Hosts(ctx context.Context) []HostMode {
	st, err := s.Access.Settings(ctx)
	if err != nil || !st.Enabled {
		return nil
	}
	list, err := s.Access.List(ctx)
	if err != nil {
		return nil
	}
	var out []HostMode
	for _, a := range list {
		for _, h := range a.Hosts {
			if h.HostKey != "" && h.TestedAt != nil {
				out = append(out, HostMode{Name: h.Name, Mode: h.EffectiveMode})
			}
		}
	}
	return out
}

// RunOne runs one reading command on a host with an access, outside any incident's session: the
// same dial, the same classification (hostcmd.ForDiagnosis), the same limits and redaction as a
// session's step, and an audit entry on object. A command that does not only read is refused: the
// step's Refusal names the rule and nothing ran. An error means the host could not be reached (no
// access, a key not approved, a connection that failed); then nothing ran either.
func (s *Service) RunOne(ctx context.Context, host, command, reason, by, object string) (Step, error) {
	t, err := s.Access.For(ctx, host)
	if err != nil {
		return Step{}, err
	}
	step := Step{Phase: "diagnosis", Command: command, Reason: reason, At: s.Clock.Now()}
	v := hostcmd.Classify(command)
	step.Class, step.Rule = v.Class.String(), v.Rule
	ok, rule := hostcmd.ForDiagnosis(v, t.Mode != hostaccess.Diagnose)
	if !ok {
		step.Refusal = rule
		s.auditTo(ctx, by, "agent.command", object, map[string]any{"host": host, "command": command, "class": step.Class, "rule": rule, "ran": false})
		return step, nil
	}
	shell, err := s.dial(ctx, t)
	if err != nil {
		return step, err
	}
	defer func() { _ = shell.Close() }()
	s.runStep(ctx, shell, &step)
	s.auditTo(ctx, by, "agent.command", object, map[string]any{"host": host, "command": command, "class": step.Class, "exit": step.Exit, "ran": step.Ran})
	return step, nil
}

// ConversationProposal is a repair an agent proposed in a conversation.
type ConversationProposal struct {
	ConversationID int64
	Incident       int64 // the incident the conversation is about; 0 when none
	By             string
	Host           string
	Problem        string
	Expect, Risk   string
	Commands       []ProposedAction
}

// ProposalInfo is a conversation's proposal as it stands.
type ProposalInfo struct {
	ID        int64
	Host      string
	Problem   string
	Commands  []ProposalCommand
	Expect    string
	Risk      string
	State     string // waiting, running, ran, failed, declined, expired, refused
	Refusal   string
	Outcome   []Outcome
	Recovered *bool // nil until Epiak knows
}

// Outcome is what one command of an approved proposal did.
type Outcome struct {
	Command string `json:"command"`
	Exit    int    `json:"exit"` // -1 when it did not end by itself or did not run
	Output  string `json:"output,omitempty" i18n:"external"`
	Ran     bool   `json:"ran"`
	Refusal string `json:"refusal,omitempty"`
}

func outcomeOf(st *Step) Outcome {
	o := Outcome{Command: st.Command, Exit: -1, Output: st.Output, Ran: st.Ran, Refusal: st.Refusal}
	if st.Exit != nil {
		o.Exit = *st.Exit
	}
	return o
}

// ProposeForConversation keeps a repair of a conversation. Every command is classified again by
// Epiak, whole, by the rules of a session's repair; one that never runs refuses the proposal. A
// conversation's proposal always waits for the person: it is never automatic, whatever the
// access's mode.
func (s *Service) ProposeForConversation(ctx context.Context, in ConversationProposal) (ProposalInfo, error) {
	t, err := s.Access.For(ctx, in.Host)
	if err != nil {
		return ProposalInfo{}, err
	}
	cmds, refusal, _ := classifyRepair(in.Commands)
	if refusal == "" && t.Mode == hostaccess.Diagnose {
		refusal = hostcmd.RuleNoSudo
	}
	state := "waiting"
	if refusal != "" {
		state = "refused"
	}
	var incident any
	if in.Incident != 0 {
		if inc, err := s.incident(ctx, in.Incident); err == nil && inc.state != "resolved" && !inc.merged {
			incident = in.Incident
		}
	}
	now := s.Clock.Now()
	raw, _ := json.Marshal(cmds)
	var pid int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO repair_proposals (conversation_id, incident_id, host, commands, expect, risk, problem,
			state, refusal, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.ConversationID, incident, in.Host, string(raw),
			in.Expect, in.Risk, in.Problem, state, nullable(refusal), db.FormatTime(now), db.FormatTime(now.Add(ProposalLife)))
		if err != nil {
			return err
		}
		pid, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return ProposalInfo{}, err
	}
	s.auditTo(ctx, in.By, "agent.proposal.made", "conversation:"+itoa(in.ConversationID), map[string]any{"proposal": pid, "host": in.Host,
		"commands": commandsOf(cmds), "state": state, "rule": refusal})
	return s.ConversationProposal(ctx, in.ConversationID, pid)
}

// ConversationProposal reads a proposal of a conversation; another conversation's is not found.
func (s *Service) ConversationProposal(ctx context.Context, conversationID, pid int64) (ProposalInfo, error) {
	var p ProposalInfo
	var raw, created, expires string
	var refusal, outcome, decidedAt sql.NullString
	var incident sql.NullInt64
	err := s.DB.Read().QueryRowContext(ctx, `SELECT host, problem, commands, expect, risk, state, refusal, outcome, incident_id, decided_at,
		created_at, expires_at FROM repair_proposals WHERE id = ? AND conversation_id = ?`, pid, conversationID).Scan(&p.Host, &p.Problem, &raw,
		&p.Expect, &p.Risk, &p.State, &refusal, &outcome, &incident, &decidedAt, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ProposalInfo{}, ErrNoProposal
	}
	if err != nil {
		return ProposalInfo{}, err
	}
	p.ID, p.Refusal = pid, refusal.String
	if err := json.Unmarshal([]byte(raw), &p.Commands); err != nil {
		return ProposalInfo{}, err
	}
	if outcome.Valid {
		_ = json.Unmarshal([]byte(outcome.String), &p.Outcome)
	}
	exp, _ := db.ParseTime(expires)
	if p.State == "waiting" && s.Clock.Now().After(exp) {
		p.State = "expired"
	}
	if p.State == "ran" && incident.Valid && decidedAt.Valid {
		p.Recovered = s.recovered(ctx, incident.Int64, decidedAt.String)
	}
	return p, nil
}

// recovered says whether the incident a repair was about stopped after it ran: yes once it is
// resolved, no when it is still open a while after, and nil until then.
func (s *Service) recovered(ctx context.Context, incidentID int64, decidedAt string) *bool {
	var state string
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT state FROM incidents WHERE id = ?`, incidentID).Scan(&state); err != nil {
		return nil
	}
	yes, no := true, false
	if state == "resolved" {
		return &yes
	}
	if at, err := db.ParseTime(decidedAt); err == nil && s.Clock.Now().Sub(at) >= recoveredAfter {
		return &no
	}
	return nil
}

// DecideForConversation approves or rejects a waiting proposal of the conversation. The caller has
// already checked that by owns the conversation and may approve (an operator or an administrator).
// On approval it returns the function that carries the repair out and waits for it: the caller
// runs it where it can wait, the commands passing the classification again as a session's do.
func (s *Service) DecideForConversation(ctx context.Context, conversationID, pid int64, by string, approve bool) (func(), error) {
	p, err := s.conversationProposal(ctx, conversationID, pid)
	if err != nil {
		return nil, err
	}
	object := "conversation:" + itoa(conversationID)
	if !approve {
		err := s.DB.Write(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'declined', decided_by = ?, decided_at = ? WHERE id = ? AND state = 'waiting'`,
				by, db.FormatTime(s.Clock.Now()), pid)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNoProposal
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.auditTo(ctx, by, "agent.proposal.rejected", object, map[string]any{"proposal": pid})
		return nil, nil
	}
	if p.state != "waiting" {
		return nil, ErrNoProposal
	}
	if s.Clock.Now().After(p.expires) {
		_ = s.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `UPDATE repair_proposals SET state = 'expired' WHERE id = ? AND state = 'waiting'`, pid)
			return err
		})
		return nil, ErrExpired
	}
	t, err := s.Access.For(ctx, p.host)
	if err != nil {
		return nil, err
	}
	if t.Mode == hostaccess.Diagnose {
		return nil, ErrModeChanged
	}
	if err := s.decide(ctx, pid, by, false); err != nil {
		return nil, err
	}
	s.auditTo(ctx, by, "agent.proposal.approved", object, map[string]any{"proposal": pid, "commands": commandsOf(p.cmds)})
	return func() {
		s.repair(context.WithoutCancel(ctx), pid, 0, p.incidentID, p.host, p.cmds, by, false)
	}, nil
}
