// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/actions"
)

// A pair is what a person calls one thing and takes two calls, written here and never made up by
// the agent (ADR-0023): its items are made by build and each runs through run.
type pair struct {
	calls []string // the catalogue's actions it calls: the role must allow every one
	build func(ctx context.Context, s *Service, p Person, a Ask) ([]Item, error)
	run   func(ctx context.Context, s *Service, p Person, pl Plan, it Item) (string, *Detail)
}

// Pairs are the pairs by name.
var pairs = map[string]pair{
	"accept_rewrites": {
		calls: []string{rewriteAccept, knowledgeConfirm},
		build: buildAcceptRewrites,
		run:   runAcceptRewrite,
	},
}

// pairRisk is the risk written for a pair in the catalogue, the one actions' tests keep at or above
// its calls'; a pair not written there asks for the most.
func pairRisk(name string) actions.Risk {
	for _, p := range actions.Pairs() {
		if p.Name == name {
			return p.Risk
		}
	}
	return actions.Alone
}

const (
	knowledgeRewrite = "POST /knowledge/{id}/rewrite"
	rewriteAccept    = "POST /knowledge/{id}/rewrite/accept"
	knowledgeConfirm = "POST /knowledge/{id}/confirm"
	knowledgeGet     = "GET /knowledge/{id}"
)

// allowedPair refuses a pair one of whose calls p's role does not allow.
func (s *Service) allowedPair(p Person, name string, pr pair) error {
	for _, c := range pr.calls {
		var r *Refusal
		if _, err := s.action(p, c); errors.As(err, &r) {
			return refuse("%s calls %s: %s", name, c, r.Reason)
		}
	}
	return nil
}

// proposal is what a rewrite answered (ai.Proposal).
type proposal struct {
	Rewrite string            `json:"rewrite"`
	Title   string            `json:"title"`
	Body    string            `json:"body"`
	Fields  map[string]string `json:"fields"`
}

// entry is what the knowledge routes answer of an entry, as much as confirming it needs.
type entry struct {
	Type      string            `json:"type"`
	Title     string            `json:"title"`
	Body      string            `json:"body"`
	Fields    map[string]string `json:"fields"`
	Subjects  []string          `json:"subjects"`
	Incidents []int64           `json:"incidents"`
	Version   json.Number       `json:"version"`
}

// required is the field a type of entry cannot be confirmed without (knowledge.validate).
var required = map[string]string{"resolution": "fix"}

// buildAcceptRewrites makes an item of every draft a finished rewriting plan rewrote: accept the
// rewrite, then confirm the entry. A draft that could not be confirmed is shown, left, and says
// what it lacks.
func buildAcceptRewrites(ctx context.Context, s *Service, p Person, a Ask) ([]Item, error) {
	if len(a.Items) > 0 || a.ForEach != nil {
		return nil, refuse("accept_rewrites takes one argument, plan: the plan of %s that rewrote the drafts", knowledgeRewrite)
	}
	for k := range a.Args {
		if k != "plan" {
			return nil, refuse("accept_rewrites has no argument %q; its arguments are plan (a whole number)", k)
		}
	}
	id, ok := a.Args["plan"].(float64)
	if !ok {
		return nil, refuse("accept_rewrites needs plan, a whole number: the plan of %s that rewrote the drafts", knowledgeRewrite)
	}
	from, err := s.Get(ctx, p, int64(id))
	switch {
	case err != nil:
		return nil, refuse("there is no plan %d of yours to accept the rewrites of", int64(id))
	case from.Action != knowledgeRewrite:
		return nil, refuse("plan %d is of %s, not of %s", from.ID, from.Action, knowledgeRewrite)
	case from.State == Waiting || from.State == Running:
		return nil, refuse("plan %d is still %s: accept its rewrites once it has ended", from.ID, from.State)
	}
	b := reader{s: s, p: p, agent: a.Agent}
	get, _ := actions.Get(knowledgeGet)
	var items []Item
	for _, done := range from.Items {
		var prop proposal
		if done.State != Done || json.Unmarshal(done.answer, &prop) != nil || prop.Rewrite == "" {
			continue
		}
		obj, found, _, err := b.object(ctx, get, done.Args)
		if err != nil {
			return nil, err
		}
		if !found {
			continue // discarded since: nothing to accept
		}
		var e entry
		raw, _ := json.Marshal(obj)
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, refuse("%s answered an entry it cannot read", knowledgeGet)
		}
		items = append(items, rewriteItem(len(items)+1, e, done.Args, done.Version, prop))
	}
	if len(items) == 0 {
		return nil, refuse("plan %d rewrote no draft that is still there", from.ID)
	}
	return items, nil
}

// rewriteItem is a rewritten draft on the card: left out, with what it lacks, when it could not be
// confirmed.
func rewriteItem(n int, e entry, args map[string]any, version string, prop proposal) Item {
	it := Item{N: n, Name: e.Title, Args: map[string]any{"id": args["id"], "rewrite": prop.Rewrite},
		Version: version, Changes: rewriteChanges(e, prop), Chosen: true, State: Waiting}
	if f, ok := required[e.Type]; ok && strings.TrimSpace(prop.Fields[f]) == "" {
		it.Chosen, it.State = false, Left
		it.Detail = &Detail{Code: "missing_field", Params: map[string]string{"field": f}}
	}
	return it
}

// Confirmable says whether a draft has what its type cannot be confirmed without.
func Confirmable(typ string, fields map[string]string) bool {
	f, ok := required[typ]
	return !ok || strings.TrimSpace(fields[f]) != ""
}

// rewriteChanges is the text before and after: title, body and each field that differs.
func rewriteChanges(e entry, prop proposal) []Change {
	out := []Change{}
	add := func(field, before, after string) {
		if before != after {
			out = append(out, Change{Field: field, Before: before, After: after})
		}
	}
	add("title", e.Title, prop.Title)
	add("body", e.Body, prop.Body)
	for _, k := range slices.Sorted(maps.Keys(prop.Fields)) {
		add("fields."+k, e.Fields[k], prop.Fields[k])
	}
	return out
}

// runAcceptRewrite accepts one rewrite at the version shown, then confirms the entry at the
// version the acceptance answered, with what it answered. Accepted and not confirmed, the draft
// is rewritten and still waits: the item fails and says so.
func runAcceptRewrite(ctx context.Context, s *Service, p Person, pl Plan, it Item) (string, *Detail) {
	get, _ := actions.Get(knowledgeGet) // a draft always has a version, which is what is compared
	obj, state, detail := s.unchanged(ctx, p, pl.Agent, get, it)
	if state != "" {
		return state, detail
	}
	path := fill("/knowledge/{id}/rewrite/accept", it.Args)
	status, answer, err := s.caller.Call(ctx, p, pl.Agent, http.MethodPost, path, nil, map[string]any{"rewrite": it.Args["rewrite"]}, it.Version)
	var e entry
	if err == nil && codeOf(answer) == "rewrite_expired" { // Epiak restarted since: what was approved is on the card, whole
		if e, err = shownEntry(obj, it.Changes); err != nil {
			return Failed, &Detail{Code: "call_failed", Params: map[string]string{"error": err.Error()}}
		}
	} else if state, detail := outcome(status, answer, err); state != Done {
		return state, detail
	} else if err := json.Unmarshal(answer, &e); err != nil {
		return Failed, &Detail{Code: "rewritten_not_confirmed", Params: map[string]string{"error": err.Error()}}
	}
	body := map[string]any{"type": e.Type, "title": e.Title, "body": e.Body, "fields": e.Fields, "subjects": e.Subjects, "incidents": e.Incidents}
	status, answer, err = s.caller.Call(ctx, p, pl.Agent, http.MethodPost, fill("/knowledge/{id}/confirm", it.Args), nil, body, e.Version.String())
	if state, detail := outcome(status, answer, err); state != Done {
		d := &Detail{Code: "rewritten_not_confirmed", Params: map[string]string{}}
		if detail != nil {
			maps.Copy(d.Params, detail.Params)
		}
		return Failed, d
	}
	return Done, nil
}

// shownEntry is an entry as its card showed it: what it is now, with the changes that were approved.
func shownEntry(obj map[string]any, changes []Change) (entry, error) {
	var e entry
	raw, err := json.Marshal(obj)
	if err == nil {
		err = json.Unmarshal(raw, &e)
	}
	if e.Fields == nil {
		e.Fields = map[string]string{}
	}
	for _, c := range changes {
		after, _ := c.After.(string)
		switch field, isField := strings.CutPrefix(c.Field, "fields."); {
		case isField:
			e.Fields[field] = after
		case c.Field == "title":
			e.Title = after
		case c.Field == "body":
			e.Body = after
		}
	}
	return e, err
}
