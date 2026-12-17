// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestAsksIsHeldToItsLimits: a question needs its words and one to six choices of one line.
func TestAsksIsHeldToItsLimits(t *testing.T) {
	for _, raw := range []string{
		`{"say":{"text":"x","asks":{"question":"","choices":["a"]}}}`,
		`{"say":{"text":"x","asks":{"question":"q","choices":[]}}}`,
		`{"say":{"text":"x","asks":{"question":"q","choices":["a","b","c","d","e","f","g"]}}}`,
		`{"say":{"text":"x","asks":{"question":"q","choices":["a\nb"]}}}`,
		`{"say":{"text":"x","asks":{"question":"q","choices":["` + strings.Repeat("a", MaxChoiceLen+1) + `"]}}}`,
	} {
		if _, err := ParseOut([]byte(raw)); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}

// TestParseOutAcceptsEachKind: every answer of the contract, in its smallest and its full form.
func TestParseOutAcceptsEachKind(t *testing.T) {
	for name, c := range map[string]struct {
		raw  string
		want Out
	}{
		"ask_model minimal": {raw: `{"ask_model":{"user":"What is wrong with web1?"}}`,
			want: Out{AskModel: &AskModel{User: "What is wrong with web1?"}}},
		"ask_model full": {raw: `{"ask_model":{"system":"You are Epibot.","user":"Diagnose web1.","schema":{"type":"object"}}}`,
			want: Out{AskModel: &AskModel{System: "You are Epibot.", User: "Diagnose web1.", Schema: json.RawMessage(`{"type":"object"}`)}}},
		"say minimal": {raw: `{"say":{"text":"The disk of web1 is full."}}`,
			want: Out{Say: &Say{Text: "The disk of web1 is full."}}},
		"say with a conclusion alone": {raw: `{"say":{"conclusion":"The disk of web1 filled up."}}`,
			want: Out{Say: &Say{Conclusion: "The disk of web1 filled up."}}},
		"say full": {raw: `{"say":{"text":"Old snapshots took the disk.","conclusion":"The disk of web1 filled up.","check_first":"Look at the disk chart.","facts":[{"ref":"incident:15","text":"web1 went down at 10:02."},{"ref":"chart:web1/disk","text":"the disk reached 97%."}]}}`,
			want: Out{Say: &Say{Text: "Old snapshots took the disk.", Conclusion: "The disk of web1 filled up.", CheckFirst: "Look at the disk chart.",
				Facts: []Fact{{Ref: "incident:15", Text: "web1 went down at 10:02."}, {Ref: "chart:web1/disk", Text: "the disk reached 97%."}}}}},
		"consult minimal": {raw: `{"consult":{"tool":"incidents"}}`,
			want: Out{Consult: &Consult{Tool: "incidents"}}},
		"consult full": {raw: `{"consult":{"tool":"incidents","args":{"host":"web1"}}}`,
			want: Out{Consult: &Consult{Tool: "incidents", Args: json.RawMessage(`{"host":"web1"}`)}}},
		"run minimal": {raw: `{"run":{"host":"web1","command":"df -h"}}`,
			want: Out{Run: &Run{Host: "web1", Command: "df -h"}}},
		"run full": {raw: `{"run":{"host":"web1","command":"df -h","reason":"see which disk filled up"}}`,
			want: Out{Run: &Run{Host: "web1", Command: "df -h", Reason: "see which disk filled up"}}},
		"propose minimal": {raw: `{"propose":{"host":"web1","commands":[{"command":"systemctl restart nginx"}]}}`,
			want: Out{Propose: &Propose{Host: "web1", Commands: []ProposedCommand{{Command: "systemctl restart nginx"}}}}},
		"propose full": {raw: `{"propose":{"host":"web1","problem":"nginx is not running","evidence":[1,2],"commands":[{"command":"systemctl restart nginx","what":"start the service"},{"command":"systemctl status nginx","what":"see that it stayed up"}],"expect":"the check of web1 passes again","risk":"a brief gap while it starts"}}`,
			want: Out{Propose: &Propose{Host: "web1", Problem: "nginx is not running", Evidence: []int{1, 2},
				Commands: []ProposedCommand{{Command: "systemctl restart nginx", What: "start the service"}, {Command: "systemctl status nginx", What: "see that it stayed up"}},
				Expect:   "the check of web1 passes again", Risk: "a brief gap while it starts"}}},
		"say with a question": {raw: `{"say":{"text":"Which web?","asks":{"question":"Which one did you mean?","choices":["web1","web2"]}}}`,
			want: Out{Say: &Say{Text: "Which web?", Asks: &Asks{Question: "Which one did you mean?", Choices: []string{"web1", "web2"}}}}},
		"end minimal": {raw: `{"end":{}}`,
			want: Out{End: &End{}}},
		"end full": {raw: `{"end":{"reason":"Nothing left to check."}}`,
			want: Out{End: &End{Reason: "Nothing left to check."}}},
	} {
		got, err := ParseOut([]byte(c.raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// TestParseOutTrimsEveryText: no text reaches Epiak with the white space a model left around it.
func TestParseOutTrimsEveryText(t *testing.T) {
	for name, c := range map[string]struct {
		raw  string
		want Out
	}{
		"say": {raw: `{"say":{"text":"  hello  ","conclusion":"  the disk is full  ","check_first":"  look at the chart  ","facts":[{"ref":"  incident:15  ","text":"  web1 is down  "}]}}`,
			want: Out{Say: &Say{Text: "hello", Conclusion: "the disk is full", CheckFirst: "look at the chart", Facts: []Fact{{Ref: "incident:15", Text: "web1 is down"}}}}},
		"ask_model": {raw: `{"ask_model":{"system":"  be Epibot  ","user":"  diagnose web1  "}}`,
			want: Out{AskModel: &AskModel{System: "be Epibot", User: "diagnose web1"}}},
		"consult": {raw: `{"consult":{"tool":"  incidents  "}}`,
			want: Out{Consult: &Consult{Tool: "incidents"}}},
		"run": {raw: `{"run":{"host":"  web1  ","command":"  df -h  ","reason":"  see the disk  "}}`,
			want: Out{Run: &Run{Host: "web1", Command: "df -h", Reason: "see the disk"}}},
		"propose": {raw: `{"propose":{"host":"  web1  ","problem":"  nginx is down  ","commands":[{"command":"  systemctl restart nginx  ","what":"  start it  "}],"expect":"  the check passes  ","risk":"  a brief gap  "}}`,
			want: Out{Propose: &Propose{Host: "web1", Problem: "nginx is down", Commands: []ProposedCommand{{Command: "systemctl restart nginx", What: "start it"}}, Expect: "the check passes", Risk: "a brief gap"}}},
		"end": {raw: `{"end":{"reason":"  done  "}}`,
			want: Out{End: &End{Reason: "done"}}},
	} {
		got, err := ParseOut([]byte(c.raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// TestParseOutRefuses: every refusal of the contract, with the error a caller tests.
func TestParseOutRefuses(t *testing.T) {
	manyFacts := `{"say":{"text":"hi","facts":[` + strings.Repeat(`{"ref":"incident:15","text":"a fact"},`, MaxFacts) + `{"ref":"incident:15","text":"a fact"}]}}`
	manyCommands := `{"propose":{"host":"web1","commands":[` + strings.Repeat(`{"command":"uptime"},`, MaxCommandsInProposal) + `{"command":"uptime"}]}}`
	for name, c := range map[string]struct {
		raw  string
		want error
	}{
		"over the size limit": {raw: strings.Repeat(" ", MaxOutBytes+1),
			want: ErrTooLarge},
		"nothing": {raw: "",
			want: ErrNotJSON},
		"white space": {raw: "   ",
			want: ErrNotJSON},
		"null": {raw: "null",
			want: ErrNotJSON},
		"an array": {raw: "[]",
			want: ErrNotJSON},
		"a string": {raw: `"say"`,
			want: ErrNotJSON},
		"a number": {raw: "42",
			want: ErrNotJSON},
		"a broken object": {raw: `{"say":`,
			want: ErrNotJSON},
		"a second document": {raw: `{"end":{}} {}`,
			want: ErrNotJSON},
		"text after the object": {raw: `{"end":{}} x`,
			want: ErrNotJSON},
		"a kind that is not an object": {raw: `{"say":"hi"}`,
			want: ErrNotJSON},
		"a text that is not a string": {raw: `{"say":{"text":42}}`,
			want: ErrNotJSON},
		"an unknown top-level key": {raw: `{"say":{"text":"hi"},"colour":"red"}`,
			want: ErrUnknownField},
		"an unknown key inside a kind": {raw: `{"say":{"text":"hi","colour":"red"}}`,
			want: ErrUnknownField},
		"a consultation's arguments over their limit": {raw: `{"consult":{"tool":"list_incidents","args":{"q":"` + strings.Repeat("a", MaxConsultArgs) + `"}}}`,
			want: ErrTooLong},
		"no answer": {raw: "{}",
			want: ErrNoAnswer},
		"a null kind": {raw: `{"say":null}`,
			want: ErrNoAnswer},
		"two answers": {raw: `{"say":{"text":"hi"},"end":{}}`,
			want: ErrSeveralAnswers},
		"three answers": {raw: `{"consult":{"tool":"incidents"},"run":{"host":"web1","command":"df -h"},"end":{}}`,
			want: ErrSeveralAnswers},
		"say with nothing": {raw: `{"say":{}}`,
			want: ErrEmpty},
		"say with a blank text": {raw: `{"say":{"text":"   "}}`,
			want: ErrEmpty},
		"ask_model without a user": {raw: `{"ask_model":{"system":"be Epibot"}}`,
			want: ErrEmpty},
		"consult without a tool": {raw: `{"consult":{"tool":"  "}}`,
			want: ErrEmpty},
		"run without a host": {raw: `{"run":{"host":"","command":"df -h"}}`,
			want: ErrEmpty},
		"run without a command": {raw: `{"run":{"host":"web1","command":"  "}}`,
			want: ErrEmpty},
		"propose without a host": {raw: `{"propose":{"host":" ","commands":[{"command":"systemctl restart nginx"}]}}`,
			want: ErrEmpty},
		"propose without commands": {raw: `{"propose":{"host":"web1"}}`,
			want: ErrEmpty},
		"propose with an empty list": {raw: `{"propose":{"host":"web1","commands":[]}}`,
			want: ErrEmpty},
		"propose with a blank command": {raw: `{"propose":{"host":"web1","commands":[{"command":"  "}]}}`,
			want: ErrEmpty},
		"a fact without text": {raw: `{"say":{"text":"hi","facts":[{"ref":"incident:15","text":" "}]}}`,
			want: ErrEmpty},
		"a command with a newline": {raw: `{"run":{"host":"web1","command":"df -h\nuptime"}}`,
			want: ErrBadCommand},
		"a command with a NUL": {raw: `{"run":{"host":"web1","command":"df\u0000 -h"}}`,
			want: ErrBadCommand},
		"a proposed command on two lines": {raw: `{"propose":{"host":"web1","commands":[{"command":"systemctl stop nginx\nsystemctl start nginx"}]}}`,
			want: ErrBadCommand},
		"too many facts": {raw: manyFacts,
			want: ErrTooMany},
		"too many commands": {raw: manyCommands,
			want: ErrTooMany},
	} {
		if _, err := ParseOut([]byte(c.raw)); !errors.Is(err, c.want) {
			t.Errorf("%s: err %v, want %v", name, err, c.want)
		}
	}
}

// TestParseOutHoldsEachTextLimit: a text exactly at its limit is read, one byte over is refused.
func TestParseOutHoldsEachTextLimit(t *testing.T) {
	for name, c := range map[string]struct {
		max   int
		build func(string) string
	}{
		"say.text": {max: MaxSayText,
			build: func(s string) string { return `{"say":{"text":"` + s + `"}}` }},
		"say.conclusion": {max: MaxConclusion,
			build: func(s string) string { return `{"say":{"conclusion":"` + s + `"}}` }},
		"say.check_first": {max: MaxCheckFirst,
			build: func(s string) string { return `{"say":{"text":"hi","check_first":"` + s + `"}}` }},
		"fact.text": {max: MaxFactText,
			build: func(s string) string {
				return `{"say":{"text":"hi","facts":[{"ref":"incident:15","text":"` + s + `"}]}}`
			}},
		"run.reason": {max: MaxReason,
			build: func(s string) string { return `{"run":{"host":"web1","command":"df -h","reason":"` + s + `"}}` }},
		"run.command": {max: MaxCommandLen,
			build: func(s string) string { return `{"run":{"host":"web1","command":"` + s + `"}}` }},
		"end.reason": {max: MaxReason,
			build: func(s string) string { return `{"end":{"reason":"` + s + `"}}` }},
		"propose.problem": {max: MaxReason,
			build: func(s string) string {
				return `{"propose":{"host":"web1","problem":"` + s + `","commands":[{"command":"uptime"}]}}`
			}},
		"propose.expect": {max: MaxReason,
			build: func(s string) string {
				return `{"propose":{"host":"web1","commands":[{"command":"uptime"}],"expect":"` + s + `"}}`
			}},
		"propose.risk": {max: MaxReason,
			build: func(s string) string {
				return `{"propose":{"host":"web1","commands":[{"command":"uptime"}],"risk":"` + s + `"}}`
			}},
		"propose.command": {max: MaxCommandLen,
			build: func(s string) string { return `{"propose":{"host":"web1","commands":[{"command":"` + s + `"}]}}` }},
		"propose.what": {max: MaxReason,
			build: func(s string) string {
				return `{"propose":{"host":"web1","commands":[{"command":"uptime","what":"` + s + `"}]}}`
			}},
	} {
		if _, err := ParseOut([]byte(c.build(strings.Repeat("a", c.max)))); err != nil {
			t.Errorf("%s: %d bytes refused: %v", name, c.max, err)
		}
		if _, err := ParseOut([]byte(c.build(strings.Repeat("a", c.max+1)))); !errors.Is(err, ErrTooLong) {
			t.Errorf("%s: %d bytes: err %v, want ErrTooLong", name, c.max+1, err)
		}
	}
}

// TestParseOutHoldsTheDocumentSizeLimit: the whole document is bounded, whatever it holds. The
// padding sits in the schema of a question to the model, which has no limit of its own.
func TestParseOutHoldsTheDocumentSizeLimit(t *testing.T) {
	head, tail := `{"ask_model":{"user":"what is wrong?","schema":{"pad":"`, `"}}}`
	n := MaxOutBytes - len(head) - len(tail)
	if _, err := ParseOut([]byte(head + strings.Repeat("a", n) + tail)); err != nil {
		t.Errorf("a document of exactly MaxOutBytes: %v", err)
	}
	if _, err := ParseOut([]byte(head + strings.Repeat("a", n+1) + tail)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a document one byte over MaxOutBytes: err %v, want ErrTooLarge", err)
	}
}

// TestParseOutTakesAModelPromptAtItsLimit: the document's limit leaves room for the longest prompt
// a plugin may send to the model.
func TestParseOutTakesAModelPromptAtItsLimit(t *testing.T) {
	raw := `{"ask_model":{"user":"` + strings.Repeat("a", MaxModelPrompt) + `"}}`
	if _, err := ParseOut([]byte(raw)); err != nil {
		t.Errorf("a prompt at its limit: %v", err)
	}
	raw = `{"ask_model":{"user":"` + strings.Repeat("a", MaxModelPrompt+1) + `"}}`
	if _, err := ParseOut([]byte(raw)); !errors.Is(err, ErrTooLong) {
		t.Errorf("a prompt one byte over: err %v, want ErrTooLong", err)
	}
}

// TestClipTextHoldsTheModelPromptLimit: the limit itself, which no whole document can reach.
func TestClipTextHoldsTheModelPromptLimit(t *testing.T) {
	at := strings.Repeat("a", MaxModelPrompt)
	got, err := clipText("  "+at+"  ", MaxModelPrompt)
	if err != nil || got != at {
		t.Errorf("at the limit: %d bytes, err %v", len(got), err)
	}
	if _, err := clipText(at+"a", MaxModelPrompt); !errors.Is(err, ErrTooLong) {
		t.Errorf("one byte over: err %v, want ErrTooLong", err)
	}
}

// TestParseOutAcceptsTheMostFactsAndCommands: the counts themselves are allowed.
func TestParseOutAcceptsTheMostFactsAndCommands(t *testing.T) {
	facts := make([]string, MaxFacts)
	for i := range facts {
		facts[i] = `{"ref":"incident:15","text":"a fact"}`
	}
	out, err := ParseOut([]byte(`{"say":{"text":"hi","facts":[` + strings.Join(facts, ",") + `]}}`))
	if err != nil || len(out.Say.Facts) != MaxFacts {
		t.Errorf("%d facts: %d read, err %v", MaxFacts, len(out.Say.Facts), err)
	}
	commands := make([]string, MaxCommandsInProposal)
	for i := range commands {
		commands[i] = `{"command":"uptime","what":"see the load"}`
	}
	out, err = ParseOut([]byte(`{"propose":{"host":"web1","commands":[` + strings.Join(commands, ",") + `]}}`))
	if err != nil || len(out.Propose.Commands) != MaxCommandsInProposal {
		t.Errorf("%d commands: %d read, err %v", MaxCommandsInProposal, len(out.Propose.Commands), err)
	}
}

// TestParseOutDoesNotJudgeACommandOrATool: what a command would do, and whether this person may
// use a tool, is decided by Epiak elsewhere; the contract only reads them.
func TestParseOutDoesNotJudgeACommandOrATool(t *testing.T) {
	out, err := ParseOut([]byte(`{"run":{"host":"web1","command":"systemctl restart nginx"}}`))
	if err != nil || out.Run.Command != "systemctl restart nginx" {
		t.Errorf("a command that changes the host: %+v, err %v", out.Run, err)
	}
	out, err = ParseOut([]byte(`{"consult":{"tool":"a_tool_epiak_never_gave","args":{}}}`))
	if err != nil || out.Consult.Tool != "a_tool_epiak_never_gave" {
		t.Errorf("a tool nobody allowed: %+v, err %v", out.Consult, err)
	}
}
