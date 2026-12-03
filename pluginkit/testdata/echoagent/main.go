// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command echoagent is a test fixture of the kit: a plugin that only provides an agent, echoing
// the last person's text, with no Discover.
package main

import pk "github.com/rbferreira/epiak/pluginkit"

func init() {
	pk.Register(pk.Plugin{
		Describe:  describe,
		Agent:     turn,
		AgentInfo: &pk.AgentInfo{Name: "Echo", Suggestions: map[string][]string{pk.LangEN: {"Say something"}}},
	})
}

func main() {}

func describe() pk.Description {
	return pk.Description{Name: "echoagent", Version: "1.0.0", Title: "Echo agent"}
}

func turn(in pk.AgentIn) pk.AgentOut {
	last := ""
	for _, t := range in.History {
		if t.Role == pk.TurnPerson {
			last = t.Text
		}
	}
	if last == "bad" {
		return pk.AgentOut{}
	}
	return pk.AgentOut{Say: &pk.AgentSay{Text: "echo: " + last}}
}
