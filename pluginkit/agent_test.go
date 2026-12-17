// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginkit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDescribeJSONWithAndWithoutAnAgent(t *testing.T) {
	base := func() Description { return Description{Name: "x", Version: "1", Title: "X"} }
	register(Plugin{Describe: base})
	var d map[string]any
	if err := json.Unmarshal(DescribeJSON(), &d); err != nil {
		t.Fatal(err)
	}
	if _, ok := d["provides"]; ok {
		t.Errorf("no agent, but provides is present: %v", d)
	}
	if _, ok := d["agent"]; ok {
		t.Errorf("no agent, but the block is present: %v", d)
	}
	register(Plugin{Describe: base, Agent: func(AgentIn) AgentOut { return AgentOut{} },
		AgentInfo: &AgentInfo{Name: "Talker", Suggestions: map[string][]string{LangEN: {"Check the web1 alert"}}}})
	d = nil
	if err := json.Unmarshal(DescribeJSON(), &d); err != nil {
		t.Fatal(err)
	}
	if d["provides"] != ProvidesAgent {
		t.Fatalf("provides: %v", d)
	}
	block, ok := d["agent"].(map[string]any)
	if !ok || block["name"] != "Talker" {
		t.Fatalf("agent block: %v", d["agent"])
	}
	sugg, ok := block["suggestions"].(map[string]any)
	if !ok {
		t.Fatalf("suggestions: %v", block)
	}
	if list, ok := sugg[LangEN].([]any); !ok || len(list) != 1 || list[0] != "Check the web1 alert" {
		t.Fatalf("en: %v", sugg[LangEN])
	}
}

func TestAgentTurnJSON(t *testing.T) {
	register(Plugin{Agent: func(in AgentIn) AgentOut {
		last := ""
		for _, h := range in.History {
			if h.Role == TurnPerson {
				last = h.Text
			}
		}
		if last == "panic" {
			panic("boom")
		}
		return AgentOut{Say: &AgentSay{Text: "echo: " + last}}
	}})
	in := AgentIn{V: AgentVersion, Place: PlaceChat, Lang: LangEN,
		History: []AgentTurn{{Role: TurnPerson, Text: "hello"}}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out AgentOut
	if err := json.Unmarshal(AgentTurnJSON(b), &out); err != nil || out.Say == nil || out.Say.Text != "echo: hello" {
		t.Fatalf("%+v %v", out, err)
	}
	// A document it cannot read ends the step with a reason.
	out = AgentOut{}
	if err := json.Unmarshal(AgentTurnJSON([]byte("nope")), &out); err != nil || out.End == nil || out.End.Reason == "" {
		t.Fatalf("a decode failure: %+v %v", out, err)
	}
	// A panic too.
	out = AgentOut{}
	bad, _ := json.Marshal(AgentIn{History: []AgentTurn{{Role: TurnPerson, Text: "panic"}}})
	if err := json.Unmarshal(AgentTurnJSON(bad), &out); err != nil || out.End == nil || !strings.Contains(out.End.Reason, "boom") {
		t.Fatalf("a panic: %+v %v", out, err)
	}
	// A plugin with no Agent.
	register(Plugin{})
	out = AgentOut{}
	if err := json.Unmarshal(AgentTurnJSON([]byte(`{}`)), &out); err != nil || out.End == nil {
		t.Fatalf("no agent: %+v %v", out, err)
	}
}

// Spec 114's fields are additive: a turn of an older Epiak reads as before, and the new ones arrive
// when sent.
func TestAgentFieldsOfSpec114(t *testing.T) {
	var old AgentIn
	if err := json.Unmarshal([]byte(`{"v":1,"place":"chat","lang":"en","person":{"name":"ana","role":"admin"},"allowed":{"tools":[],"hosts":[],"steps_left":8},"subject":{},"history":[{"role":"person","text":"hi"}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Screens != nil || old.Page != "" || old.History[0].Plan != nil {
		t.Errorf("an older turn: %+v", old)
	}
	var in AgentIn
	raw := `{"v":1,"screens":[{"path":"/knowledge","name":"Knowledge","also":["review queue"]}],"page":"/hosts/web1",` +
		`"history":[{"role":"tool","name":"do_action","plan":{"id":7,"action":"accept_rewrites","state":"done","counts":{"done":4,"left":2}}},{"role":"epiak","text":"look first"}]}`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	if len(in.Screens) != 1 || in.Screens[0].Also[0] != "review queue" || in.Page != "/hosts/web1" ||
		in.History[0].Plan.ID != 7 || in.History[0].Plan.Counts["left"] != 2 || in.History[1].Role != TurnEpiak {
		t.Errorf("%+v", in)
	}
	b, _ := json.Marshal(AgentSay{Text: "which one?"})
	if strings.Contains(string(b), "asks") {
		t.Errorf("an answer without a question carries asks: %s", b)
	}
	b, _ = json.Marshal(AgentSay{Text: "which one?", Asks: &AgentAsks{Question: "Which web?", Choices: []string{"web1", "web2"}}})
	if !strings.Contains(string(b), `"asks":{"question":"Which web?","choices":["web1","web2"]}`) {
		t.Errorf("%s", b)
	}
}

func TestDiscoverJSONWithoutDiscover(t *testing.T) {
	register(Plugin{Agent: func(AgentIn) AgentOut { return AgentOut{} }})
	raw := DiscoverJSON([]byte(`{}`))
	var ans struct {
		Objects []Object `json:"objects"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil || ans.Objects == nil || len(ans.Objects) != 0 {
		t.Fatalf("%+v %v", ans, err)
	}
	if !strings.Contains(string(raw), `"objects":[]`) {
		t.Fatalf("an empty list, not null: %s", raw)
	}
	// Without an agent either, the refusal stands.
	register(Plugin{})
	var bad struct {
		Error Error `json:"error"`
	}
	if err := json.Unmarshal(DiscoverJSON([]byte(`{}`)), &bad); err != nil || bad.Error.Code != "no_discover" {
		t.Fatalf("%+v %v", bad, err)
	}
}
