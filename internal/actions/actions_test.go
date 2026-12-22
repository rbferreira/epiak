// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The agent pages the knowledge base itself: a reading that lists takes the page it asks for.
func TestKnowledgeListTakesItsPage(t *testing.T) {
	a, ok := Get("GET /knowledge")
	if !ok || !slices.Contains(a.Query, "limit") || !slices.Contains(a.Query, "offset") {
		t.Errorf("GET /knowledge takes %v", a.Query)
	}
}

// TestEveryRouteIsWritten: a route is an action with its words and its risk, or is refused to
// agents with a reason. A new route without either fails here (spec 114, SC-004).
func TestEveryRouteIsWritten(t *testing.T) {
	if err := load().err; err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../api/testdata/routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	class := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		if len(f) >= 3 {
			class[f[len(f)-2]+" "+strings.TrimPrefix(f[len(f)-1], "/api/v1")] = strings.Join(f[:len(f)-2], " ")
		}
	}
	never := map[string]bool{}
	for _, r := range Never() {
		never[r.Name] = true
		if class[r.Name] == "" || r.Why == "" {
			t.Errorf("%s: refused, and is not a route or has no reason", r.Name)
		}
	}
	for name, c := range class {
		a, ok := Get(name)
		if ok == never[name] {
			t.Errorf("%s must be in written.json once: as an action, or as one no agent gets", name)
			continue
		}
		if !ok {
			continue
		}
		if a.EN == "" || a.PT == "" || len(a.Words) < 3 {
			t.Errorf("%s: a sentence in each language and three words", name)
		}
		// The least risk its route implies (ADR-0023).
		switch write := a.Method() != "GET"; {
		case !slices.Contains([]Risk{Read, Own, Change, Alone}, a.Risk):
			t.Errorf("%s: risk %q", name, a.Risk)
		case strings.Contains(c, "reauth") && write && a.Risk != Alone:
			t.Errorf("%s asks for re-authentication and is %q", name, a.Risk)
		case a.Method() == "DELETE" && a.Risk != Alone && (a.Risk != Own || !strings.HasPrefix(a.Path(), "/me/")):
			t.Errorf("%s deletes and is %q", name, a.Risk)
		case strings.HasSuffix(a.Path(), "/test") && a.Risk != Change && a.Risk != Alone:
			t.Errorf("%s contacts an address and is %q", name, a.Risk)
		}
	}
	for _, a := range All() {
		if class[a.Name] == "" {
			t.Errorf("%s is not a route", a.Name)
		}
		for _, s := range a.Secret {
			if !slices.ContainsFunc(a.Fields, func(f Field) bool { return f.Name == s }) {
				t.Errorf("%s has no field %s", a.Name, s)
			}
		}
	}
}

// numbered are the path arguments a person does not know an object by: a card shows the object's
// name instead, so it must be read.
var numbered = []string{"id", "chart"}

// TestEveryObjectCanBeRead: a plan shows the object an action changes by its name, and runs it on
// the version it showed (spec 114). An action that changes something known by a number, or that
// needs a version, has a GET of its object's path, or an `object` in written.json that says which
// reading holds it.
func TestEveryObjectCanBeRead(t *testing.T) {
	for _, a := range All() {
		if a.Object != nil {
			get, ok := Get(a.Object.Get)
			switch {
			case !ok || get.Method() != "GET":
				t.Errorf("%s: object.get %q is not a reading of the catalogue", a.Name, a.Object.Get)
			case a.Object.By == "":
				t.Errorf("%s: object needs by, the field that equals the path's last argument", a.Name)
			case a.ObjectPath() == "":
				t.Errorf("%s has no argument in its path, and an object", a.Name)
			}
			if _, own := Get("GET " + a.ObjectPath()); own {
				t.Errorf("%s: object is not needed, GET %s exists", a.Name, a.ObjectPath())
			}
			continue
		}
		args := a.Args()
		if a.Risk == Read || len(args) == 0 {
			continue
		}
		if !a.IfMatch && !slices.Contains(numbered, args[len(args)-1]) {
			continue
		}
		if _, ok := a.Reading(); !ok {
			t.Errorf(`%s: no GET %s and no "object": add "object": {"get": "GET /…", "by": "id"} to written.json`, a.Name, a.ObjectPath())
		}
	}
}

// TestPairsAreWritten: a pair has its words and sentences, calls actions of the catalogue, takes
// written arguments, and is never below the risk of what it calls; Get does not return it.
// TestEveryArgumentIsExplained: an agent that knows only a name sends a colour nobody takes, so an
// argument of an action that changes something says what it accepts (takes.json), and nothing is
// explained that is not an argument.
func TestEveryArgumentIsExplained(t *testing.T) {
	var takes map[string]map[string]string
	if err := json.Unmarshal(takesJSON, &takes); err != nil {
		t.Fatal(err)
	}
	for _, a := range All() {
		names := slices.Clone(a.Query)
		for _, f := range a.Fields {
			names = append(names, f.Name)
			// These three take an entry's number and read nothing else of the body.
			ignored := strings.HasPrefix(a.Name, "DELETE /knowledge") || strings.HasSuffix(a.Name, "/archive") || strings.HasSuffix(a.Name, "/restore")
			if a.Risk != Read && !ignored && a.Takes(f.Name) == "" && !slices.Contains(a.Secret, f.Name) {
				t.Errorf("%s: %s (%s) does not say what it accepts in takes.json", a.Name, f.Name, f.Type)
			}
		}
		for name := range takes[a.Name] {
			if !slices.Contains(names, name) {
				t.Errorf("takes.json explains %s of %s, which has no such argument", name, a.Name)
			}
		}
		delete(takes, a.Name)
	}
	for name := range takes {
		t.Errorf("takes.json explains %s, which is no action", name)
	}
}

func TestPairsAreWritten(t *testing.T) {
	order := map[Risk]int{Read: 0, Own: 1, Change: 2, Alone: 3}
	if len(Pairs()) == 0 {
		t.Fatal("no pair: accept_rewrites is written in written.json")
	}
	for _, p := range Pairs() {
		if _, ok := Get(p.Name); ok || strings.Contains(p.Name, " ") {
			t.Errorf("%s: a pair is named apart from the routes", p.Name)
		}
		if p.EN == "" || p.PT == "" || len(p.Words) < 3 || len(p.Fields) == 0 {
			t.Errorf("%s: a sentence in each language, three words and its arguments", p.Name)
		}
		for _, c := range p.Calls {
			a, ok := Get(c)
			if !ok {
				t.Errorf("%s calls %s, which is not an action", p.Name, c)
				continue
			}
			if order[p.Risk] < order[a.Risk] {
				t.Errorf("%s is %q, below %s's %q", p.Name, p.Risk, c, a.Risk)
			}
		}
	}
	if got := names(Find("aceitar as reescritas e confirmar os rascunhos", every, 5)); !slices.Contains(got, "accept_rewrites") {
		t.Errorf("the pair is not found: %v", got)
	}
}

// TestFindScreens: the screens a question names, by the words the person reads, and only those the
// role sees.
func TestFindScreens(t *testing.T) {
	all := func(Screen) bool { return true }
	found := FindScreens("onde fica a fila de revisão da base de conhecimento?", all, 3)
	if len(found) == 0 || !strings.HasPrefix(found[0].Path, "/knowledge") {
		t.Errorf("knowledge: %v", found)
	}
	if got := FindScreens("xyzzy", all, 3); len(got) != 0 {
		t.Errorf("no word in common found %v", got)
	}
	for _, s := range FindScreens("usuários tokens ajustes", func(s Screen) bool { return s.Sees("viewer") }, 8) {
		if s.Role != "" {
			t.Errorf("a viewer is shown %s (%s)", s.Path, s.Role)
		}
	}
}

func TestObjectPathAndArgs(t *testing.T) {
	for _, c := range []struct{ name, object, args string }{
		{"POST /knowledge/{id}/confirm", "/knowledge/{id}", "id"},
		{"DELETE /panels/{id}/charts/{chart}", "/panels/{id}/charts/{chart}", "id chart"},
		{"GET /context/objects/{key...}", "/context/objects/{key...}", "key"},
		{"POST /checks", "", ""},
	} {
		a := Action{Name: c.name}
		if got := a.ObjectPath(); got != c.object {
			t.Errorf("%s: object path %q, want %q", c.name, got, c.object)
		}
		if got := strings.Join(a.Args(), " "); got != c.args {
			t.Errorf("%s: args %q, want %q", c.name, got, c.args)
		}
	}
	if o, ok := (Action{Name: "PATCH /checks/{id}"}).Reading(); !ok || o.Get != "GET /checks/{id}" || o.By != "" {
		t.Errorf("a check is read by its own GET: %+v %v", o, ok)
	}
}
