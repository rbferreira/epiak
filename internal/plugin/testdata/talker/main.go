// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command talker is a test fixture: a plugin that provides an agent and answers a turn by a
// scripted rule, read from the last person's text (spec 109).
package main

import (
	"strings"
	"time"

	pk "github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pk.Register(pk.Plugin{
		Describe: describe,
		Agent:    turn,
		AgentInfo: &pk.AgentInfo{
			Name: "Talker",
			Suggestions: map[string][]string{
				pk.LangEN:   {"Check the web1 alert", "What happened to pve1 this week?"},
				pk.LangPTBR: {"Veja o alerta de web1", "O que houve com pve1 esta semana?"},
			},
		},
	})
}

func main() {}

func describe() pk.Description {
	return pk.Description{Name: "talker", Version: "1.0.0", Title: "Test agent"}
}

func turn(in pk.AgentIn) pk.AgentOut {
	if in.Model != nil {
		return pk.AgentOut{Say: &pk.AgentSay{Text: in.Model.Text}}
	}
	last := ""
	for _, t := range in.History {
		if t.Role == pk.TurnPerson {
			last = t.Text
		}
	}
	switch {
	case strings.Contains(last, "model"):
		return pk.AgentOut{AskModel: &pk.AgentAskModel{System: "you are a test", User: last}}
	case strings.Contains(last, "big"):
		return pk.AgentOut{Say: &pk.AgentSay{Text: strings.Repeat("x", 300<<10)}}
	case strings.Contains(last, "nap"):
		time.Sleep(time.Minute) // the call's time limit ends it
		return pk.AgentOut{Say: &pk.AgentSay{Text: "slept a whole minute"}}
	case strings.Contains(last, "sleep"):
		n := 0
		for {
			n++
		}
	case strings.Contains(last, "fetch"):
		if _, err := pk.Get("https://example.com/", nil); err != nil {
			return pk.AgentOut{Say: &pk.AgentSay{Text: "refused: " + err.Error()}}
		}
		return pk.AgentOut{Say: &pk.AgentSay{Text: "fetched"}}
	case strings.Contains(last, "consult"):
		return pk.AgentOut{Consult: &pk.AgentConsult{Tool: "incidents", Args: []byte(`{"host":"web1"}`)}}
	case strings.Contains(last, "run"):
		return pk.AgentOut{Run: &pk.AgentRun{Host: "web1", Command: "df -h", Reason: "look at the disk"}}
	case strings.Contains(last, "propose"):
		return pk.AgentOut{Propose: &pk.AgentPropose{Host: "web1", Problem: "the disk is full",
			Commands: []pk.AgentProposedCommand{{Command: "systemctl restart nginx", What: "restart the web server"}},
			Expect:   "the check recovers", Risk: "a moment without the web server"}}
	case strings.Contains(last, "end"):
		return pk.AgentOut{End: &pk.AgentEnd{Reason: "nothing more to do"}}
	}
	return pk.AgentOut{Say: &pk.AgentSay{Text: "echo: " + last}}
}
