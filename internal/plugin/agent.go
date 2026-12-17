// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"

	"github.com/rbferreira/epiak/internal/agentapi"
)

// Agent is the active agent plugin: the name the person sees, the questions it offers and one turn
// (epiak.agent/v1, spec 109). The plugin thinks and Epiak acts (ADR-0022): this only carries a turn
// to the module and reads its one answer; what the answer asks for is judged elsewhere.
type Agent struct {
	r *reader
}

// Name is the agent's name, as the plugin's agent block gives it.
func (a *Agent) Name() string { return a.r.cfg.Describe.Agent.Name }

// Suggestions are the questions offered when a conversation is empty, in lang; the English list
// when lang has none.
func (a *Agent) Suggestions(lang string) []string {
	s := a.r.cfg.Describe.Agent.Suggestions
	if list := s[lang]; len(list) > 0 {
		return list
	}
	return s[agentapi.LangEN]
}

// Studies says the plugin knows the place study (spec 115).
func (a *Agent) Studies() bool { return a.r.cfg.Describe.Agent.Studies }

// Turn runs one agent_turn: it marshals the turn with the text from outside fenced as data, calls
// the plugin under its own time limit and reads its one answer.
func (a *Agent) Turn(ctx context.Context, in agentapi.In) (agentapi.Out, error) {
	b, err := in.Marshal()
	if err != nil {
		return agentapi.Out{}, err
	}
	mod, err := a.r.loadModule(ctx)
	if err != nil {
		return agentapi.Out{}, err
	}
	raw, err := mod.AgentTurn(ctx, b)
	if err != nil {
		return agentapi.Out{}, err
	}
	return agentapi.ParseOut(raw)
}
