// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
)

// Spec 113, end to end: an administrator asks, the agent asks for the change, the card waits, the
// approval makes it through the host's own route, as the administrator, and the audit names both.
func TestAChangeIsMadeOnlyOnceThePersonApprovesIt(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := e.as("admin")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "gpu1", "address": "192.0.2.10"}), 201, "")
	e.agent.turn(true, func(n int, in agentapi.In) agentapi.Out {
		if n == 1 {
			return agentapi.Out{Consult: &agentapi.Consult{Tool: "set_on_demand", Args: json.RawMessage(`{"host":"gpu1","on":true}`)}}
		}
		return agentapi.Out{Say: &agentapi.Say{Text: "gpu1 is On demand"}}
	})
	r := admin.do("POST", "/conversations", map[string]any{"text": "mark gpu1 on demand"})
	e.expect(r, 201, "")
	id := r.body["id"]
	view := e.settled(admin, id)
	if got := entryRoles(view); got != "person,tool" {
		t.Fatalf("entries %s: %s", got, view.raw)
	}
	card := view.body["entries"].([]any)[1].(map[string]any)["body"].(map[string]any)
	if card["change"] != "waiting" || !strings.HasPrefix(card["what"].(string), "Mark gpu1 On demand") || card["args"] != nil {
		t.Errorf("the card: %v", card)
	}
	if h := admin.do("GET", "/hosts/gpu1", nil); h.body["stopped_normal"] != false {
		t.Fatalf("changed before the approval: %v", h.body["stopped_normal"])
	}
	offered := e.agent.ins[0].Allowed.Tools
	if i := slices.IndexFunc(offered, func(t agentapi.Tool) bool { return t.Name == "set_on_demand" }); i < 0 || !offered[i].Changes ||
		!strings.HasPrefix(offered[i].What, "This changes Epiak") {
		t.Errorf("offered %v", offered)
	}

	e.expect(admin.do("POST", fmt.Sprintf("/conversations/%v/proposals/2/approve", id), nil), 202, "")
	view = e.settled(admin, id)
	if got := entryRoles(view); got != "person,tool,agent" {
		t.Fatalf("entries %s: %s", got, view.raw)
	}
	card = view.body["entries"].([]any)[1].(map[string]any)["body"].(map[string]any)
	if card["change"] != "done" || card["ok"] != true || card["summary"] != "Done." {
		t.Errorf("the card after: %v", card)
	}
	if h := admin.do("GET", "/hosts/gpu1", nil); h.body["stopped_normal"] != true {
		t.Errorf("not On demand after the approval: %v", h.body["stopped_normal"])
	}
	au := admin.do("GET", "/audit?action=host.update", nil)
	if len(au.list) != 1 {
		t.Fatalf("audit: %v", au.list)
	}
	if got := au.list[0].(map[string]any); got["actor_name"] != "admin (Epibot)" || got["actor_kind"] != "user" {
		t.Errorf("the audit entry: %v", got)
	}
	e.expect(admin.do("POST", fmt.Sprintf("/conversations/%v/proposals/2/approve", id), nil), 409, "change_not_waiting")
	var tokens int
	if err := e.api.DB.Read().QueryRow(`SELECT COUNT(*) FROM api_tokens`).Scan(&tokens); err != nil || tokens != 0 {
		t.Errorf("%d tokens after an agent's change, %v", tokens, err)
	}
}

// What each role is offered, and that a change is checked before any card and refused to a role
// its route would refuse.
func TestAgentChangesByRoleAndChecked(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := e.as("admin")
	e.expect(admin.do("POST", "/hosts", map[string]any{"name": "gpu1", "address": "192.0.2.10"}), 201, "")
	tools := NewAgentTools(e.api, i18nWords{})
	ctx := context.Background()
	observer := agentloop.Person{ID: 1, Name: "admin", Role: agentapi.RoleObserver, Language: "en"}
	operator := agentloop.Person{ID: 1, Name: "admin", Role: agentapi.RoleOperator, Language: "en"}
	owner := agentloop.Person{ID: 1, Name: "admin", Role: agentapi.RoleAdmin, Language: "en"}
	changes := func(p agentloop.Person) []string {
		var out []string
		for _, t := range tools.List(p) {
			if t.Changes {
				out = append(out, t.Name)
			}
		}
		return out
	}
	if got := changes(observer); len(got) != 0 {
		t.Errorf("an observer is offered %v", got)
	}
	if got := strings.Join(changes(operator), ","); got != "start_maintenance,end_maintenance,acknowledge_incident" {
		t.Errorf("an operator is offered %s", got)
	}
	if got := strings.Join(changes(owner), ","); got != "start_maintenance,end_maintenance,acknowledge_incident,set_on_demand" {
		t.Errorf("an administrator is offered %s", got)
	}

	inc := e.openIncident()
	for _, c := range []struct {
		p    agentloop.Person
		name string
		args string
		want string // the sentence's code, or "" for a refusal
	}{
		{owner, "set_on_demand", `{"host":"gpu1","on":true}`, "agent_change_on_demand_on"},
		{owner, "set_on_demand", `{"host":"gpu1","on":false}`, ""}, // already so
		{owner, "set_on_demand", `{"host":"nope","on":true}`, ""},
		{owner, "set_on_demand", `{"host":"gpu1"}`, ""},
		{operator, "set_on_demand", `{"host":"gpu1","on":true}`, ""},
		{observer, "start_maintenance", `{"object":"host:gpu1","minutes":30}`, ""},
		{operator, "start_maintenance", `{"object":"host:gpu1","minutes":120}`, "agent_change_start_maintenance"},
		{operator, "start_maintenance", `{"object":"host:gpu1","minutes":120,"reason":"kernel update"}`, "agent_change_start_maintenance_note"},
		{operator, "start_maintenance", `{"object":"host:gpu1","minutes":120,"reason":"` + strings.Repeat("x", 201) + `"}`, ""},
		{operator, "start_maintenance", `{"object":"host:gpu1","minutes":0}`, ""},
		{operator, "start_maintenance", `{"object":"host:gpu1","minutes":10081}`, ""},
		{operator, "start_maintenance", `{"object":"host:nope","minutes":30}`, ""},
		{operator, "start_maintenance", `{"object":"gpu1","minutes":30}`, ""},
		{operator, "start_maintenance", `{"object":"check:424242","minutes":30}`, ""},
		{operator, "acknowledge_incident", fmt.Sprintf(`{"id":%d}`, inc), "agent_change_acknowledge_incident"},
		{operator, "acknowledge_incident", `{"id":424242}`, ""},
		{operator, "end_maintenance", `{"id":424242}`, ""},
		{operator, "list_incidents", `{}`, ""}, // a read tool is no change
		{operator, "start_maintenance", `[1]`, ""},
	} {
		got, err := tools.Describe(ctx, c.p, c.name, json.RawMessage(c.args))
		if c.want == "" && err == nil {
			t.Errorf("%s %s as %s: shown as %q", c.name, c.args, c.p.Role, got)
		}
		if c.want != "" && (err != nil || got != c.want) {
			t.Errorf("%s %s as %s: %q, %v", c.name, c.args, c.p.Role, got, err)
		}
	}

	// A one-time window can be ended; a recurring one is changed in the screens.
	w := admin.do("POST", "/maintenance", map[string]any{"object": "host:gpu1", "kind": "once",
		"starts_at": e.clock.Now().Format("2006-01-02T15:04:05Z"), "ends_at": e.clock.Now().Add(3600e9).Format("2006-01-02T15:04:05Z")})
	e.expect(w, 201, "")
	if got, err := tools.Describe(ctx, operator, "end_maintenance", json.RawMessage(fmt.Sprintf(`{"id":%v}`, w.body["id"]))); err != nil || got != "agent_change_end_maintenance" {
		t.Errorf("ending a one-time window: %q %v", got, err)
	}

	// Act refuses what the role may not have, and makes what it may, as that person.
	if _, _, _, err := tools.Act(ctx, operator, "set_on_demand", json.RawMessage(`{"host":"gpu1","on":true}`)); err == nil {
		t.Error("an operator marked a host On demand")
	}
	if _, _, _, err := tools.Act(ctx, operator, "list_incidents", json.RawMessage(`{}`)); err == nil {
		t.Error("a read tool ran as a change")
	}
	result, summary, refs, err := tools.Act(ctx, owner, "set_on_demand", json.RawMessage(`{"host":"gpu1","on":true}`))
	if err != nil || !strings.Contains(result, `"stopped_normal":true`) || summary != "agent_change_done" || len(refs) == 0 {
		t.Errorf("act: %s %s %v %v", result, summary, refs, err)
	}
	if h := admin.do("GET", "/hosts/gpu1", nil); h.body["stopped_normal"] != true {
		t.Errorf("not On demand: %v", h.body["stopped_normal"])
	}
}

// The note the card shows is the note the window keeps: on one line, and none when it is no text.
func TestAChangeIsMadeWithTheArgumentsTheCardShows(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"{\"object\":\" host:a \",\"minutes\":5,\"reason\":\"kernel\\n  update\\t now\"}", "map[minutes:5 object:host:a reason:kernel update now]"},
		{`{"object":"host:a","minutes":5,"reason":7}`, "map[minutes:5 object:host:a]"},
		{`{"object":"host:a","minutes":5,"reason":"   "}`, "map[minutes:5 object:host:a]"},
		{`{"host":" gpu1 ","on":true}`, "map[host:gpu1 on:true]"},
	} {
		in, err := changeArgs(json.RawMessage(c.raw))
		if got := fmt.Sprint(in); err != nil || got != c.want {
			t.Errorf("%s: %s %v", c.raw, got, err)
		}
	}
	for _, raw := range []string{`[1]`, `null`, `"x"`} {
		if _, err := changeArgs(json.RawMessage(raw)); err == nil {
			t.Errorf("%s was read as arguments", raw)
		}
	}
}

func TestDurationReadsInBothLanguages(t *testing.T) {
	for m, want := range map[int64]string{1: "1 min", 45: "45 min", 60: "1 h", 90: "1 h 30 min", 10080: "168 h"} {
		if got := duration(m); got != want {
			t.Errorf("%d: %q, want %q", m, got, want)
		}
	}
}
