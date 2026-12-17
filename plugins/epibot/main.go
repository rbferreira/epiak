// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command epibot is the official Epibot Agent plugin (spec 109, ADR-0022): the brain of a
// conversation and of the investigation of an incident. It reaches nothing outside. Each turn it
// reads what Epiak gives it and answers with one request: call the administrator's model, consult
// a read tool, run one command on a host, propose a repair, or say something to the person. Epiak
// keeps the key, classifies every command, holds the approvals and keeps the record.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o epibot.wasm
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pluginkit.Register(pluginkit.Plugin{Describe: describe, Agent: turn, AgentInfo: &pluginkit.AgentInfo{
		Name: "Epibot",
		Suggestions: map[string][]string{
			pluginkit.LangEN:   {"What is open right now?", "What changed before the last incident?", "Summarise this week"},
			pluginkit.LangPTBR: {"O que está aberto agora?", "O que mudou antes do último incidente?", "Resuma esta semana"},
		},
	}})
}

func main() {}

func describe() pluginkit.Description {
	return pluginkit.Description{
		Name:    "epibot",
		Version: "0.2.0",
		Title:   "Epibot Agent",
	}
}

// lastAttempt is the answer to the step's second ask_model: after it there is no other try.
const lastAttempt = 2

// maxCommand is the longest command line the plugin asks for, as the investigation's thinker holds.
const maxCommand = 1000

// retryParagraph is the one paragraph added to the user message when an answer could not be used.
const retryParagraph = "Your answer could not be used: %s. Reply again with only the one JSON object described above, and nothing else."

// Limits of the contract (internal/agentapi), in bytes. The plugin holds its answer within them so
// Epiak can read it: what the model wrote too long is cut, not refused.
const (
	maxText       = 4000
	maxConclusion = 600
	maxCheckFirst = 240
	maxFactText   = 300
	maxReason     = 300
	maxFacts      = 6 // the conversation cites at most six
	maxRepair     = 8
)

// turn is one call of agent_turn, a pure function of its input. Without a model answer it asks for
// one; with one it answers with the action it holds. An answer that cannot be used is asked again
// once, with what was wrong; after the last try the person is told plainly.
func turn(in pluginkit.AgentIn) pluginkit.AgentOut {
	if in.Model != nil && in.Model.Error != "" {
		return plainSay(in.Lang,
			"The AI model could not be reached, so I have no answer. Settings › AI shows what the provider said.",
			"Não foi possível falar com o modelo de IA, então não tenho uma resposta. Ajustes › IA mostra o que o provedor disse.")
	}
	system, user, schema := promptFor(in)
	if in.Model == nil {
		return askModel(system, user, schema)
	}
	out, err := actionFor(in, in.Model.Text)
	if err == nil {
		return out
	}
	if in.Model.Attempt >= lastAttempt {
		return plainSay(in.Lang,
			"I could not work out a next step. Try asking in another way.",
			"Não consegui definir o próximo passo. Tente perguntar de outra forma.")
	}
	return askModel(system, user+"\n\n"+fmt.Sprintf(retryParagraph, err), schema)
}

func promptFor(in pluginkit.AgentIn) (system, user string, schema json.RawMessage) {
	if in.Place == pluginkit.PlaceInvestigation {
		return investigationSystem(in), investigationUser(in), investigationSchema()
	}
	return chatSystem(in), chatUser(in), chatSchema(in)
}

func actionFor(in pluginkit.AgentIn, text string) (pluginkit.AgentOut, error) {
	if in.Place == pluginkit.PlaceInvestigation {
		return investigationAction(in, text)
	}
	return chatAction(in, text)
}

func askModel(system, user string, schema json.RawMessage) pluginkit.AgentOut {
	return pluginkit.AgentOut{AskModel: &pluginkit.AgentAskModel{System: system, User: user, Schema: schema}}
}

// plainSay is a sentence for the person, in their language, with nothing else drawn beside it.
func plainSay(lang, en, pt string) pluginkit.AgentOut {
	text := en
	if lang == pluginkit.LangPTBR {
		text = pt
	}
	return pluginkit.AgentOut{Say: &pluginkit.AgentSay{Text: text}}
}

// mayAct says whether this person may run a command or propose a repair at all. What is allowed
// comes from the person and the accesses Epiak computed, never from the conversation.
func mayAct(in pluginkit.AgentIn) bool {
	return in.Person.Role == pluginkit.RoleOperator || in.Person.Role == pluginkit.RoleAdmin
}

func hostAllowed(in pluginkit.AgentIn, name string) (pluginkit.AgentHost, bool) {
	for _, h := range in.Allowed.Hosts {
		if h.Name == name {
			return h, true
		}
	}
	return pluginkit.AgentHost{}, false
}

// checkCommand reads the shape of a command line, not what it would do: Epiak classifies every
// command by its own rules before it runs.
func checkCommand(c string) error {
	switch {
	case c == "":
		return errors.New(`"command" must hold one command line`)
	case len(c) > maxCommand:
		return fmt.Errorf(`"command" is over %d characters`, maxCommand)
	case strings.ContainsAny(c, "\n\r\x00"):
		return errors.New(`"command" must be one line`)
	}
	return nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// exitLine says how a command ended, in the investigation's words: Epiak gives -1 for a command
// that did not end within the time allowed.
func exitLine(exit int) string {
	if exit < 0 {
		return "it did not end within the time allowed"
	}
	return "exit code " + strconv.Itoa(exit)
}

// clip holds s to n bytes, cutting at a rune boundary and leaving room for the ellipsis.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := max(n-3, 0)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
