// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/hostaccess"
)

// Asker calls the administrator's model for a plugin (ADR-0016): recorded, counted for the monthly
// cap and refused when the feature is off. The plugin never holds the provider's key.
type Asker interface {
	Ask(ctx context.Context, feature, system, user string, schema json.RawMessage, incidentID int64) (text string, tokensIn, tokensOut int, err error)
}

// Limits of one move: at most 2 calls to the model (spec 109, the bounds), and a few turns of the
// plugin to get there.
const (
	maxModelAsks    = 2
	maxMoveTurns    = 6
	toolsNotOffered = "this place offers no tools: answer from what the steps show, ask for a command, or give your finding."
)

// ErrAgentAnswer means the plugin gave an answer the session cannot use.
var ErrAgentAnswer = errors.New("investigate: the agent plugin's answer cannot be used here")

// PluginThinker is a Thinker that asks the agent plugin that is on for each move, with place
// "investigation". Epiak still classifies and runs every command: the plugin only asks.
type PluginThinker struct {
	Brains agentapi.Brains
	Models Asker
	// Lang is the installation's language, for the plugin's sentences; nil: English.
	Lang func(ctx context.Context) string
}

// Next gives the plugin the brief and the steps and turns its answer into the session's move.
func (t *PluginThinker) Next(ctx context.Context, b Brief, steps []Step) (Move, Usage, error) {
	brain, ok := t.Brains.Agent(ctx)
	if !ok {
		return Move{}, Usage{}, ErrNoAgent
	}
	usage := Usage{Model: brain.Name()}
	in := t.input(ctx, b, steps)
	asks := 0
	for range maxMoveTurns {
		out, err := brain.Turn(ctx, in)
		if err != nil {
			return Move{}, usage, err
		}
		// What the plugin returned is read again by the contract's parser: a document that is not one
		// kind of answer within the limits is not used.
		if out, err = reparse(out); err != nil {
			return Move{}, usage, err
		}
		switch {
		case out.AskModel != nil:
			if asks >= maxModelAsks {
				return Move{}, usage, ErrAgentAnswer
			}
			asks++
			text, tin, tout, err := t.Models.Ask(ctx, ai.HostInvestigation, out.AskModel.System, out.AskModel.User, out.AskModel.Schema, b.IncidentID)
			usage.TokensIn += tin
			usage.TokensOut += tout
			if err != nil {
				return Move{}, usage, err
			}
			in.Model = &agentapi.ModelReply{Text: text, Attempt: asks}
		case out.Run != nil:
			if b.Last || out.Run.Host != b.Host {
				return Move{}, usage, ErrAgentAnswer
			}
			return Move{Command: out.Run.Command, Reason: out.Run.Reason}, usage, nil
		case out.Propose != nil:
			return findingOfPropose(out.Propose, b, len(steps), usage)
		case out.Say != nil:
			s := out.Say
			problem := s.Conclusion
			if problem == "" {
				problem = s.Text
			}
			return Move{Finding: &Finding{Problem: clip(problem, maxText), Fix: clip(s.CheckFirst, maxText), Evidence: stepsOf(s.Evidence, len(steps))}}, usage, nil
		case out.End != nil:
			if out.End.Reason == "" {
				return Move{}, usage, ErrAgentAnswer
			}
			return Move{Finding: &Finding{Problem: clip(out.End.Reason, maxText)}}, usage, nil
		case out.Consult != nil:
			// The place offers no tools; the plugin is told so and may go on.
			in.Model = nil
			in.History = append(in.History, agentapi.Turn{Role: agentapi.TurnTool, Name: out.Consult.Tool, Args: out.Consult.Args, Result: toolsNotOffered})
		}
	}
	return Move{}, usage, ErrAgentAnswer
}

func reparse(out agentapi.Out) (agentapi.Out, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return agentapi.Out{}, err
	}
	return agentapi.ParseOut(raw)
}

// findingOfPropose turns a proposal into the finding with its repair. Where the access only
// diagnoses, the repair is dropped, as ParseMove drops it: the finding still says what is wrong.
// stepsOf keeps the step numbers that name a step of this session, each once and in order: a number
// the plugin made up points at nothing.
func stepsOf(evidence []int, steps int) []int {
	var out []int
	for _, n := range evidence {
		if n >= 1 && n <= steps && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func findingOfPropose(p *agentapi.Propose, b Brief, steps int, usage Usage) (Move, Usage, error) {
	problem := p.Problem
	if problem == "" {
		return Move{}, usage, ErrAgentAnswer
	}
	f := &Finding{Problem: clip(problem, maxText), Evidence: stepsOf(p.Evidence, steps), Expect: p.Expect, Risk: p.Risk}
	if b.Mode != hostaccess.Diagnose && p.Host == b.Host {
		for _, c := range p.Commands {
			f.Repair = append(f.Repair, ProposedAction{Command: c.Command, What: clip(oneLine(c.What), 300)})
		}
		if len(f.Repair) > maxRepair {
			f.Repair = f.Repair[:maxRepair]
		}
	}
	return Move{Finding: f}, usage, nil
}

// input is the first call of a move: place investigation, what the session knows, and only the
// host of this session as allowed, with its mode. No tools are offered.
func (t *PluginThinker) input(ctx context.Context, b Brief, steps []Step) agentapi.In {
	lang := agentapi.LangEN
	if t.Lang != nil {
		lang = t.Lang(ctx)
	}
	left := MaxCommands - len(steps)
	if b.Last || left < 0 {
		left = 0
	}
	name := b.Trigger
	if name == "" {
		name = "auto"
	}
	in := agentapi.In{V: agentapi.Version, Place: agentapi.PlaceInvestigation, Lang: lang,
		// An investigation is started by an operator or an administrator, or by Epiak itself: the
		// person here is never an observer. What may run comes from the access, not from this.
		Person:  agentapi.Person{Name: name, Role: agentapi.RoleOperator},
		Allowed: agentapi.Allowed{Tools: []agentapi.Tool{}, Hosts: []agentapi.Host{{Name: b.Host, Mode: b.Mode}}, StepsLeft: left},
		Subject: agentapi.Subject{Incident: b.IncidentID, Host: b.Host},
		Context: b.Context}
	for _, s := range steps {
		turn := agentapi.Turn{Role: agentapi.TurnCommand, Host: b.Host, Command: s.Command, Ran: s.Ran}
		if s.Ran {
			turn.Exit = -1
			if s.Exit != nil {
				turn.Exit = *s.Exit
			}
			turn.Output, _ = agentapi.Cut(s.Output, 8<<10)
		} else {
			turn.Refused = RefusalForModel(s.Refusal)
		}
		in.History = append(in.History, turn)
	}
	return in
}
