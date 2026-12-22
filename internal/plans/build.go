// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/db"
)

// Build resolves what the agent asked for into a plan and keeps it, without running anything: the
// action is in the catalogue and p's role allows it, every argument is one the action has and of
// its type, every object exists and is read for its name, its version and the fields about to
// change. A secret field the agent filled is dropped and named, so that the person types it. A
// refusal is a *Refusal whose sentence is for the agent. conversationID 0 is the learning mode.
func (s *Service) Build(ctx context.Context, p Person, conversationID int64, a Ask) (Plan, error) {
	var err error
	if a.Args, err = normalize(a.Args); err != nil {
		return Plan{}, err
	}
	pl := Plan{ConversationID: conversationID, Agent: a.Agent, Action: a.Action, Note: strings.TrimSpace(a.Note), Secrets: []Secret{}}
	if pr, ok := pairs[a.Action]; ok {
		if err := s.allowedPair(p, a.Action, pr); err != nil {
			return Plan{}, err
		}
		pl.Risk = pairRisk(a.Action)
		if pl.Items, err = pr.build(ctx, s, p, a); err != nil {
			return Plan{}, err
		}
		return s.keep(ctx, p, pl)
	}
	act, err := s.action(p, a.Action)
	if err != nil {
		return Plan{}, err
	}
	pl.Risk = act.Risk
	list, err := s.objects(ctx, p, a)
	if err != nil {
		return Plan{}, err
	}
	b := reader{s: s, p: p, agent: a.Agent, lists: map[string]readAnswer{}}
	secret := map[string]bool{}
	for i, args := range list {
		it, err := b.item(ctx, act, args, secret)
		if err != nil {
			return Plan{}, err
		}
		it.N = i + 1
		pl.Items = append(pl.Items, it)
	}
	for _, f := range act.Secret {
		// What is being made may need one the agent did not name: it is offered all the same.
		if needed := act.NeedsSecret || secret[f]; needed || act.Method() == http.MethodPost {
			pl.Secrets = append(pl.Secrets, Secret{Field: f, Needed: needed})
		}
	}
	return s.keep(ctx, p, pl)
}

// Read reads one object for the agent at once, as p (ADR-0023: a reading runs at once): a GET of
// the catalogue that p's role allows, with its arguments checked, that answers nothing secret.
// Anything else is a refusal that says to make a plan instead. status and answer are the route's.
func (s *Service) Read(ctx context.Context, p Person, a Ask) (status int, answer []byte, err error) {
	if len(a.Items) > 0 || a.ForEach != nil {
		return 0, nil, refuse("a reading of many objects is a plan: give items or for_each without reading them first")
	}
	act, err := s.action(p, a.Action)
	if err != nil {
		return 0, nil, err
	}
	if act.Method() != http.MethodGet || act.Risk != actions.Read || act.MakesSecret {
		return 0, nil, refuse("%s is not a reading Epiak answers at once: it becomes a plan", a.Action)
	}
	args, err := normalize(a.Args)
	if err != nil {
		return 0, nil, err
	}
	if err := checkArgs(act, args); err != nil {
		return 0, nil, err
	}
	status, answer, err = s.caller.Call(ctx, p, a.Agent, http.MethodGet, fill(act.Path(), args), queryOf(act, args), nil, "")
	if err != nil {
		return 0, nil, fmt.Errorf("plans: GET %s: %w", act.Path(), err)
	}
	return status, answer, nil
}

// AtOnce says whether an action, or a pair, is read at once by Read: a GET reading without a
// secret in its answer.
func AtOnce(name string) bool {
	a, ok := actions.Get(name)
	return ok && a.Method() == http.MethodGet && a.Risk == actions.Read && !a.MakesSecret
}

// action is the catalogue's action of name, if p's role allows it.
func (s *Service) action(p Person, name string) (actions.Action, error) {
	a, ok := actions.Get(name)
	if !ok {
		if i := slices.IndexFunc(actions.Never(), func(r actions.Refused) bool { return r.Name == name }); i >= 0 {
			return a, refuse("%s is never done by an agent (%s): tell the person to do it on its screen", name, actions.Never()[i].Why)
		}
		return a, refuse("there is no action %q: find_action gives the names, as \"PATCH /checks/{id}\"", name)
	}
	if !s.caller.Allows(p.Role, a.Method(), a.Path()) {
		return a, refuse("%s needs the role %s, and %s is %s: tell them an %s may do it", name, s.least(a.Method(), a.Path()), p.Name, p.Role, s.least(a.Method(), a.Path()))
	}
	return a, nil
}

// least is the least role that may call a route.
func (s *Service) least(method, path string) string {
	for _, r := range []string{"viewer", "operator", "admin"} {
		if s.caller.Allows(r, method, path) {
			return r
		}
	}
	return "admin"
}

// objects is the arguments of every item: the reading's objects, the items given, or Args alone.
func (s *Service) objects(ctx context.Context, p Person, a Ask) ([]map[string]any, error) {
	var list []map[string]any
	switch {
	case a.ForEach != nil && len(a.Items) > 0:
		return nil, refuse("give items or for_each, not both")
	case a.ForEach != nil:
		var err error
		if list, err = s.forEach(ctx, p, a); err != nil {
			return nil, err
		}
	case len(a.Items) > 0:
		for _, item := range a.Items {
			item, err := normalize(item)
			if err != nil {
				return nil, err
			}
			list = append(list, over(a.Args, item))
		}
	default:
		list = []map[string]any{a.Args}
	}
	if len(list) > MaxItems {
		return nil, refuse("%d objects, and a plan acts on at most %d: narrow the request and ask again", len(list), MaxItems)
	}
	return list, nil
}

// over is base with the values of top over it.
func over(base, top map[string]any) map[string]any {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]any{}
	}
	maps.Copy(out, top)
	return out
}

// normalize makes args what JSON makes of them, so that what is shown, kept and run is one value.
func normalize(args map[string]any) (map[string]any, error) {
	if args == nil {
		return map[string]any{}, nil
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, refuse("the arguments are not JSON: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("plans: arguments: %w", err)
	}
	return out, nil
}

// pageSize is what one page of a reading is asked for when it says it has more.
const pageSize = 100

// forEach reads a reading to its last page and makes the arguments of one item of each object.
func (s *Service) forEach(ctx context.Context, p Person, a Ask) ([]map[string]any, error) {
	e := a.ForEach
	r, ok := actions.Get(e.Action)
	if !ok || r.Method() != http.MethodGet {
		return nil, refuse("for_each lists the objects with a reading of the catalogue (GET …), and %q is not one", e.Action)
	}
	if _, err := s.action(p, e.Action); err != nil {
		return nil, err
	}
	if len(e.As) == 0 {
		return nil, refuse("for_each needs as: which argument of %s takes which field of each object, as {\"id\": \"id\"}", a.Action)
	}
	args, err := normalize(e.Args)
	if err != nil {
		return nil, err
	}
	if err := checkArgs(r, args); err != nil {
		return nil, err
	}
	b := reader{s: s, p: p, agent: a.Agent}
	_, limited := args["limit"]
	var objs []map[string]any
	for {
		query := queryOf(r, args)
		if slices.Contains(r.Query, "limit") && !limited { // its own default would cut the list without saying so
			query.Set("limit", strconv.Itoa(MaxItems+1))
		}
		if len(objs) > 0 {
			query.Set("offset", strconv.Itoa(len(objs)))
			query.Set("limit", strconv.Itoa(pageSize))
		}
		page, total, err := b.page(ctx, r, args, query)
		if err != nil {
			return nil, err
		}
		if !limited && total > MaxItems || len(objs)+len(page) > MaxItems {
			return nil, refuse("%s lists %d objects, and a plan acts on at most %d: narrow it with its arguments (%s) and ask again",
				e.Action, max(total, len(objs)+len(page)), MaxItems, strings.Join(argNames(r), ", "))
		}
		objs = append(objs, page...)
		if limited || len(page) == 0 || len(objs) >= total { // a limit asked for is all that was asked for
			break
		}
	}
	out := make([]map[string]any, 0, len(objs))
	for _, o := range objs {
		item := map[string]any{}
		for arg, field := range e.As {
			v, ok := o[field]
			if !ok {
				return nil, refuse("the objects of %s have no field %q; they have %s", e.Action, field, strings.Join(slices.Sorted(maps.Keys(o)), ", "))
			}
			item[arg] = v
		}
		out = append(out, over(a.Args, item))
	}
	return out, nil
}

// reader reads objects as p while a plan is made or run; lists keeps the answers of the readings
// that hold many objects, read once a plan.
type reader struct {
	s     *Service
	p     Person
	agent string
	lists map[string]readAnswer
}

type readAnswer struct {
	status int
	raw    []byte
}

func (b *reader) get(ctx context.Context, path string, query url.Values) (readAnswer, error) {
	key := path + "?" + query.Encode()
	if a, ok := b.lists[key]; ok {
		return a, nil
	}
	status, raw, err := b.s.caller.Call(ctx, b.p, b.agent, http.MethodGet, path, query, nil, "")
	if err != nil {
		return readAnswer{}, fmt.Errorf("plans: GET %s: %w", path, err)
	}
	a := readAnswer{status, raw}
	if b.lists != nil {
		b.lists[key] = a
	}
	return a, nil
}

// page is one page of a reading's objects, and how many it says there are in all (the page's own
// length when it does not say).
func (b *reader) page(ctx context.Context, r actions.Action, args map[string]any, query url.Values) ([]map[string]any, int, error) {
	a, err := b.get(ctx, fill(r.Path(), args), query)
	if err != nil {
		return nil, 0, err
	}
	if a.status != http.StatusOK {
		return nil, 0, refuse("%s answered %d %s: check its arguments. %s", r.Name, a.status, codeOf(a.raw), messageOf(a.raw))
	}
	var whole any
	if err := json.Unmarshal(a.raw, &whole); err != nil {
		return nil, 0, fmt.Errorf("plans: %s: %w", r.Name, err)
	}
	lists := listsOf(whole)
	if len(lists) != 1 {
		return nil, 0, refuse("%s does not answer one list of objects: for_each cannot use it", r.Name)
	}
	total := len(lists[0])
	if m, ok := whole.(map[string]any); ok {
		if t, ok := m["total"].(float64); ok {
			total = int(t)
		}
	}
	return lists[0], total, nil
}

// listsOf is the lists of objects in an answer: itself, or its fields that are one.
func listsOf(v any) [][]map[string]any {
	asList := func(v any) ([]map[string]any, bool) {
		xs, ok := v.([]any)
		if !ok {
			return nil, false
		}
		out := make([]map[string]any, 0, len(xs))
		for _, x := range xs {
			o, ok := x.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, o)
		}
		return out, true
	}
	if l, ok := asList(v); ok {
		return [][]map[string]any{l}
	}
	m, _ := v.(map[string]any)
	var out [][]map[string]any
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if l, ok := asList(m[k]); ok {
			out = append(out, l)
		}
	}
	return out
}

// object reads the object an action works on. found is false when it does not exist; read is
// false when the action has no reading of its object (a create).
func (b *reader) object(ctx context.Context, a actions.Action, args map[string]any) (obj map[string]any, found, read bool, err error) {
	o, ok := a.Reading()
	if !ok {
		return nil, false, false, nil
	}
	get, _ := actions.Get(o.Get)
	ans, err := b.get(ctx, fill(get.Path(), args), nil)
	if err != nil {
		return nil, false, true, err
	}
	switch {
	case ans.status == http.StatusNotFound:
		return nil, false, true, nil
	case ans.status != http.StatusOK:
		return nil, false, true, refuse("%s answered %d %s while reading the object of %s", o.Get, ans.status, codeOf(ans.raw), a.Name)
	}
	var whole any
	if err := json.Unmarshal(ans.raw, &whole); err != nil {
		return nil, false, true, fmt.Errorf("plans: %s: %w", o.Get, err)
	}
	if o.By == "" {
		obj, ok := whole.(map[string]any)
		return obj, ok, true, nil
	}
	names := a.Args()
	want := text(args[names[len(names)-1]])
	for _, l := range listsOf(whole) {
		for _, x := range l {
			if text(x[o.By]) == want {
				return x, true, true, nil
			}
		}
	}
	return nil, false, true, nil
}

// item is one item of a plan of action a, its arguments checked, its secrets dropped and named in
// secret, its object read.
func (b *reader) item(ctx context.Context, a actions.Action, args map[string]any, secret map[string]bool) (Item, error) {
	for _, f := range a.Secret {
		if _, ok := args[f]; ok {
			delete(args, f)
			secret[f] = true
		}
	}
	if err := checkArgs(a, args); err != nil {
		return Item{}, err
	}
	if err := b.named(ctx, a, args); err != nil {
		return Item{}, err
	}
	it := Item{Args: args, Chosen: true, State: Waiting, Changes: []Change{}}
	obj, found, read, err := b.object(ctx, a, args)
	switch {
	case err != nil:
		return Item{}, err
	case read && !found:
		names := a.Args()
		last := names[len(names)-1]
		return Item{}, refuse("%s: there is no object with %s %s; read the list to find the one meant", a.Name, last, text(args[last]))
	}
	it.Name = nameOf(a, obj, args)
	it.Version = text(obj["version"])
	if a.IfMatch && it.Version == "" {
		return Item{}, refuse("%s needs the version of its object, and its reading has none: it cannot be planned", a.Name)
	}
	it.Changes = changes(a, obj, args)
	return it, nil
}

// named refuses a host or a check that an argument names and that is not there: the route would say
// so too, but only after the person approved.
func (b *reader) named(ctx context.Context, a actions.Action, args map[string]any) error {
	for _, f := range a.Fields {
		v, _ := args[f.Name].(string)
		kind, name := "host", v
		switch f.Name {
		case "host":
		case "object":
			kind, name, _ = strings.Cut(v, ":")
		default:
			continue
		}
		path := map[string]string{"host": "/hosts/", "check": "/checks/"}[kind]
		if path == "" || name == "" {
			continue
		}
		ans, err := b.get(ctx, path+url.PathEscape(name), nil)
		if err != nil {
			return err
		}
		if ans.status == http.StatusNotFound {
			return refuse("there is no %s %q in Epiak: say so, and ask the person which one they mean", kind, name)
		}
	}
	return nil
}

// nameOf is the object as the person knows it: its name or title, else what the path names.
func nameOf(a actions.Action, obj, args map[string]any) string {
	for _, k := range []string{"name", "title", "username", "root_name"} { // root_name: an incident's
		if v, ok := obj[k].(string); ok && v != "" {
			return v
		}
	}
	for _, k := range []string{"name", "title", "username", "label", "object", "host", "cidr"} { // what does not exist yet
		if v, ok := args[k].(string); ok && v != "" {
			return strings.TrimPrefix(v, "host:")
		}
	}
	if k, ok := args["key"].(string); ok && k != "" { // a label's
		return k + "=" + text(args["value"])
	}
	if names := a.Args(); len(names) > 0 {
		return text(args[names[len(names)-1]])
	}
	return ""
}

// changes is what the card shows of an item: for a PATCH or PUT the body fields that differ from
// the object, with what they are and will be; for a delete nothing; else the fields given.
func changes(a actions.Action, obj, args map[string]any) []Change {
	out := []Change{}
	if a.Method() == http.MethodDelete {
		return out
	}
	edit := obj != nil && (a.Method() == http.MethodPatch || a.Method() == http.MethodPut)
	for _, f := range a.Fields {
		after, ok := args[f.Name]
		if !ok {
			continue
		}
		var before any
		if edit {
			before = obj[f.Name]
			if reflect.DeepEqual(before, after) {
				continue
			}
		}
		out = append(out, Change{Field: f.Name, Before: before, After: after})
	}
	return out
}

// checkArgs refuses an argument the action does not have, or of another type, and a path without
// all its arguments.
func checkArgs(a actions.Action, args map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(args)) {
		typ, ok := argType(a, name)
		if !ok {
			return refuse("%s has no argument %q; its arguments are %s", a.Name, name, strings.Join(argNames(a), ", "))
		}
		if !fits(typ, args[name]) {
			raw, _ := json.Marshal(args[name])
			return refuse("%s: %q must be %s, not %s", a.Name, name, describe(typ), raw)
		}
	}
	for _, name := range a.Args() {
		v, ok := args[name]
		if !ok {
			return refuse("%s needs %q, the object it acts on", a.Name, name)
		}
		for seg := range strings.SplitSeq(text(v), "/") {
			if seg == "" || seg == "." || seg == ".." { // it would be another address, not an object
				return refuse("%s: %q is not the name of an object", a.Name, text(v))
			}
		}
	}
	return nil
}

// argType is the type of an argument: "path" and "query" for the address, the Go type of a body
// field.
func argType(a actions.Action, name string) (string, bool) {
	switch {
	case slices.Contains(a.Args(), name):
		return "path", true
	case slices.Contains(a.Query, name):
		return "query", true
	}
	for _, f := range a.Fields {
		if f.Name == name {
			return f.Type, true
		}
	}
	return "", false
}

// argNames lists an action's arguments with what each takes, for a sentence to the agent.
func argNames(a actions.Action) []string {
	var out []string
	for _, n := range a.Args() {
		out = append(out, n+" (in the path)")
	}
	for _, n := range a.Query {
		out = append(out, n+" (in the query)")
	}
	for _, f := range a.Fields {
		if !slices.Contains(a.Secret, f.Name) {
			out = append(out, f.Name+" ("+describe(f.Type)+")")
		}
	}
	if len(out) == 0 {
		return []string{"none"}
	}
	return out
}

func isInt(t string) bool {
	return slices.Contains([]string{"int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64"}, t)
}

// fits says whether a JSON value is of a Go type. A type of the API's own (a struct) is left to
// the route, which checks it as it checks the screen's.
func fits(typ string, v any) bool {
	optional := strings.HasPrefix(typ, "*") || strings.HasPrefix(typ, "[]") || strings.HasPrefix(typ, "map[")
	typ = strings.TrimLeft(typ, "*")
	if v == nil {
		return optional
	}
	switch {
	case typ == "path":
		_, isText := v.(string)
		f, isNum := v.(float64)
		return isText || isNum && f == math.Trunc(f)
	case typ == "query":
		switch v.(type) {
		case string, float64, bool:
			return true
		}
		return false
	case typ == "string":
		_, ok := v.(string)
		return ok
	case typ == "bool":
		_, ok := v.(bool)
		return ok
	case isInt(typ):
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case typ == "float64" || typ == "float32":
		_, ok := v.(float64)
		return ok
	case typ == "time.Time":
		s, ok := v.(string)
		_, err := time.Parse(time.RFC3339, s)
		return ok && err == nil
	case strings.HasPrefix(typ, "[]"):
		xs, ok := v.([]any)
		return ok && !slices.ContainsFunc(xs, func(x any) bool { return !fits(typ[2:], x) })
	case strings.HasPrefix(typ, "map[string]"):
		m, ok := v.(map[string]any)
		for _, x := range m {
			if !fits(typ[len("map[string]"):], x) {
				return false
			}
		}
		return ok
	}
	return true
}

// describe is a Go type in the words of JSON.
func describe(typ string) string {
	typ = strings.TrimLeft(typ, "*")
	switch {
	case typ == "path" || typ == "query":
		return "text or a number"
	case typ == "string":
		return "text"
	case typ == "bool":
		return "true or false"
	case isInt(typ):
		return "a whole number"
	case typ == "float64" || typ == "float32":
		return "a number"
	case typ == "time.Time":
		return "a time as 2026-12-16T10:00:00Z"
	case strings.HasPrefix(typ, "[]"):
		return "a list of " + describe(typ[2:])
	case strings.HasPrefix(typ, "map[string]"):
		return "an object of " + describe(typ[len("map[string]"):])
	}
	return "an object"
}

// text is a JSON value as a path or a query holds it: a whole number without its point.
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// fill writes args into a path's arguments, each escaped: "{key...}" keeps its slashes.
func fill(path string, args map[string]any) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		name, ok := strings.CutPrefix(part, "{")
		if !ok {
			continue
		}
		name = strings.TrimSuffix(name, "}")
		if rest, many := strings.CutSuffix(name, "..."); many {
			segs := strings.Split(text(args[rest]), "/")
			for j := range segs {
				segs[j] = url.PathEscape(segs[j])
			}
			parts[i] = strings.Join(segs, "/")
			continue
		}
		parts[i] = url.PathEscape(text(args[name]))
	}
	return strings.Join(parts, "/")
}

// queryOf is the query arguments of args.
func queryOf(a actions.Action, args map[string]any) url.Values {
	q := url.Values{}
	for _, n := range a.Query {
		if v, ok := args[n]; ok {
			q.Set(n, text(v))
		}
	}
	return q
}

// bodyOf is the body arguments of args, with the secrets the person gave; nil when the action
// reads no body.
func bodyOf(a actions.Action, args map[string]any, secrets map[string]string) map[string]any {
	if len(a.Fields) == 0 {
		return nil
	}
	body := map[string]any{}
	for _, f := range a.Fields {
		if v, ok := args[f.Name]; ok {
			body[f.Name] = v
		}
		if v, ok := secrets[f.Name]; ok {
			body[f.Name] = v
		}
	}
	return body
}

// messageOf is what an API error answer says to a person, in their language, or "".
func messageOf(raw []byte) string {
	var e struct {
		Message string `json:"message" i18n:"translated"`
	}
	_ = json.Unmarshal(raw, &e)
	if r := []rune(e.Message); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return e.Message
}

// codeOf is the code of an API error answer, or "".
func codeOf(raw []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Code
}

// keep writes a plan and its items in one transaction.
func (s *Service) keep(ctx context.Context, p Person, pl Plan) (Plan, error) {
	if len(pl.Items) == 0 {
		return Plan{}, refuse("%s has nothing to act on", pl.Action)
	}
	now := s.clock.Now()
	life, user, conv := ConversationLife, any(p.ID), any(pl.ConversationID)
	if pl.ConversationID == 0 {
		life, user, conv = LearningLife, nil, nil
		if pl.Action == AcceptRewrites {
			life = RewriteLife
		}
	}
	secrets, err := stored(pl.Secrets)
	if err != nil {
		return Plan{}, err
	}
	var id int64
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if conv != nil {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE id = ? AND user_id = ?`, conv, user).Scan(&n); err != nil {
				return err
			}
			if n != 1 {
				return ErrNotFound // another person's conversation
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO plans (user_id, conversation_id, agent, action, risk, note, secrets, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, user, conv, pl.Agent, pl.Action, pl.Risk, pl.Note, secrets, db.FormatTime(now), db.FormatTime(now.Add(life)))
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO plan_items (plan_id, n, name, args, version, changes, chosen, state, detail)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, it := range pl.Items {
			args, err := stored(it.Args)
			if err != nil {
				return err
			}
			changes, err := stored(it.Changes)
			if err != nil {
				return err
			}
			detail, err := stored(it.Detail)
			if err != nil {
				return err
			}
			if _, err := stmt.ExecContext(ctx, id, it.N, it.Name, args, it.Version, changes, it.Chosen, it.State, detail); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Plan{}, fmt.Errorf("plans: keep: %w", err)
	}
	return s.read(ctx, id)
}
