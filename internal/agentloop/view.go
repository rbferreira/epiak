// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/chat"
)

// EntryView is one entry as the API shows it: what the screen reads of the stored body, with a
// proposal's state read live.
type EntryView struct {
	Seq       int             `json:"seq"`
	At        time.Time       `json:"at"`
	Role      string          `json:"role"`
	Body      json.RawMessage `json:"body"`
	TokensIn  int             `json:"tokens_in,omitempty"`
	TokensOut int             `json:"tokens_out,omitempty"`
}

// View is a conversation with its entries and what its running step is doing.
type View struct {
	Conversation chat.Conversation `json:"conversation"`
	Entries      []EntryView       `json:"entries"`
	Doing        *Doing            `json:"doing"`
}

// View reads one of the person's conversations. Another person's is not found.
func (s *Service) View(ctx context.Context, p Person, id int64) (View, error) {
	c, entries, err := s.Store.Get(ctx, p.ID, id)
	if err != nil {
		return View{}, err
	}
	v := View{Conversation: c, Entries: make([]EntryView, 0, len(entries))}
	for _, e := range entries {
		body := e.Body
		switch e.Role {
		case "tool":
			var b toolBody
			if json.Unmarshal(body, &b) == nil {
				b.Args, b.Result, b.Refs = nil, "", nil
				switch {
				case b.Change == ChangeWaiting && s.now().Sub(e.At) >= ChangeExpiry:
					b.Change = ChangeExpired // as a decision now would find it
					b.Summary = s.Words.Message(p.Language, "agent_change_expired", nil)
				case b.Change == ChangeApproved && c.State != "working":
					// The decision holds the conversation working until the outcome is written: an
					// approved change in an idle one was cut short by a restart.
					b.Change = ChangeFailed
					b.Summary = s.Words.Message(p.Language, "agent_change_interrupted", nil)
				}
				body, _ = json.Marshal(b)
			}
		case "proposal":
			var b proposalBody
			if json.Unmarshal(body, &b) == nil && b.ProposalID != 0 {
				s.liveProposal(ctx, p.Language, id, &b)
				body, _ = json.Marshal(b)
			}
		}
		v.Entries = append(v.Entries, EntryView{Seq: e.Seq, At: e.At, Role: e.Role, Body: body, TokensIn: e.TokensIn, TokensOut: e.TokensOut})
	}
	if c.State == "working" {
		if d, ok := s.Doing(id); ok {
			v.Doing = &d
		}
	}
	return v, nil
}

// proposalState is the state the screen and the plugin know a proposal's state by.
func proposalState(state string) string {
	switch state {
	case "running":
		return "approved"
	case "declined":
		return "rejected"
	case "expired":
		return "failed"
	}
	return state
}

// liveProposal overwrites what changes after a proposal is made with what it is now.
func (s *Service) liveProposal(ctx context.Context, lang string, conversationID int64, b *proposalBody) {
	pr, err := s.Hosts.Proposal(ctx, conversationID, b.ProposalID)
	if err != nil {
		return
	}
	b.State = proposalState(pr.State)
	b.Commands = pr.Commands
	b.Outcome, b.Recovered = pr.Outcome, pr.Recovered
	switch {
	case pr.State == "expired":
		b.Refused = s.Words.Message(lang, "agent_refused_expired", nil)
	case pr.Refusal != "":
		b.Refused = s.Words.Message(lang, refusalKey(pr.Refusal), nil)
	}
}

func refusalKey(rule string) string {
	switch rule {
	case "not_reading":
		return "agent_refused_not_reading"
	case "no_sudo":
		return "agent_refused_no_sudo"
	case "unreadable":
		return "agent_refused_unreadable"
	}
	return "agent_refused_never"
}

// load reads what the stored entries give the next step: the references tools gave, and the
// history the plugin is shown, cut from the oldest end to its limits.
func (st *stepper) load(ctx context.Context, entries []chat.Entry) {
	var turns []agentapi.Turn
	for _, e := range entries {
		switch e.Role {
		case "person":
			var b personBody
			if json.Unmarshal(e.Body, &b) == nil {
				turns = append(turns, agentapi.Turn{Role: agentapi.TurnPerson, Text: b.Text})
				st.page, st.plans = b.Page, 0
			}
		case "agent":
			var b agentBody
			if json.Unmarshal(e.Body, &b) == nil {
				text := strings.TrimSpace(b.Text)
				if text == "" {
					text = strings.TrimSpace(b.Conclusion + "\n" + b.CheckFirst)
				}
				turns = append(turns, agentapi.Turn{Role: agentapi.TurnAgent, Text: text})
			}
		case "tool":
			var b toolBody
			if json.Unmarshal(e.Body, &b) != nil {
				continue
			}
			var given []string
			for _, r := range b.Refs {
				st.refs[r.Ref] = r.To
				given = append(given, r.Ref)
			}
			if b.Change == ChangeWaiting && st.s.now().Sub(e.At) >= ChangeExpiry {
				b.Change = ChangeExpired
			}
			result := b.Result
			var plan *agentapi.PlanState
			switch {
			case b.Plan != 0:
				st.plans++
				result, plan = st.planResult(ctx, b.Plan)
			case b.Change != "":
				result = changeResult(b)
			case !b.OK && b.Result == "":
				result = "refused or failed: " + b.Summary
			}
			result, _ = agentapi.Cut(result, maxResult)
			turns = append(turns, agentapi.Turn{Role: agentapi.TurnTool, Name: b.Name, Args: b.Args, Result: result, Refs: given, Plan: plan})
		case "command":
			var b commandBody
			if json.Unmarshal(e.Body, &b) != nil {
				continue
			}
			t := agentapi.Turn{Role: agentapi.TurnCommand, Host: b.Host, Command: b.Command, Ran: b.Ran}
			if b.Ran {
				t.Exit = -1
				if b.Exit != nil {
					t.Exit = *b.Exit
				}
				t.Output, _ = agentapi.Cut(b.Output, maxOutput)
			} else {
				t.Refused = refusalForBrain(b.Rule, b.Refused)
			}
			turns = append(turns, t)
		case "proposal":
			var b proposalBody
			if json.Unmarshal(e.Body, &b) != nil {
				continue
			}
			t := agentapi.Turn{Role: agentapi.TurnProposal, ID: b.ProposalID, State: agentapi.ProposalFailed}
			if b.ProposalID != 0 {
				if pr, err := st.s.Hosts.Proposal(ctx, st.id, b.ProposalID); err == nil {
					t.State = proposalState(pr.State)
					if t.State == "refused" {
						t.State = agentapi.ProposalFailed
					}
				}
			} else if b.Refused != "" {
				t.Refused = "Epiak refused this proposal."
			}
			turns = append(turns, t)
		}
	}
	st.history = cutHistory(turns)
}

// planResult is where a plan the agent asked for stands, read now: its state and, in words, how
// it went.
func (st *stepper) planResult(ctx context.Context, id int64) (string, *agentapi.PlanState) {
	state := &agentapi.PlanState{ID: id}
	if st.s.Plans == nil {
		return fmt.Sprintf("plan %d: Epiak cannot read it here.", id), state
	}
	ps, words, err := st.s.Plans.Plan(ctx, st.p, id)
	if err != nil {
		return fmt.Sprintf("plan %d is gone: nothing more can be known of it.", id), state
	}
	return words, &ps
}

// changeResult is where a change the agent asked for stands, in the plugin's English: what the
// next step reads instead of a tool's result.
func changeResult(b toolBody) string {
	switch b.Change {
	case ChangeWaiting:
		return "not made yet: Epiak showed this change to the person, who has not approved it."
	case ChangeApproved: // a step reads it only when the outcome was never written: a restart cut it short
		return "the person approved this change, but Epiak stopped before it could tell whether it was made: tell the person to check it on its screen before asking again."
	case ChangeDone:
		return "the person approved this change and Epiak made it. The answer of the change: " + b.Result
	case ChangeFailed:
		return "the person approved this change, but Epiak could not make it: " + b.Summary
	case ChangeDeclined:
		return "the person declined this change: nothing was changed."
	case ChangeExpired:
		return "the person did not answer within an hour, so the change expired: nothing was changed."
	}
	return "nothing was changed."
}

// refusalForBrain says why a command did not run, in the plugin's English: the rule's own words
// where there is a rule.
func refusalForBrain(rule, sentence string) string {
	if rule != "" {
		return investigateRefusal(rule)
	}
	if sentence != "" {
		return "Epiak refused it before running it."
	}
	return "it did not run."
}

// cutHistory keeps the newest turns that fit the limits: at most maxHistoryItem and maxHistory
// bytes, never splitting a turn.
func cutHistory(turns []agentapi.Turn) []agentapi.Turn {
	size, from := 0, len(turns)
	for from > 0 && len(turns)-from < maxHistoryItem {
		n := len(turns[from-1].Text) + len(turns[from-1].Result) + len(turns[from-1].Output) + len(turns[from-1].Command) + len(turns[from-1].Args) + len(turns[from-1].Refused) + 64
		if size+n > maxHistory {
			break
		}
		size += n
		from--
	}
	return turns[from:]
}
