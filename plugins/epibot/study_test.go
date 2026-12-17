// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/pluginkit"
)

const material = `{"hosts":[{"subject":"host:nas1","name":"nas1","source":{"kind":"host","ref":"nas1","day":"2026-12-01"}}]}`

func studyIn(lang string) pluginkit.AgentIn {
	return pluginkit.AgentIn{V: pluginkit.AgentVersion, Place: pluginkit.PlaceStudy, Lang: lang,
		Person: pluginkit.AgentPerson{Name: "Epiak", Role: pluginkit.RoleObserver},
		Study: &pluginkit.AgentStudy{Kind: "night", Material: fenced(material), Guidance: "Leave the lab hosts out.",
			MaxOps: 40, MaxPerSubject: 10, MaxText: 300}}
}

// The first call asks the model with the instructions, the guidance, the language, the schema and the
// material, fenced as Epiak gave it; the instructions stay short.
func TestStudyAsksTheModel(t *testing.T) {
	out := turn(studyIn(pluginkit.LangPTBR))
	a := out.AskModel
	if a == nil {
		t.Fatalf("%+v", out)
	}
	for _, want := range []string{"one thing", "never tells anybody what to do", "no operations", "At most 40 operations, 10 notes a subject, 300 characters",
		"Leave the lab hosts out.", "Brazilian Portuguese", fenceOpen} {
		if !strings.Contains(a.System, want) {
			t.Errorf("the instructions lack %q", want)
		}
	}
	if !strings.Contains(a.User, fenced(material)) || !strings.Contains(a.User, "since the last night") {
		t.Errorf("the material: %q", a.User)
	}
	// About four characters a token in English: under 900 tokens.
	if n := len(studySystem(studyIn(pluginkit.LangEN))); n > 3400 {
		t.Errorf("the instructions are %d bytes", n)
	}
	var schema map[string]any
	if err := json.Unmarshal(a.Schema, &schema); err != nil || schema["required"].([]any)[0] != "ops" {
		t.Errorf("the schema: %s %v", a.Schema, err)
	}
	general := studyIn(pluginkit.LangEN)
	general.Study.Kind = "general"
	if u := turn(general).AskModel.User; !strings.Contains(u, "last 90 days") {
		t.Errorf("a general study: %q", u)
	}
}

// The model's operations come back as the study answer; fields an operation does not use are left
// out, a text is one line.
func TestStudyAnswer(t *testing.T) {
	text := "Here they are:\n```json\n" + `{"ops": [{"do": "add", "note": 0, "notes": [], "subject": "host:nas1", "kind": "pattern",
		"text": "nas1's backup fails\non Sunday nights", "every_s": 604800, "sources": [{"kind": "incident", "ref": "4", "day": "2026-12-06"}]},
		{"do": "Archive", "note": 7, "notes": [], "subject": "", "kind": "", "text": "", "every_s": 0, "sources": []}]}` + "\n```"
	out := turn(answered(studyIn(pluginkit.LangEN), text, 1))
	if out.Study == nil || len(out.Study.Ops) != 2 {
		t.Fatalf("%+v", out)
	}
	add, arch := out.Study.Ops[0], out.Study.Ops[1]
	if add.Text != "nas1's backup fails on Sunday nights" || add.EveryS != 604800 || add.Notes != nil || add.Sources[0].Ref != "4" {
		t.Errorf("add: %+v", add)
	}
	if arch.Do != "archive" || arch.Note != 7 || arch.Sources != nil {
		t.Errorf("archive: %+v", arch)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), `"notes"`) || strings.Contains(string(b), `"say"`) {
		t.Errorf("the answer: %s", b)
	}
	if out := turn(answered(studyIn(pluginkit.LangEN), `{"ops": []}`, 1)); out.Study == nil || len(out.Study.Ops) != 0 {
		t.Errorf("nothing to learn: %+v", out)
	}
}

// Prose, 41 operations, an unknown operation or no "ops" are asked again once, saying what was wrong;
// after the second answer the turn ends, which Epiak counts as a group it could not use. A model
// that could not be reached ends it too: a study never says anything to a person.
func TestStudyRetriesOnceThenEnds(t *testing.T) {
	many := make([]string, 41)
	for i := range many {
		many[i] = fmt.Sprintf(`{"do":"archive","note":%d}`, i+1)
	}
	for name, c := range map[string]struct{ text, says string }{
		"prose":    {"Nothing new tonight, the backups ran fine.", "not one JSON object"},
		"41":       {`{"ops":[` + strings.Join(many, ",") + `]}`, "holds 41 operations; at most 40"},
		"unknown":  {`{"ops":[{"do":"forget","note":1}]}`, `"do" must be add, join, correct or archive`},
		"no ops":   {`{"notes":[]}`, `"ops" is missing`},
		"null ops": {`{"ops":null}`, `"ops" is missing`},
	} {
		in := studyIn(pluginkit.LangEN)
		again := turn(answered(in, c.text, 1))
		if again.AskModel == nil || !strings.Contains(again.AskModel.User, c.says) || !strings.Contains(again.AskModel.User, fenced(material)) {
			t.Errorf("%s: %+v", name, again)
			continue
		}
		if last := turn(answered(in, c.text, 2)); last.End == nil || last.End.Reason == "" {
			t.Errorf("%s, the second time: %+v", name, last)
		}
	}
	in := studyIn(pluginkit.LangEN)
	in.Model = &pluginkit.AgentModelReply{Error: "provider down"}
	if out := turn(in); out.End == nil {
		t.Errorf("a model that could not be reached: %+v", out)
	}
}
