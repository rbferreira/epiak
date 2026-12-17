// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/mcp"
	"github.com/rbferreira/epiak/internal/plans"
)

// Spec 114: the two tools that reach everything Epiak can do. find_action finds the actions of the
// catalogue a question asks for, and the screens; do_action asks for one, which is read at once or
// becomes a plan. They take the place of spec 113's four changing tools, which stay on MCP.

// maxFound is the most actions find_action gives, and maxWhole how many of them, the best, say what
// each argument accepts: the others only name theirs.
const (
	maxFound = 8
	maxWhole = 4
)

// maxReading is the most of a reading do_action hands the plugin: the rest is cut, saying so.
const maxReading = 16 << 10

var findActionArgs = json.RawMessage(`{"type":"object","properties":{"words":{"type":"string","description":"what the person asked for, in their words"}},"required":["words"],"additionalProperties":false}`)

var doActionArgs = json.RawMessage(`{"type":"object","properties":{` +
	`"action":{"type":"string","description":"the action's name as find_action gives it, as \"PATCH /checks/{id}\" or \"accept_rewrites\""},` +
	`"args":{"type":"object","description":"its arguments by name: the path's, the query's and the body's together"},` +
	`"items":{"type":"array","items":{"type":"object"},"description":"for several objects: each one's arguments, over args"},` +
	`"for_each":{"type":"object","properties":{"action":{"type":"string"},"args":{"type":"object"},"as":{"type":"object","additionalProperties":{"type":"string"}}},"required":["action"],"description":"or every object of a reading: as maps an argument of the action to a field of each object"},` +
	`"note":{"type":"string","description":"one line the person reads on the card"}},` +
	`"required":["action"],"additionalProperties":false}`)

const findActionWhat = "Finds what Epiak can do for what the person asked: at most 8 actions, each with what it does, " +
	"its risk and its arguments, and the screens where a person does it. Call it before saying Epiak cannot do something, " +
	"and before do_action."

const doActionWhat = "Asks Epiak to do one kind of action, found with find_action. A reading of one object is answered at once. " +
	"Anything else becomes a plan: one kind of action on one or many objects (items, or for_each over a reading). " +
	"A plan that only reads or changes the person's own things runs at once; any other waits for the person on a card " +
	"and your step ends there. The next step's history says how it went. Never fill a field the person types: leave it out."

// agentTools are the two tools of spec 114.
func agentTools() []agentapi.Tool {
	return []agentapi.Tool{
		{Name: agentloop.ToolFindAction, What: findActionWhat, Args: findActionArgs},
		{Name: agentloop.ToolDoAction, What: doActionWhat, Args: doActionArgs},
	}
}

// planPersonOf is a person of the conversation as plans knows them.
func planPersonOf(p agentloop.Person) plans.Person {
	return plans.Person{ID: p.ID, Name: p.Name, Role: string(roleFor(p.Role)), Language: p.Language}
}

// agentName is the agent plugin's name, for the audit log.
func (t *AgentTools) agentName(ctx context.Context) string {
	if t.API.Agent != nil {
		if b, ok := t.API.Agent.Agent(ctx); ok {
			return b.Name()
		}
	}
	return "agent"
}

// findAction answers find_action: the actions this person's role may ask for, then the screens.
func (t *AgentTools) findAction(p agentloop.Person, args json.RawMessage) (string, string, error) {
	var in struct {
		Words string `json:"words"`
	}
	if err := strictJSON(args, &in); err != nil || strings.TrimSpace(in.Words) == "" {
		return "", "", errors.New("give words: what the person asked for, in their words")
	}
	role := string(roleFor(p.Role))
	caller := t.API.PlanCaller()
	may := func(a actions.Action) bool {
		calls := []string{a.Name}
		if a.IsPair() {
			calls = a.Calls
		}
		for _, c := range calls {
			m, path, _ := strings.Cut(c, " ")
			if !caller.Allows(role, m, path) {
				return false
			}
		}
		return true
	}
	type argument struct {
		Name string `json:"name"`
		In   string `json:"in,omitempty"`
		Is   string `json:"is,omitempty"`
	}
	type found struct {
		Action    string     `json:"action"`
		Does      string     `json:"does"`
		Risk      string     `json:"risk"`
		Arguments []argument `json:"arguments"`
	}
	type screen struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	out := struct {
		Actions []found  `json:"actions"`
		Screens []screen `json:"screens"`
		Note    string   `json:"note,omitempty"`
	}{Actions: []found{}, Screens: []screen{}}
	for i, a := range actions.Find(in.Words, may, maxFound) {
		f := found{Action: a.Name, Does: a.EN, Risk: string(a.Risk), Arguments: []argument{}}
		if p.Language == agentapi.LangPTBR {
			f.Does = a.PT
		}
		for _, name := range a.Args() {
			f.Arguments = append(f.Arguments, argument{Name: name, In: "path", Is: "the object's id or name, as a reading gives it"})
		}
		for _, name := range a.Query {
			f.Arguments = append(f.Arguments, argument{Name: name, In: "query", Is: says("text", a.Takes(name))})
		}
		for _, field := range a.Fields {
			is := says(typeWords(field.Type), a.Takes(field.Name))
			if slices.Contains(a.Secret, field.Name) {
				is = "the person types it on the card: leave it out"
			}
			f.Arguments = append(f.Arguments, argument{Name: field.Name, In: "body", Is: is})
		}
		if i >= maxWhole {
			for j := range f.Arguments {
				f.Arguments[j] = argument{Name: f.Arguments[j].Name}
			}
		}
		out.Actions = append(out.Actions, f)
	}
	for _, s := range actions.FindScreens(in.Words, func(s actions.Screen) bool { return s.Sees(role) }, 4) {
		name := s.EN
		if p.Language == agentapi.LangPTBR {
			name = s.PT
		}
		out.Screens = append(out.Screens, screen{Path: s.Path, Name: name})
	}
	if len(out.Actions) == 0 {
		out.Note = "nothing matched these words: try other words, in either language, before telling the person Epiak cannot do it"
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", "", err
	}
	summary := t.Words.Message(p.Language, "agent_summary_found", map[string]any{"n": len(out.Actions)})
	return string(body), summary, nil
}

// says joins an argument's type and what it accepts.
func says(is, takes string) string {
	if takes == "" {
		return is
	}
	return is + ": " + takes
}

// typeWords says a Go type of the catalogue in words a model reads.
func typeWords(t string) string {
	t = strings.TrimPrefix(t, "*")
	if inner, ok := strings.CutPrefix(t, "optional["); ok {
		t = strings.TrimPrefix(strings.TrimSuffix(inner, "]"), "*")
	}
	switch t {
	case "string":
		return "text"
	case "int", "int64":
		return "a whole number"
	case "float64":
		return "a number"
	case "bool":
		return "true or false"
	case "[]string":
		return "a list of text"
	case "[]int", "[]int64":
		return "a list of whole numbers"
	case "time.Time":
		return "a time, as 2026-01-31T09:00:00Z"
	case "map[string]string":
		return "an object of text values"
	case "auth.Role":
		return "a role: viewer, operator or admin"
	}
	if strings.HasPrefix(t, "[]") {
		return "a list of objects, as the reading of the same thing gives them"
	}
	return "an object, as the reading of the same thing gives it"
}

// strictJSON reads one JSON object, refusing a field it does not know.
func strictJSON(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Do runs do_action for a conversation: a reading of one object at once, else a plan, started at
// once when it needs nobody's approval. plan is the plan's number, 0 for a reading. An error is
// a sentence for the plugin: what to do instead.
func (t *AgentTools) Do(ctx context.Context, p agentloop.Person, conversationID int64, args json.RawMessage) (string, string, []agentloop.Ref, int64, error) {
	if t.API.Plans == nil {
		return "", "", nil, 0, errors.New("this Epiak does not make plans")
	}
	var in struct {
		Action  string           `json:"action"`
		Args    map[string]any   `json:"args"`
		Items   []map[string]any `json:"items"`
		ForEach *struct {
			Action string            `json:"action"`
			Args   map[string]any    `json:"args"`
			As     map[string]string `json:"as"`
		} `json:"for_each"`
		Note string `json:"note"`
	}
	if err := strictJSON(args, &in); err != nil {
		return "", "", nil, 0, fmt.Errorf("the arguments are not what do_action takes (action, args, items, for_each, note): %w", err)
	}
	ask := plans.Ask{Action: strings.TrimSpace(in.Action), Args: in.Args, Items: in.Items, Note: in.Note, Agent: t.agentName(ctx)}
	if in.ForEach != nil {
		ask.ForEach = &plans.Each{Action: in.ForEach.Action, Args: in.ForEach.Args, As: in.ForEach.As}
	}
	who := planPersonOf(p)
	if plans.AtOnce(ask.Action) && (len(ask.Items) > 0 || ask.ForEach != nil) { // a plan would do it and show nobody what it read
		return "", "", nil, 0, errors.New("read one object at a time, or with the reading that lists them all")
	}
	if plans.AtOnce(ask.Action) {
		result, summary, refs, err := t.read(ctx, who, ask)
		return result, summary, refs, 0, err
	}
	pl, err := t.API.Plans.Build(ctx, who, conversationID, ask)
	if err != nil {
		return "", "", nil, 0, forAgent(err)
	}
	if (pl.Risk == actions.Read || pl.Risk == actions.Own) && len(pl.Secrets) == 0 {
		if err := t.API.Plans.Start(ctx, who, pl.ID); err != nil {
			return "", "", nil, 0, forAgent(err)
		}
	}
	t.API.publish(PlanEvent, map[string]int64{"id": pl.ID})
	words := fmt.Sprintf("plan %d made: %s on %d objects.", pl.ID, pl.Action, len(pl.Items))
	return words, t.Words.Message(p.Language, "agent_summary_plan", nil), nil, pl.ID, nil
}

// read reads one object for the plugin, cut to maxReading.
func (t *AgentTools) read(ctx context.Context, who plans.Person, ask plans.Ask) (string, string, []agentloop.Ref, error) {
	status, answer, err := t.API.Plans.Read(ctx, who, ask)
	if err != nil {
		return "", "", nil, forAgent(err)
	}
	if status >= http.StatusBadRequest {
		short, _ := agentapi.Cut(string(answer), 600)
		return "", "", nil, fmt.Errorf("the reading answered %d: %s", status, short)
	}
	found, n := mcp.Refs(answer)
	refs := make([]agentloop.Ref, len(found))
	for i, f := range found {
		refs[i] = agentloop.Ref{Ref: f.Ref, To: f.To}
	}
	result := string(answer)
	if len(result) > maxReading {
		result, _ = agentapi.Cut(result, maxReading)
		result += "\n[cut at 16 KB: the rest was not given. Ask for less: one object, or a reading's filters.]"
	}
	return result, t.summary(who.Language, n), refs, nil
}

// summary says how much a reading found, in the person's language.
func (t *AgentTools) summary(lang string, n int) string {
	switch {
	case n == 0:
		return t.Words.Message(lang, "agent_summary_none", nil)
	case n == 1:
		return t.Words.Message(lang, "agent_summary_one", nil)
	case n > 1:
		return t.Words.Message(lang, "agent_summary_many", map[string]any{"n": n})
	}
	return t.Words.Message(lang, "agent_summary_read", nil)
}

// forAgent turns an error of plans into the sentence the plugin reads: a refusal's own, else one
// that says nothing of Epiak's insides.
func forAgent(err error) error {
	var refusal *plans.Refusal
	switch {
	case errors.As(err, &refusal):
		return errors.New(refusal.Reason)
	case errors.Is(err, plans.ErrForbidden):
		return errors.New("this person's role does not allow it: tell them who may")
	case errors.Is(err, plans.ErrNotFound):
		return errors.New("there is no such plan")
	}
	return errors.New("it could not be done just now: say so to the person, and do not try again in this step")
}
