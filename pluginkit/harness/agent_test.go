// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
)

func echoIn(text string) pluginkit.AgentIn {
	return pluginkit.AgentIn{V: pluginkit.AgentVersion, Place: pluginkit.PlaceChat, Lang: pluginkit.LangEN,
		History: []pluginkit.AgentTurn{{Role: pluginkit.TurnPerson, Text: text}}}
}

func TestTurnCallsThePluginsAgent(t *testing.T) {
	wasm := buildModule(t, "./testdata/echoagent")
	out := Turn(t, wasm, echoIn("hello"), Options{})
	if out.Say == nil || out.Say.Text != "echo: hello" {
		t.Fatalf("%+v", out)
	}
}

func TestTurnWithNoKindOfAnswerIsSaidSo(t *testing.T) {
	wasm := buildModule(t, "./testdata/echoagent")
	_, problems := RunTurn(context.Background(), wasm, echoIn("bad"), Options{})
	if len(problems) != 1 || !strings.Contains(problems[0].String(), "exactly one") {
		t.Fatalf("%v", problems)
	}
}

// TestTurnOfAPluginWithNoAgentIsSaidSo: the kit exports agent_turn in every module, so the export
// proves nothing; the description must say the plugin provides an agent.
func TestTurnOfAPluginWithNoAgentIsSaidSo(t *testing.T) {
	wasm := buildModule(t, "./examples/jsonapi")
	_, problems := RunTurn(context.Background(), wasm, echoIn("hello"), Options{})
	if len(problems) != 1 || !strings.Contains(problems[0].String(), "does not provide an agent") {
		t.Fatalf("%v", problems)
	}
}
