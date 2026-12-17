// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package actions is the catalogue of what Epiak can do: one action for each route of the API, with
// its arguments, what it does in both languages and its risk (spec 114, ADR-0023). An agent finds
// and asks for actions here; what each one may reach is still checked by its route.
package actions

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// sources.json is what the sources say of each route: run `go run ./tools/actioncatalog >
// internal/actions/sources.json` after changing one. written.json is written by a person: the
// sentences, the words people ask with, and the risk.
var (
	//go:embed sources.json
	sourcesJSON []byte
	//go:embed written.json
	writtenJSON []byte
	//go:embed takes.json
	takesJSON []byte
	//go:embed labels.json
	labelsJSON []byte
)

// Risk is who decides that an action runs (ADR-0023).
type Risk string

const (
	Read   Risk = "read"   // at once: it changes nothing
	Own    Risk = "own"    // at once, with Undo: the person's own preferences
	Change Risk = "change" // on a card
	Alone  Risk = "alone"  // on its own card, in the interface only
)

// Field is one field of an action's JSON body, with its Go type.
type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Action is one thing Epiak can do.
type Action struct {
	Name        string   `json:"action"` // the method and the path: "PATCH /checks/{id}"
	Risk        Risk     `json:"risk"`
	EN          string   `json:"en"`
	PT          string   `json:"pt"`
	Words       []string `json:"words"`                  // what people type to ask for it, in both languages
	Secret      []string `json:"secret,omitempty"`       // the fields only a person fills
	NeedsSecret bool     `json:"needs_secret,omitempty"` // it cannot be done without them
	MakesSecret bool     `json:"makes_secret,omitempty"` // its answer is shown to the person, never to the agent
	Object      *Object  `json:"object,omitempty"`       // how its object is read, where no GET of its path exists
	// Whole says that a field left out of an edit is not left as it is, though its type could say so:
	// what the object has now is sent with it.
	Whole bool `json:"whole,omitempty"`
	// Calls, for a pair, are the actions it calls: what one person calls one thing and takes two
	// calls (accept a rewrite, then confirm it). Pairs are written in internal/plans, named here.
	Calls []string `json:"calls,omitempty"`

	Query   []string          `json:"-"`
	takes   map[string]string // what an argument accepts, by name (takes.json)
	Fields  []Field           `json:"-"`
	IfMatch bool              `json:"-"` // needs the version of what it changes
}

// Object is the reading that holds an action's object when the API has no GET of the object's own
// path: a list, and the field of its objects that equals the last argument of the action's path.
type Object struct {
	Get string `json:"get"` // "GET /me/charts"
	By  string `json:"by"`  // "id"
}

// Takes is what an argument accepts, in words a model reads: the values, the unit, what true does. ""
// when its name says it all.
func (a Action) Takes(name string) string { return a.takes[name] }

// IsPair says whether a is a pair, not a route.
func (a Action) IsPair() bool { return len(a.Calls) > 0 }

// Method and Path are the two halves of the name.
func (a Action) Method() string { m, _, _ := strings.Cut(a.Name, " "); return m }
func (a Action) Path() string   { _, p, _ := strings.Cut(a.Name, " "); return p }

// ObjectPath is the path of the object an action works on, its path up to its last argument:
// "/knowledge/{id}/confirm" works on "/knowledge/{id}". It is "" for a path without arguments.
func (a Action) ObjectPath() string {
	p := a.Path()
	i := strings.LastIndex(p, "}")
	if i < 0 {
		return ""
	}
	return p[:i+1]
}

// Reading is how the object of a is read before it is shown and before it is changed: the GET of
// its object path (By empty: the answer is the object), else its Object. ok is false when there
// is neither.
func (a Action) Reading() (Object, bool) {
	p := a.ObjectPath()
	if p == "" && (a.Method() == "PATCH" || a.Method() == "PUT") {
		p = a.Path() // there is one of it: the settings
	}
	if p == "" {
		return Object{}, false
	}
	if a.Object != nil {
		return *a.Object, true
	}
	if _, ok := Get("GET " + p); ok {
		return Object{Get: "GET " + p}, true
	}
	return Object{}, false
}

// Args are the names of the arguments in an action's path, in order.
func (a Action) Args() []string {
	var out []string
	for part := range strings.SplitSeq(a.Path(), "/") {
		if name, ok := strings.CutPrefix(part, "{"); ok {
			out = append(out, strings.TrimSuffix(strings.TrimSuffix(name, "}"), "..."))
		}
	}
	return out
}

// Refused is an action the agent never gets, with the reason.
type Refused struct {
	Name string `json:"action"`
	Why  string `json:"why"`
}

type catalogue struct {
	actions []Action
	pairs   []Action
	byName  map[string]int
	never   []Refused
	err     error
}

// writtenPair is a pair as written.json has it: its body fields are written, not generated.
type writtenPair struct {
	Action
	Fields []Field `json:"fields"`
}

var load = sync.OnceValue(func() catalogue {
	var written struct {
		Never   []Refused     `json:"never"`
		Pairs   []writtenPair `json:"pairs"`
		Actions []Action      `json:"actions"`
	}
	var sources []struct {
		Method  string   `json:"method"`
		Path    string   `json:"path"`
		Query   []string `json:"query"`
		Fields  []Field  `json:"fields"`
		IfMatch bool     `json:"if_match"`
	}
	if err := json.Unmarshal(writtenJSON, &written); err != nil {
		return catalogue{err: err}
	}
	if err := json.Unmarshal(sourcesJSON, &sources); err != nil {
		return catalogue{err: err}
	}
	c := catalogue{actions: written.Actions, never: written.Never, byName: map[string]int{}}
	for i, a := range c.actions {
		c.byName[a.Name] = i
	}
	for _, p := range written.Pairs {
		p.Action.Fields = p.Fields
		c.pairs = append(c.pairs, p.Action)
	}
	var takes map[string]map[string]string
	if err := json.Unmarshal(takesJSON, &takes); err != nil {
		return catalogue{err: fmt.Errorf("actions: takes.json: %w", err)}
	}
	for i := range c.actions {
		c.actions[i].takes = takes[c.actions[i].Name]
	}
	for _, s := range sources {
		if i, ok := c.byName[s.Method+" "+s.Path]; ok {
			c.actions[i].Query, c.actions[i].Fields, c.actions[i].IfMatch = s.Query, s.Fields, s.IfMatch
		}
	}
	return c
})

// All is every action an agent may be given, by path.
func All() []Action { return slices.Clone(load().actions) }

// Pairs are the pairs, which Find finds beside the actions and Get does not return.
func Pairs() []Action { return slices.Clone(load().pairs) }

// Sentence is what an action or a pair does, in the catalogue's words and the language ("pt-BR", else
// English); "" for a name that is neither.
func Sentence(name, lang string) string {
	a, ok := Get(name)
	if !ok {
		i := slices.IndexFunc(load().pairs, func(p Action) bool { return p.Name == name })
		if i < 0 {
			return ""
		}
		a = load().pairs[i]
	}
	if lang == "pt-BR" {
		return a.PT
	}
	return a.EN
}

// labels are the names of the fields as the interface's card has them (plan.field.* of its catalogues,
// whose test keeps the two the same), for the places the server writes itself.
var labels = sync.OnceValue(func() map[string]struct{ EN, PT string } {
	var out map[string]struct{ EN, PT string }
	if err := json.Unmarshal(labelsJSON, &out); err != nil {
		panic("actions: labels.json: " + err.Error()) // embedded, and read by a test
	}
	return out
})

// Label is a field as a person reads it, in the language; the field itself when it has no name.
func Label(field, lang string) string {
	l, ok := labels()[field]
	switch {
	case !ok:
		return field
	case lang == "pt-BR":
		return l.PT
	}
	return l.EN
}

// Never is what no agent is given, with why.
func Never() []Refused { return slices.Clone(load().never) }

// Get returns an action by its name.
func Get(name string) (Action, bool) {
	c := load()
	i, ok := c.byName[name]
	if !ok {
		return Action{}, false
	}
	return c.actions[i], true
}
