// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rbferreira/epiak/pluginkit"
)

// Spec 114: what Epibot is told when Epiak offers find_action and do_action and sends its map.

// screens is Epiak's own map, as it sends it in English.
func screens(t *testing.T) []pluginkit.AgentScreen {
	t.Helper()
	raw, err := os.ReadFile("../../internal/actions/screens.json")
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Path    string   `json:"path"`
		EN      string   `json:"en"`
		AboutEN string   `json:"about_en"`
		Also    []string `json:"also"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	var out []pluginkit.AgentScreen
	for _, s := range list {
		out = append(out, pluginkit.AgentScreen{Path: s.Path, Name: s.EN, What: s.AboutEN, Also: s.Also})
	}
	return out
}

// newIn is a conversation with an Epiak of spec 114: the two tools, the map and the page.
func newIn(t *testing.T) pluginkit.AgentIn {
	in := chatIn(pluginkit.LangPTBR, pluginkit.RoleAdmin)
	in.Allowed.Tools = append(in.Allowed.Tools,
		pluginkit.AgentTool{Name: toolFindAction, What: "finds"}, pluginkit.AgentTool{Name: toolDoAction, What: "does"})
	in.Screens = screens(t)
	in.Page = "/hosts/web1"
	in.Now = "2026-12-17T02:05:00-03:00"
	return in
}

func TestTheMapThePageAndTheActionsReachThePrompt(t *testing.T) {
	in := newIn(t)
	s := turn(in).AskModel.System
	for _, want := range []string{"# Doing things in Epiak", "consult find_action with the person's words", "accept_rewrites",
		"for_each", "Leave out what the person types", "ask before any change", `"asks"`, "the page /hosts/web1",
		"\"this host\"", "# Screens this person sees", "- /knowledge", "language of their last message", "Be brief",
		"It is Thursday, 2026-12-17 02:05 (-03:00) now", "never ask in words whether to go ahead", "correct it and ask again"} {
		if !strings.Contains(s, want) {
			t.Errorf("the system text does not carry %q", want)
		}
	}
	if !strings.Contains(string(turn(in).AskModel.Schema), `"asks"`) {
		t.Errorf("the schema has no asks: %s", turn(in).AskModel.Schema)
	}
}

// Without the tools (the list of tools aside), the instructions stay under 2,500 tokens, counted
// as a model of today does: about four bytes, or three and a half characters, a token.
func TestThePromptStaysShort(t *testing.T) {
	in := newIn(t)
	in.Allowed.Tools = []pluginkit.AgentTool{{Name: toolFindAction}, {Name: toolDoAction}}
	s := turn(in).AskModel.System
	bytes, chars := len(s), utf8.RuneCountInString(s)
	if bytes/4 > 2500 || chars*2/7 > 2500 {
		t.Errorf("the instructions are about %d tokens (%d bytes)", max(bytes/4, chars*2/7), bytes)
	}
	t.Logf("instructions: %d bytes, about %d tokens", bytes, max(bytes/4, chars*2/7))
}

// An Epiak of today sends none of it: nothing of it is said, and "asks" is never sent, since that
// Epiak refuses a field it does not know.
func TestAnEpiakOfTodayGetsThePromptOfToday(t *testing.T) {
	in := chatIn(pluginkit.LangEN, pluginkit.RoleOperator)
	out := turn(in)
	for _, not := range []string{"Doing things in Epiak", "asks", "# Screens", "Where the person is"} {
		if strings.Contains(out.AskModel.System, not) || strings.Contains(string(out.AskModel.Schema), not) {
			t.Errorf("an Epiak of today is told %q", not)
		}
	}
	reply := `{"say": {"text": "Which one?", "asks": {"question": "Which host?", "choices": ["web1", "web2"]}}}`
	got := turn(answered(in, reply, 1))
	if got.Say == nil || got.Say.Asks != nil || got.Say.Text != "Which one?" {
		t.Fatalf("%+v", got.Say)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), "asks") {
		t.Errorf("asks reached an Epiak of today: %s", b)
	}
}

func TestAQuestionToThePersonIsHeldToItsLimits(t *testing.T) {
	in := newIn(t)
	reply := `{"say": {"text": "Há dois.", "asks": {"question": "Qual host?\nweb", "choices": ["web1", "", "web2", "c", "d", "e", "f", "g", "` + strings.Repeat("x", 120) + `"]}}}`
	got := turn(answered(in, reply, 1)).Say
	if got == nil || got.Asks == nil || got.Asks.Question != "Qual host? web" || len(got.Asks.Choices) != maxChoices || got.Asks.Choices[0] != "web1" {
		t.Fatalf("%+v", got)
	}
	got = turn(answered(in, `{"say": {"text": "ok", "asks": {"question": "", "choices": ["a"]}}}`, 1)).Say
	if got == nil || got.Asks != nil {
		t.Fatalf("a question without words: %+v", got)
	}
}

// What Epiak sent back and where a plan stands are handed on to the model.
func TestASentBackAnswerAndAPlanAreHandedOn(t *testing.T) {
	in := newIn(t)
	in.History = append(in.History,
		pluginkit.AgentTurn{Role: pluginkit.TurnAgent, Text: "Feito!"},
		pluginkit.AgentTurn{Role: pluginkit.TurnEpiak, Text: "Epiak sent your answer back: look first."},
		pluginkit.AgentTurn{Role: pluginkit.TurnTool, Name: toolDoAction, Args: json.RawMessage(`{"action":"accept_rewrites","args":{"plan":3}}`),
			Result: fenced("plan 4"), Plan: &pluginkit.AgentPlanState{ID: 4, Action: "accept_rewrites", State: "done", Counts: map[string]int{"done": 4, "left": 2}}})
	u := turn(in).AskModel.User
	for _, want := range []string{"Epiak: Epiak sent your answer back", "Plan 4 (accept_rewrites) is done, items: 4 done, 2 left."} {
		if !strings.Contains(u, want) {
			t.Errorf("the user message does not carry %q:\n%s", want, u)
		}
	}
}

// Nobody is told of a command that cannot run: an observer, or a person with no host open to them,
// is offered neither "run" nor "propose", in the words or in the schema.
func TestCommandsAreOfferedOnlyWhereTheyRun(t *testing.T) {
	for name, c := range map[string]struct {
		role  string
		hosts bool
		want  bool
	}{"administrator": {pluginkit.RoleAdmin, true, true}, "observer": {pluginkit.RoleObserver, true, false}, "no host": {pluginkit.RoleAdmin, false, false}} {
		in := newIn(t)
		in.Person.Role = c.role
		if !c.hosts {
			in.Allowed.Hosts = nil
		}
		ask := turn(in).AskModel
		for _, text := range []string{ask.System, string(ask.Schema)} {
			if got := strings.Contains(text, `"run"`) || strings.Contains(text, `"propose"`); got != c.want {
				t.Errorf("%s: commands offered %v", name, got)
			}
		}
		if got := strings.Contains(ask.User, "run a command"); got != c.want {
			t.Errorf("%s: the last line offers a command: %v", name, got)
		}
	}
}

// A model that names an action as if it were a tool means do_action.
func TestAnActionNamedAsAToolIsAsked(t *testing.T) {
	in := newIn(t)
	out, err := chatAction(in, `{"consult": {"tool": "GET /status-pages/{id}", "args": {"id": 1}}}`)
	if err != nil || out.Consult == nil || out.Consult.Tool != toolDoAction || string(out.Consult.Args) != `{"action":"GET /status-pages/{id}","args":{"id":1}}` {
		t.Errorf("%+v %v", out.Consult, err)
	}
	if _, err := chatAction(in, `{"consult": {"tool": "delete everything", "args": {}}}`); err == nil {
		t.Error("a tool that is not there was taken")
	}
	in.Allowed.Tools = in.Allowed.Tools[:1]
	if _, err := chatAction(in, `{"consult": {"tool": "GET /status-pages", "args": {}}}`); err == nil {
		t.Error("do_action was asked of an Epiak that does not offer it")
	}
}
