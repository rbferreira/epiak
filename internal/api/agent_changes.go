// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/mcp"
)

// Spec 113: the changes to Epiak an agent may ask for. Each is an acting tool of the MCP server,
// offered only to a role its route allows (On demand is the host's page's, an administrator's), and
// none runs on the agent's word: the loop shows it to the person in the words Describe gives, and
// Act makes it once the person approves it, as that person, through the same route as a screen.

// changing lists them, with whether only an administrator may make it.
var changing = []struct {
	name      string
	adminOnly bool
}{
	{"start_maintenance", false},
	{"end_maintenance", false},
	{"acknowledge_incident", false},
	{"set_on_demand", true},
}

// changesNote opens the description of a tool that changes Epiak, so a plugin that does not read
// Tool.Changes still knows what calling it does.
const changesNote = "This changes Epiak, so it does not happen when you call it: Epiak shows the change to the person, who approves or declines it, and your step ends there; the next step's history says how it went. Call it only when the person asked for this change, with the arguments they gave. "

// maxNote is the most of a maintenance window's note an agent may write.
const maxNote = 200

// mayChange says whether this person may have the agent make the change called name.
func mayChange(p agentloop.Person, name string) bool {
	for _, c := range changing {
		if c.name != name {
			continue
		}
		switch p.Role {
		case agentapi.RoleAdmin:
			return true
		case agentapi.RoleOperator:
			return !c.adminOnly
		}
	}
	return false
}

// changeTools are the changes offered to this person.
func changeTools(p agentloop.Person) []agentapi.Tool {
	var out []agentapi.Tool
	for _, c := range changing {
		tool, ok := mcp.Find(c.name)
		if !ok || !tool.Writes || !mayChange(p, c.name) {
			continue
		}
		schema, _ := json.Marshal(tool.Schema())
		out = append(out, agentapi.Tool{Name: tool.Name, What: changesNote + tool.Description, Args: schema, Changes: true})
	}
	return out
}

// changeArgs reads a change's arguments, one JSON object, in the one form both Describe and Act
// use, so what the person approves is exactly what is made: names trimmed, and a maintenance note
// on one line, or none when it is not text.
func changeArgs(args json.RawMessage) (map[string]any, error) {
	in := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil || in == nil {
			return nil, errors.New("the arguments are not one JSON object")
		}
	}
	for _, k := range []string{"object", "host"} {
		if v, ok := in[k].(string); ok {
			in[k] = strings.TrimSpace(v)
		}
	}
	if note, ok := in["reason"].(string); ok && strings.TrimSpace(note) != "" {
		in["reason"] = strings.Join(strings.Fields(note), " ")
	} else {
		delete(in, "reason")
	}
	return in, nil
}

// Describe checks a change and says it as the card shows it, in the person's language. What it reads
// to check it (a host, a window, an incident) it reads from the stores directly: the person may read
// all of it, and nothing here is shown but the sentence.
func (t *AgentTools) Describe(ctx context.Context, p agentloop.Person, name string, args json.RawMessage) (string, error) {
	if !mayChange(p, name) {
		return "", errors.New("this change is not among those allowed to this person")
	}
	in, err := changeArgs(args)
	if err != nil {
		return "", err
	}
	a, lang := t.API, p.Language
	say := func(code string, params map[string]any) string { return t.Words.Message(lang, code, params) }
	switch name {
	case "start_maintenance":
		object, _ := in["object"].(string)
		what, err := t.objectName(ctx, lang, object)
		if err != nil {
			return "", err
		}
		minutes, ok := wholeNumber(in["minutes"])
		if !ok || minutes < 1 || minutes > 10080 {
			return "", errors.New("minutes must be a whole number from 1 to 10080")
		}
		params := map[string]any{"what": what, "duration": duration(minutes)}
		note, _ := in["reason"].(string)
		if note == "" {
			return say("agent_change_start_maintenance", params), nil
		}
		if len(note) > maxNote {
			return "", fmt.Errorf("the reason is over %d bytes", maxNote)
		}
		params["note"] = note
		return say("agent_change_start_maintenance_note", params), nil
	case "end_maintenance":
		id, ok := wholeNumber(in["id"])
		if !ok || id < 1 {
			return "", errors.New("id must be the window's number, as list_maintenance gives it")
		}
		w, err := a.Windows.Get(ctx, id)
		if err != nil {
			return "", errors.New("there is no maintenance window with that number")
		}
		if w.Kind != "once" && w.Kind != "switch" {
			return "", errors.New("this is a recurring window: it is changed in Epiak's screens, not here")
		}
		if now := a.Clock.Now(); !w.Active(now, a.Windows.Location()) {
			return "", errors.New("this window is not running now: there is nothing to end")
		}
		what, err := t.objectName(ctx, lang, w.Object)
		if err != nil {
			what = w.Object
		}
		return say("agent_change_end_maintenance", map[string]any{"what": what, "id": id}), nil
	case "acknowledge_incident":
		id, ok := wholeNumber(in["id"])
		if !ok || id < 1 {
			return "", errors.New("id must be the incident's number")
		}
		d, err := incident.Get(ctx, a.DB, id)
		if err != nil {
			return "", errors.New("there is no incident with that number")
		}
		if d.State == "resolved" {
			return "", errors.New("this incident is resolved: there is nothing to take")
		}
		if d.AcknowledgedBy != nil && *d.AcknowledgedBy == p.Name {
			return "", errors.New("this person has already taken this incident")
		}
		return say("agent_change_acknowledge_incident", map[string]any{"id": id, "name": d.RootName}), nil
	case "set_on_demand":
		host, _ := in["host"].(string)
		on, ok := in["on"].(bool)
		if !ok {
			return "", errors.New("on must be true or false")
		}
		h, err := a.Inventory.GetHost(ctx, host)
		if err != nil {
			return "", errors.New("there is no host with that name")
		}
		if h.StoppedNormal == on {
			return "", fmt.Errorf("the host %s is already in that state (On demand: %v): nothing to change", h.Name, on)
		}
		if on {
			return say("agent_change_on_demand_on", map[string]any{"host": h.Name}), nil
		}
		return say("agent_change_on_demand_off", map[string]any{"host": h.Name}), nil
	}
	return "", errors.New("this change is not among those allowed to this person")
}

// objectName is a maintenance object as a person names it ("the host web1"), once it is known to
// exist.
func (t *AgentTools) objectName(ctx context.Context, lang, key string) (string, error) {
	kind, id, _ := strings.Cut(key, ":")
	switch kind {
	case "host":
		h, err := t.API.Inventory.GetHost(ctx, id)
		if err != nil {
			return "", errors.New("there is no host with that name")
		}
		return t.Words.Message(lang, "agent_change_object_host", map[string]any{"name": h.Name}), nil
	case "check":
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			break
		}
		c, err := t.API.Inventory.GetCheck(ctx, n)
		if err != nil {
			return "", errors.New("there is no check with that number")
		}
		return t.Words.Message(lang, "agent_change_object_check", map[string]any{"name": c.Name}), nil
	}
	return "", errors.New("object must be host:<name> or check:<number>, as list_hosts and list_checks give them")
}

// Act makes an approved change as the person, read-write and never as a session: the route checks
// the role again, and its audit entry names the person and the agent.
func (t *AgentTools) Act(ctx context.Context, p agentloop.Person, name string, args json.RawMessage) (string, string, []agentloop.Ref, error) {
	if !mayChange(p, name) {
		return "", "", nil, errors.New("this change is not among those allowed to this person")
	}
	in, err := changeArgs(args)
	if err != nil {
		return "", "", nil, err
	}
	agent := "agent"
	if t.API.Agent != nil {
		if b, ok := t.API.Agent.Agent(ctx); ok {
			agent = b.Name()
		}
	}
	principal := auth.Principal{User: auth.User{ID: p.ID, Username: p.Name, Role: roleFor(p.Role), Language: p.Language},
		TokenID: agentPrincipalID, TokenName: agent, Scope: auth.ScopeReadWrite}
	ctx = mcp.WithLanguage(withPrincipal(ctx, principal), p.Language)
	body, err := t.MCP.RunActing(ctx, name, in)
	if err != nil {
		return "", "", nil, err
	}
	found, _ := mcp.Refs(body)
	refs := make([]agentloop.Ref, len(found))
	for i, f := range found {
		refs[i] = agentloop.Ref{Ref: f.Ref, To: f.To}
	}
	return string(body), t.Words.Message(p.Language, "agent_change_done", nil), refs, nil
}

// wholeNumber reads a JSON number, or a string of digits, that is whole.
func wholeNumber(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		if x == float64(int64(x)) {
			return int64(x), true
		}
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// duration says minutes the way both languages read them: "45 min", "2 h", "1 h 30 min".
func duration(minutes int64) string {
	h, m := minutes/60, minutes%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d min", m)
	case m == 0:
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}
