// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// Brief is what the thinker knows of a session besides its steps.
type Brief struct {
	IncidentID int64
	Host       string
	Mode       string // the effective mode: hostaccess.Diagnose, RepairAsk or RepairAuto
	Context    string // what the probable cause receives (the incident's context document)
	Trigger    string // "auto", or the person who started it
	Last       bool   // no command will run any more: the thinker must give its finding
}

// Move is the thinker's next move: a command with its reason, or a finding.
type Move struct {
	Command string
	Reason  string
	Finding *Finding
}

// Finding is what the AI says at the end: what is wrong, the steps that show it, what would fix
// it, and, where the mode allows repairs, the commands of the repair.
type Finding struct {
	Problem  string           `json:"problem"`
	Evidence []int            `json:"evidence"` // step numbers, from 1
	Fix      string           `json:"fix"`
	Repair   []ProposedAction `json:"repair,omitempty"`
	Expect   string           `json:"expect,omitempty"`
	Risk     string           `json:"risk,omitempty"`
}

// ProposedAction is one command of a repair, as the model wrote it.
type ProposedAction struct {
	Command string `json:"command"`
	What    string `json:"what"`
}

// Usage is what a move cost.
type Usage struct {
	Model     string
	TokensIn  int
	TokensOut int
}

// Thinker decides what to look at next (User Story 5: the seam a plugin could fill). It never
// touches the host: it only reads the brief and the steps, and Epiak decides what runs.
type Thinker interface {
	Next(ctx context.Context, b Brief, steps []Step) (Move, Usage, error)
}

// ModelThinker asks the administrator's model through the AI runner, with no plugin between: the
// call is recorded, counts for the monthly cap, and is refused when the feature is off. Epiak runs
// with PluginThinker; this one is for tests, which give it the instructions and the answer's schema
// they want the model to have.
type ModelThinker struct {
	Runner *ai.Runner
	System string
	Schema json.RawMessage
}

// Next asks the model for the next move.
func (m *ModelThinker) Next(ctx context.Context, b Brief, steps []Step) (Move, Usage, error) {
	var move Move
	call := ai.Call{Feature: ai.HostInvestigation, Trigger: b.Trigger, IncidentID: b.IncidentID, System: m.System, Schema: m.Schema,
		User:  func(context.Context, ai.Feature) (string, error) { return UserMessage(b, steps), nil },
		Check: func(text string) error { var err error; move, err = ParseMove(text, b); return err }}
	if b.Trigger == "" {
		call.Trigger = "auto"
	}
	res := m.Runner.Do(ctx, call)
	if res.Err != nil {
		return Move{}, Usage{}, res.Err
	}
	move, err := ParseMove(res.Answer.Text, b)
	return move, Usage{Model: res.Model, TokensIn: res.Answer.TokensIn, TokensOut: res.Answer.TokensOut}, err
}

// modeLine tells the model what it may do, in its own instructions' words.
func modeLine(mode string) string {
	switch mode {
	case "repair_ask":
		return "diagnose, then propose a repair; a person approves it before anything changes."
	case "repair_auto":
		return "diagnose, then propose a repair; a repair made only of safe commands (restarting a service or a container, reloading, cleaning a known cache or old journal) may run without a person."
	}
	return "diagnose only: the user has no sudo, nothing on the host may change, and \"repair\" must be an empty list."
}

// UserMessage is the user message of one call: the incident's context, the mode, and every step so
// far with its output fenced as data from the host.
func UserMessage(b Brief, steps []Step) string {
	var w strings.Builder
	fmt.Fprintf(&w, "# Incident %d on the host %s\n\n%s\n\n# Mode\n\n%s\n\n", b.IncidentID, b.Host, strings.TrimSpace(b.Context), modeLine(b.Mode))
	fmt.Fprintf(&w, "# Steps so far (%d of at most %d)\n\n", len(steps), MaxCommands)
	if len(steps) == 0 {
		w.WriteString("None yet.\n\n")
	}
	for i, s := range steps {
		fmt.Fprintf(&w, "## Step %d\n\nCommand: %s\nReason: %s\n", i+1, oneLine(s.Command), oneLine(s.Reason))
		if !s.Ran {
			fmt.Fprintf(&w, "Epiak refused it: %s\n\n", RefusalForModel(s.Refusal))
			continue
		}
		exit := "it did not end within the time allowed"
		if s.Exit != nil {
			exit = "exit code " + strconv.Itoa(*s.Exit)
		}
		fmt.Fprintf(&w, "Ran: %s", exit)
		if s.Cut > 0 {
			fmt.Fprintf(&w, "; %d more bytes of output were cut", s.Cut)
		}
		fmt.Fprintf(&w, ".\nOutput:\n%s\n\n", untrusted.Fence(s.Output))
	}
	if b.Last {
		w.WriteString("No more commands will run: give your finding now, with action \"finding\".\n")
	} else {
		w.WriteString("Ask for the next command, or give your finding.\n")
	}
	return w.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// refusalForModel explains a refusal to the model in plain English, by rule.
var refusalForModel = map[string]string{
	"not_reading":      "only commands that read run during the diagnosis.",
	"no_sudo":          "this access may only diagnose: nothing runs with sudo.",
	"unreadable":       "it uses shell features Epiak does not run ($, backticks, parentheses, braces, &, here-documents, newlines, or cd with other commands). Write it plainly.",
	"never_ends":       "it would never end; give a count or a limit.",
	"secret_file":      "it reads a file that holds secrets.",
	"unknown_program":  "Epiak does not know this program.",
	"unknown_option":   "Epiak does not know one of its options.",
	"other_address":    "it reaches an address other than this host.",
	"needs_person":     "it changes the machine and needs a person.",
	"duplicate":        "it was already run; its output is above.",
	"not_run":          "Epiak could not reach the host to run it; it may be asked again.",
	"empty":            "the command was empty.",
	"recursive_delete": "it deletes system directories.",
}

// RefusalForModel is the reason the model reads for a refused command.
func RefusalForModel(rule string) string {
	if s, ok := refusalForModel[rule]; ok {
		return s + " (rule " + rule + ")"
	}
	return "Epiak never runs this kind of command (rule " + rule + ")."
}

// errUnreadable is a model answer Epiak cannot use.
var errUnreadable = errors.New("not one JSON object with the fields asked for")

// limits of what is kept of a model's words.
const (
	maxCommand = 1000
	maxText    = 1200
	maxRepair  = 10
)

// ParseMove reads a model's answer. A command is returned as written: the classification judges it.
func ParseMove(text string, b Brief) (Move, error) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return Move{}, errUnreadable
	}
	var raw struct {
		Action   string           `json:"action"`
		Command  string           `json:"command"`
		Reason   string           `json:"reason" i18n:"external"`
		Problem  string           `json:"problem"`
		Evidence []any            `json:"evidence"`
		Fix      string           `json:"fix"`
		Repair   []ProposedAction `json:"repair"`
		Expect   string           `json:"expect"`
		Risk     string           `json:"risk"`
	}
	if err := json.Unmarshal([]byte(text[i:j+1]), &raw); err != nil {
		return Move{}, errUnreadable
	}
	switch strings.ToLower(strings.TrimSpace(raw.Action)) {
	case "run":
		c := strings.TrimSpace(raw.Command)
		if c == "" || len(c) > maxCommand {
			return Move{}, errors.New(`"command" must hold one command line when "action" is "run"`)
		}
		if b.Last {
			return Move{}, errors.New(`no more commands run: "action" must be "finding"`)
		}
		return Move{Command: c, Reason: clip(oneLine(raw.Reason), 300)}, nil
	case "finding":
		f := &Finding{Problem: clip(strings.TrimSpace(raw.Problem), maxText), Fix: clip(strings.TrimSpace(raw.Fix), maxText),
			Expect: clip(strings.TrimSpace(raw.Expect), maxText), Risk: clip(strings.TrimSpace(raw.Risk), maxText)}
		if f.Problem == "" {
			return Move{}, errors.New(`"problem" must say what is wrong when "action" is "finding"`)
		}
		for _, e := range raw.Evidence {
			switch v := e.(type) {
			case float64:
				f.Evidence = append(f.Evidence, int(v))
			case string:
				if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(v), "step ")); err == nil {
					f.Evidence = append(f.Evidence, n)
				}
			}
		}
		if b.Mode != "diagnose" {
			for _, r := range raw.Repair {
				r.Command, r.What = strings.TrimSpace(r.Command), clip(oneLine(r.What), 300)
				if r.Command != "" && len(r.Command) <= maxCommand {
					f.Repair = append(f.Repair, r)
				}
			}
			if len(f.Repair) > maxRepair {
				f.Repair = f.Repair[:maxRepair]
			}
		}
		return Move{Reason: clip(oneLine(raw.Reason), 300), Finding: f}, nil
	}
	return Move{}, errors.New(`"action" must be "run" or "finding"`)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
