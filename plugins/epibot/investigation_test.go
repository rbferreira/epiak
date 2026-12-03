// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
)

// investigationIn is one move of a session on incident 15: one command has run on web1, and the
// access allows a repair that a person approves.
func investigationIn(mode string) pluginkit.AgentIn {
	return pluginkit.AgentIn{V: pluginkit.AgentVersion, Place: pluginkit.PlaceInvestigation, Lang: pluginkit.LangEN,
		Person: pluginkit.AgentPerson{Name: "ana", Role: pluginkit.RoleOperator},
		Allowed: pluginkit.AgentAllowed{Tools: []pluginkit.AgentTool{},
			Hosts: []pluginkit.AgentHost{{Name: "web1", Mode: mode}}, StepsLeft: 14},
		Subject: pluginkit.AgentSubject{Incident: 15, Host: "web1"},
		Context: fenced("incident 15: the check on port 80 of web1 is failing"),
		History: []pluginkit.AgentTurn{{Role: pluginkit.TurnCommand, Host: "web1",
			Command: "systemctl status nginx --no-pager", Ran: true, Exit: 3, Output: fenced("nginx.service - failed")}}}
}

// The investigation's instructions were Epiak's own (internal/ai) until spec 109 moved them here
// word for word; they now live only in this plugin. The test holds what Epiak's rules lean on: the
// turn sends exactly the constant, and the constant still tells the model what the classification
// expects of it.
func TestTheInvestigationSendsItsInstructions(t *testing.T) {
	in := investigationIn(pluginkit.ModeRepairAsk)
	if s := turn(in).AskModel.System; s != investigationInstructions+" Answer in English." {
		t.Errorf("the turn does not send the instructions:\n%s", s)
	}
	// What a person reads is written in their language.
	in.Lang = pluginkit.LangPTBR
	if s := turn(in).AskModel.System; !strings.HasSuffix(s, " Answer in Brazilian Portuguese.") {
		t.Errorf("the language is not the person's: %q", s[max(0, len(s)-60):])
	}
	for _, want := range []string{
		"You are helping an on-call engineer during an incident on a Linux host.",
		repairParagraph,
		"Epiak classifies every command by its own rules",
	} {
		if !strings.Contains(investigationInstructions, want) {
			t.Errorf("the instructions no longer say: %q", want)
		}
	}
}

func TestTheFirstCallOfAnInvestigationAsksTheModel(t *testing.T) {
	out := turn(investigationIn(pluginkit.ModeRepairAsk))
	if out.AskModel == nil {
		t.Fatalf("%+v", out)
	}
	for _, want := range []string{"# Incident 15 on the host web1", "incident 15: the check on port 80", "# Mode",
		"a person approves it before anything changes.", "# Steps so far (1 of at most 15)", "## Step 1",
		"Command: systemctl status nginx --no-pager", "Ran: exit code 3.", "Output:", "nginx.service - failed",
		"Ask for the next command, or give your finding."} {
		if !strings.Contains(out.AskModel.User, want) {
			t.Errorf("the user message does not carry %q:\n%s", want, out.AskModel.User)
		}
	}
	var schema map[string]any
	if err := json.Unmarshal(out.AskModel.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	req, _ := schema["required"].([]any)
	var names []string
	for _, r := range req {
		name, _ := r.(string)
		names = append(names, name)
	}
	if strings.Join(names, ",") != "action,command,reason,problem,evidence,fix,repair,expect,risk" {
		t.Fatalf("the schema is not the investigation's: %s", out.AskModel.Schema)
	}
	props, _ := schema["properties"].(map[string]any)
	action, _ := props["action"].(map[string]any)
	enum, _ := action["enum"].([]any)
	if len(enum) != 2 || enum[0] != "run" || enum[1] != "finding" {
		t.Fatalf("action: %v", enum)
	}
	repair, _ := props["repair"].(map[string]any)
	items, _ := repair["items"].(map[string]any)
	fields, _ := items["required"].([]any)
	if len(fields) != 2 || fields[0] != "command" || fields[1] != "what" {
		t.Fatalf("repair: %v", fields)
	}
}

func TestEveryStepIsHandedOnWithItsOutcome(t *testing.T) {
	in := investigationIn(pluginkit.ModeRepairAsk)
	in.Allowed.StepsLeft = 12
	in.History = append(in.History,
		pluginkit.AgentTurn{Role: pluginkit.TurnCommand, Host: "web1", Command: "systemctl restart nginx",
			Refused: "only commands that read run during the diagnosis. (rule not_reading)"},
		pluginkit.AgentTurn{Role: pluginkit.TurnCommand, Host: "web1", Command: "ping -c 3 192.0.2.1",
			Ran: true, Exit: -1, Output: fenced("3 packets transmitted")})
	u := turn(in).AskModel.User
	for _, want := range []string{"# Steps so far (3 of at most 15)", "## Step 2",
		"Epiak refused it: only commands that read run during the diagnosis. (rule not_reading)",
		"## Step 3", "Ran: it did not end within the time allowed.", "3 packets transmitted"} {
		if !strings.Contains(u, want) {
			t.Errorf("the user message does not carry %q:\n%s", want, u)
		}
	}
}

func TestTheModeIsSaidInTheInstructionsOwnWords(t *testing.T) {
	for mode, want := range map[string]string{
		pluginkit.ModeDiagnose:   "diagnose only: the user has no sudo, nothing on the host may change",
		pluginkit.ModeRepairAsk:  "a person approves it before anything changes.",
		pluginkit.ModeRepairAuto: "may run without a person.",
	} {
		if u := turn(investigationIn(mode)).AskModel.User; !strings.Contains(u, want) {
			t.Errorf("%s: %s", mode, u)
		}
	}
}

func TestTheLastMoveAsksForTheFinding(t *testing.T) {
	in := investigationIn(pluginkit.ModeRepairAsk)
	in.Allowed.StepsLeft = 0
	u := turn(in).AskModel.User
	if !strings.Contains(u, "No more commands will run: give your finding now, with action \"finding\".") {
		t.Errorf("%s", u)
	}
	out := turn(answered(in, `{"action":"run","command":"uptime","reason":"look"}`, 1))
	if out.AskModel == nil || !strings.Contains(out.AskModel.User, `no more commands run: "action" must be "finding"`) {
		t.Fatalf("a command after the last: %+v", out)
	}
}

func TestEachMoveBecomesTheRightAnswer(t *testing.T) {
	for _, c := range []struct{ name, mode, reply, kind string }{
		{"a command", pluginkit.ModeRepairAsk,
			`{"action":"run","command":"journalctl -u nginx -n 50 --no-pager","reason":"see why it failed"}`, "run"},
		{"a finding with a repair", pluginkit.ModeRepairAsk, canned(t, "investigation-finding.json"), "propose"},
		{"a finding where only diagnosis is allowed", pluginkit.ModeDiagnose, canned(t, "investigation-finding.json"), "say"},
		{"a finding without a repair", pluginkit.ModeRepairAsk,
			`{"action":"finding","problem":"the disk is full","fix":"remove old snapshots","reason":"the output shows it"}`, "say"},
		{"nothing more to learn", pluginkit.ModeRepairAsk,
			`{"action":"finding","problem":"","reason":"nothing else can be read here"}`, "end"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := turn(answered(investigationIn(c.mode), c.reply, 1))
			if kindOf(out) != c.kind {
				t.Fatalf("%s, got %+v", c.kind, out)
			}
			switch c.kind {
			case "run":
				if out.Run.Host != "web1" || out.Run.Command != "journalctl -u nginx -n 50 --no-pager" || out.Run.Reason != "see why it failed" {
					t.Errorf("%+v", out.Run)
				}
			case "propose":
				p := out.Propose
				if p.Host != "web1" || !strings.Contains(p.Problem, "nginx is in the failed state") || len(p.Commands) != 3 ||
					p.Commands[1].Command != "sudo systemctl start nginx" || len(p.Evidence) != 2 || p.Evidence[0] != 1 || p.Evidence[1] != 2 ||
					p.Expect != "nginx is active and port 80 answers." || p.Risk == "" {
					t.Errorf("%+v", p)
				}
			case "say":
				s := out.Say
				if c.mode == pluginkit.ModeDiagnose {
					if !strings.Contains(s.Conclusion, "nginx is in the failed state") ||
						s.CheckFirst != "Restore the certificate the configuration names, then start the unit." {
						t.Errorf("%+v", s)
					}
				} else if s.Conclusion != "the disk is full" || s.CheckFirst != "remove old snapshots" {
					t.Errorf("%+v", s)
				}
			case "end":
				if out.End.Reason != "nothing else can be read here" {
					t.Errorf("%+v", out.End)
				}
			}
		})
	}
}

func TestEachRefusalOfAnInvestigationIsAskedAgain(t *testing.T) {
	for _, c := range []struct{ name, reply, want string }{
		{"a run without a command", `{"action":"run","command":"","reason":"look"}`, `"command" must hold one command line`},
		{"an action that is not one of the two", `{"action":"delete"}`, `"action" must be "run" or "finding"`},
		{"a finding with nothing said", `{"action":"finding","problem":"","reason":""}`, `"problem" must say what is wrong`},
		{"an answer that is not JSON", "look at the disk of web1", "the answer is not one JSON object"},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := investigationIn(pluginkit.ModeRepairAsk)
			first := turn(in)
			out := turn(answered(in, c.reply, 1))
			if out.AskModel == nil || !strings.Contains(out.AskModel.User, c.want) {
				t.Fatalf("the retry does not say %q: %+v", c.want, out)
			}
			if out.AskModel.System != first.AskModel.System {
				t.Error("the instructions changed on the retry")
			}
		})
	}
}

func TestAnInvestigationNeverRunsACommandForAnObserver(t *testing.T) {
	in := investigationIn(pluginkit.ModeRepairAsk)
	in.Person.Role = pluginkit.RoleObserver
	reply := `{"action":"run","command":"uptime","reason":"look"}`
	if out := turn(answered(in, reply, 1)); out.Run != nil || out.AskModel == nil ||
		!strings.Contains(out.AskModel.User, "this person is an observer") {
		t.Fatalf("first try: %+v", out)
	}
	if out := turn(answered(in, reply, 2)); out.Run != nil || out.Say == nil {
		t.Fatalf("last try: %+v", out)
	}
}

func TestAnInvestigationWithNoHostAsksForNoCommand(t *testing.T) {
	in := investigationIn(pluginkit.ModeRepairAsk)
	in.Allowed.Hosts = nil
	in.Subject.Host = ""
	out := turn(answered(in, `{"action":"run","command":"uptime","reason":"look"}`, 1))
	if out.Run != nil || out.AskModel == nil || !strings.Contains(out.AskModel.User, "no host is allowed here") {
		t.Fatalf("%+v", out)
	}
	// The finding still stands, and proposes nothing on a host that was not given.
	finding := turn(answered(in, canned(t, "investigation-finding.json"), 1))
	if finding.Propose != nil || finding.Say == nil {
		t.Fatalf("%+v", finding)
	}
}

func TestTheLastTryOfAnInvestigationEndsWithAPlainSentence(t *testing.T) {
	for lang, want := range map[string]string{
		pluginkit.LangEN:   "I could not work out a next step. Try asking in another way.",
		pluginkit.LangPTBR: "Não consegui definir o próximo passo. Tente perguntar de outra forma.",
	} {
		in := investigationIn(pluginkit.ModeRepairAsk)
		in.Lang = lang
		out := turn(answered(in, "look at the disk of web1", 2))
		if out.Say == nil || out.Say.Text != want || out.AskModel != nil {
			t.Errorf("%s: %+v", lang, out)
		}
	}
}
