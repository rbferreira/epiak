// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"strconv"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/investigate"
)

// HostBridge is Hosts over the investigation service: the same dial, the same classification
// (internal/hostcmd), the same limits and redaction as a session on an incident's page. Nothing in
// this package reaches a host except through it.
type HostBridge struct {
	Inv *investigate.Service
}

// Allowed lists the hosts with a ready access. An observer is offered none.
func (h *HostBridge) Allowed(ctx context.Context, p Person) []agentapi.Host {
	if !p.MayRun() {
		return nil
	}
	hosts := h.Inv.Hosts(ctx)
	out := make([]agentapi.Host, 0, len(hosts))
	for _, x := range hosts {
		out = append(out, agentapi.Host{Name: x.Name, Mode: x.Mode})
	}
	return out
}

// Run runs one reading command; what does not only read comes back refused, with the rule.
func (h *HostBridge) Run(ctx context.Context, p Person, conversationID int64, host, command, reason string) (CommandResult, error) {
	if !p.MayRun() {
		return CommandResult{}, ErrForbidden
	}
	step, err := h.Inv.RunOne(ctx, host, command, reason, p.Name, "conversation:"+strconv.FormatInt(conversationID, 10))
	if err != nil {
		return CommandResult{}, err
	}
	res := CommandResult{Class: step.Class, Ran: step.Ran, Exit: step.Exit, Output: step.Output, Cut: step.Cut}
	if !step.Ran {
		res.Rule = step.Refusal
	}
	return res, nil
}

func proposalOf(info investigate.ProposalInfo) Proposal {
	pr := Proposal{ID: info.ID, Host: info.Host, Problem: info.Problem, Expect: info.Expect, Risk: info.Risk, State: info.State,
		Refusal: info.Refusal, Recovered: info.Recovered}
	for _, c := range info.Commands {
		pr.Commands = append(pr.Commands, PCommand{Command: c.Command, What: c.What, Class: c.Class, Rule: c.Rule})
	}
	for _, o := range info.Outcome {
		pr.Outcome = append(pr.Outcome, OutcomeStep{Command: o.Command, Exit: o.Exit, Output: o.Output})
	}
	return pr
}

// Propose keeps a repair of the conversation: classified whole by Epiak, and always waiting.
func (h *HostBridge) Propose(ctx context.Context, p Person, in ProposeIn) (Proposal, error) {
	if !p.MayRun() {
		return Proposal{}, ErrForbidden
	}
	actions := make([]investigate.ProposedAction, len(in.Commands))
	for i, c := range in.Commands {
		actions[i] = investigate.ProposedAction{Command: c.Command, What: c.What}
	}
	info, err := h.Inv.ProposeForConversation(ctx, investigate.ConversationProposal{ConversationID: in.ConversationID, Incident: in.Incident,
		By: p.Name, Host: in.Host, Problem: in.Problem, Expect: in.Expect, Risk: in.Risk, Commands: actions})
	if err != nil {
		return Proposal{}, err
	}
	return proposalOf(info), nil
}

// Decide approves or rejects: the person must be an operator or an administrator, and the
// investigation service checks that the proposal is this conversation's and still waits.
func (h *HostBridge) Decide(ctx context.Context, p Person, conversationID, proposalID int64, approve bool) (func(), error) {
	if !p.MayRun() {
		return nil, ErrForbidden
	}
	return h.Inv.DecideForConversation(ctx, conversationID, proposalID, p.Name, approve)
}

// Proposal reads a proposal of the conversation as it stands.
func (h *HostBridge) Proposal(ctx context.Context, conversationID, proposalID int64) (Proposal, error) {
	info, err := h.Inv.ConversationProposal(ctx, conversationID, proposalID)
	if err != nil {
		return Proposal{}, err
	}
	return proposalOf(info), nil
}
