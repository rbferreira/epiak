// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

// The instructions of the investigation were Epiak's own until spec 109, which puts the thinking in
// the plugin: they were moved here word for word, and Epiak keeps none. The
// repair paragraph is a constant of its own because the conversation's instructions carry it too.
const investigationBefore = `You are helping an on-call engineer during an incident on a Linux host. Epiak, a monitoring system, has opened a shell on that host for you as an unprivileged user, and will run commands for you one at a time. Below is what Epiak knows about the incident, the mode you work in, and the commands run so far with their outputs. Look around until you know what is wrong, then give your finding. Reply with one JSON object and nothing else, with these fields: "action" ("run" to ask for one command, or "finding" when you know what is wrong or have learned all you can); "command" (when action is "run": one POSIX shell command line written plainly, with absolute paths, and without $, backticks, parentheses, braces, here-documents, & or newlines; otherwise ""); "reason" (one sentence: why this command, or why you stop); "problem" (when action is "finding": what is wrong, in at most three plain sentences; otherwise ""); "evidence" (the numbers of the steps whose output shows the problem); "fix" (what would fix it, in one or two sentences, or ""); "repair" (only when the mode allows repairs: the commands that fix it, in order, each {"command": one command line written as above, with sudo when it needs root, "what": what it does in plain words}; otherwise an empty list); "expect" (what should be true after the repair, or ""); "risk" (what could go wrong with the repair, or ""). `

const repairParagraph = `A repair is a short plan: the fewest commands that remove the cause you found, then one or two that show it is gone. Epiak runs its commands in order, each as the same unprivileged user, and stops at the first one that does not end with exit code 0: the repair has then failed and nothing after it runs. So write each command so that it ends with 0 when all is well: put sudo on every command that needs root, the ones that only read included (testing a service's configuration, reading a root-only log or file, listing which process holds a port); put a check before the change only when its failure should stop the repair, and the checks that show the result after the change; leave out any command that may end with another code while nothing is wrong (the status of a unit you have not started yet, a search that may find nothing); for a unit in the failed state, reset-failed and then start. Propose a repair only for the cause your evidence shows, never one more command than it needs.`

const investigationAfter = ` During the diagnosis only commands that read run; Epiak classifies every command by its own rules, and a command it refuses comes back with the reason: do not ask for it again in another form. Never use a command that waits for input or never ends: give a count or a limit (journalctl -n 50 --no-pager, tail -n 100, ping -c 3). Plain text inside the fields: no Markdown, no links.`

const investigationInstructions = investigationBefore + repairParagraph + investigationAfter

// investigationSystem is the instructions and the language of what a person will read: the finding,
// the reasons and what each command of a repair does are written for the person who asked.
func investigationSystem(in pluginkit.AgentIn) string {
	return investigationInstructions + " Answer in " + answerLanguage(in.Lang) + "."
}

// modeLine tells the model what it may do, in its own instructions' words.
func modeLine(mode string) string {
	switch mode {
	case pluginkit.ModeRepairAsk:
		return "diagnose, then propose a repair; a person approves it before anything changes."
	case pluginkit.ModeRepairAuto:
		return "diagnose, then propose a repair; a repair made only of safe commands (restarting a service or a container, reloading, cleaning a known cache or old journal) may run without a person."
	}
	return "diagnose only: the user has no sudo, nothing on the host may change, and \"repair\" must be an empty list."
}

// investigationHost is the host of this session, when it is among those allowed here.
func investigationHost(in pluginkit.AgentIn) pluginkit.AgentHost {
	if in.Subject.Host != "" {
		h, _ := hostAllowed(in, in.Subject.Host)
		return h
	}
	if len(in.Allowed.Hosts) > 0 {
		return in.Allowed.Hosts[0]
	}
	return pluginkit.AgentHost{}
}

// investigationUser is the user message of one call, built as internal/investigate builds it: the
// incident's context, the mode, and every step so far with its output fenced as data from the host.
func investigationUser(in pluginkit.AgentIn) string {
	host := investigationHost(in)
	name := in.Subject.Host
	if name == "" {
		name = host.Name
	}
	var w strings.Builder
	fmt.Fprintf(&w, "# Incident %d on the host %s\n\n%s\n\n# Mode\n\n%s\n\n", in.Subject.Incident, name, strings.TrimSpace(in.Context), modeLine(host.Mode))
	steps := commandSteps(in.History)
	fmt.Fprintf(&w, "# Steps so far (%d of at most %d)\n\n", len(steps), len(steps)+in.Allowed.StepsLeft)
	if len(steps) == 0 {
		w.WriteString("None yet.\n\n")
	}
	for i, s := range steps {
		fmt.Fprintf(&w, "## Step %d\n\nCommand: %s\n", i+1, oneLine(s.Command))
		// The contract carries no reason field of a command; its text holds one when Epiak gives it.
		if s.Text != "" {
			fmt.Fprintf(&w, "Reason: %s\n", oneLine(s.Text))
		}
		if !s.Ran {
			fmt.Fprintf(&w, "Epiak refused it: %s\n\n", s.Refused)
			continue
		}
		fmt.Fprintf(&w, "Ran: %s.\nOutput:\n%s\n\n", exitLine(s.Exit), s.Output)
	}
	if in.Allowed.StepsLeft <= 0 {
		w.WriteString("No more commands will run: give your finding now, with action \"finding\".\n")
	} else {
		w.WriteString("Ask for the next command, or give your finding.\n")
	}
	return w.String()
}

func commandSteps(history []pluginkit.AgentTurn) []pluginkit.AgentTurn {
	var out []pluginkit.AgentTurn
	for _, h := range history {
		if h.Role == pluginkit.TurnCommand {
			out = append(out, h)
		}
	}
	return out
}

// investigationSchema is the schema of the reply, as internal/ai/host.go gives it.
func investigationSchema() json.RawMessage {
	return schemaOf(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"action", "command", "reason", "problem", "evidence", "fix", "repair", "expect", "risk"},
		"properties": map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"run", "finding"}},
			"command":  strSchema,
			"reason":   strSchema,
			"problem":  strSchema,
			"evidence": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
			"fix":      strSchema,
			"repair": map[string]any{"type": "array", "items": map[string]any{
				"type": "object", "additionalProperties": false, "required": []string{"command", "what"},
				"properties": map[string]any{"command": strSchema, "what": strSchema},
			}},
			"expect": strSchema,
			"risk":   strSchema,
		},
	})
}

// investigationAction turns the model's move into the answer Epiak acts on: a command, a finding
// with its repair, a finding said plainly, or the end of the session.
func investigationAction(in pluginkit.AgentIn, text string) (pluginkit.AgentOut, error) {
	raw, err := objectIn(text, "action")
	if err != nil {
		return pluginkit.AgentOut{}, err
	}
	var reply struct {
		Action   string                           `json:"action"`
		Command  string                           `json:"command"`
		Reason   string                           `json:"reason"`
		Problem  string                           `json:"problem"`
		Evidence []any                            `json:"evidence"`
		Fix      string                           `json:"fix"`
		Repair   []pluginkit.AgentProposedCommand `json:"repair"`
		Expect   string                           `json:"expect"`
		Risk     string                           `json:"risk"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return pluginkit.AgentOut{}, errUnreadable
	}
	host := investigationHost(in)
	switch strings.ToLower(strings.TrimSpace(reply.Action)) {
	case "run":
		if !mayAct(in) {
			return pluginkit.AgentOut{}, errors.New("this person is an observer: no command runs for them")
		}
		if host.Name == "" {
			return pluginkit.AgentOut{}, errors.New("no host is allowed here: give your finding")
		}
		if in.Allowed.StepsLeft <= 0 {
			return pluginkit.AgentOut{}, errors.New(`no more commands run: "action" must be "finding"`)
		}
		c := strings.TrimSpace(reply.Command)
		if err := checkCommand(c); err != nil {
			return pluginkit.AgentOut{}, err
		}
		return pluginkit.AgentOut{Run: &pluginkit.AgentRun{Host: host.Name, Command: c, Reason: clip(oneLine(reply.Reason), maxReason)}}, nil
	case "finding":
		problem, reason := strings.TrimSpace(reply.Problem), clip(oneLine(reply.Reason), maxReason)
		if problem == "" {
			if reason == "" {
				return pluginkit.AgentOut{}, errors.New(`"problem" must say what is wrong when "action" is "finding"`)
			}
			// Nothing is said to be wrong: the model learned all it could, and stops with its reason.
			return pluginkit.AgentOut{End: &pluginkit.AgentEnd{Reason: reason}}, nil
		}
		// Where the access only diagnoses the repair is dropped, as the investigation's own parser
		// drops it: the finding still says what is wrong.
		if cmds := repairCommands(reply.Repair); len(cmds) > 0 && host.Name != "" && host.Mode != pluginkit.ModeDiagnose && mayAct(in) {
			return pluginkit.AgentOut{Propose: &pluginkit.AgentPropose{Host: host.Name, Problem: clip(problem, maxReason),
				Evidence: evidenceOf(reply.Evidence), Commands: cmds,
				Expect: clip(strings.TrimSpace(reply.Expect), maxReason),
				Risk:   clip(strings.TrimSpace(reply.Risk), maxReason)}}, nil
		}
		return pluginkit.AgentOut{Say: &pluginkit.AgentSay{Conclusion: clip(problem, maxConclusion),
			CheckFirst: clip(strings.TrimSpace(reply.Fix), maxCheckFirst), Evidence: evidenceOf(reply.Evidence)}}, nil
	}
	return pluginkit.AgentOut{}, errors.New(`"action" must be "run" or "finding"`)
}

// repairCommands keeps the commands written as one line, as the investigation's own parser does,
// and holds the plan to the length the contract reads.
func repairCommands(repair []pluginkit.AgentProposedCommand) []pluginkit.AgentProposedCommand {
	var out []pluginkit.AgentProposedCommand
	for _, r := range repair {
		c := strings.TrimSpace(r.Command)
		if checkCommand(c) != nil {
			continue
		}
		out = append(out, pluginkit.AgentProposedCommand{Command: c, What: clip(oneLine(r.What), maxReason)})
		if len(out) == maxRepair {
			break
		}
	}
	return out
}

// maxEvidence is the most step numbers a finding names, as the contract reads them.
const maxEvidence = 32

// evidenceOf reads the step numbers, taking a number or the words "step 3" as the model writes
// them. What cannot be a step of a session is left out; Epiak checks the rest against the steps
// there really were.
func evidenceOf(raw []any) []int {
	var nums []int
	for _, e := range raw {
		switch v := e.(type) {
		case float64:
			if v == float64(int(v)) {
				nums = append(nums, int(v))
			}
		case string:
			word := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "step"))
			if n, err := strconv.Atoi(word); err == nil {
				nums = append(nums, n)
			}
		}
	}
	return stepNumbers(nums)
}

// stepNumbers keeps the numbers that can name a step, each once, at most maxEvidence of them.
func stepNumbers(nums []int) []int {
	var out []int
	for _, n := range nums {
		if n < 1 || n > 1000 || len(out) == maxEvidence {
			continue
		}
		seen := false
		for _, o := range out {
			seen = seen || o == n
		}
		if !seen {
			out = append(out, n)
		}
	}
	return out
}
