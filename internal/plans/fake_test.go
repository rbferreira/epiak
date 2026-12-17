// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

// The people of every test, as the users table has them; carla's conversation is 1, ana's 2.
var (
	carla = Person{ID: 1, Name: "carla", Role: "admin", Language: "en"}
	ana   = Person{ID: 2, Name: "ana", Role: "operator", Language: "en"}
)

// call is one call the fake API received.
type call struct {
	Method, Path string
	Query        url.Values
	Body         map[string]any
	Version      string
	As           string
}

// fakeAPI answers like the API's routes over objects kept by path: a GET of an object, a list of
// the objects under a path in pages of 50 with their total, and a write that checks If-Match and
// raises the version. on answers a call first when it says so.
type fakeAPI struct {
	mu      sync.Mutex
	objects map[string]map[string]any
	calls   []call
	admin   map[string]bool // routes only an administrator may call
	reauth  map[string]bool // routes that ask for re-authentication
	on      func(c call) (status int, answer any, ok bool)
}

func (f *fakeAPI) Reauth(method, path string) bool { return f.reauth[method+" "+path] }

func (f *fakeAPI) Allows(role, method, path string) bool {
	switch role {
	case "admin":
		return true
	case "operator":
		return !f.admin[method+" "+path]
	case "viewer":
		return method == http.MethodGet
	}
	return false
}

func (f *fakeAPI) Call(_ context.Context, p Person, _, method, path string, query url.Values, body any, version string) (int, []byte, error) {
	var b map[string]any
	if body != nil {
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &b)
	}
	c := call{Method: method, Path: path, Query: query, Body: b, Version: version, As: p.Name}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	on := f.on
	f.mu.Unlock()
	if on != nil {
		if status, answer, ok := on(c); ok {
			raw, _ := json.Marshal(answer)
			return status, raw, nil
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	status, answer := f.answer(c)
	raw, _ := json.Marshal(answer)
	return status, raw, nil
}

func (f *fakeAPI) answer(c call) (int, any) {
	o, ok := f.objects[c.Path]
	notFound := map[string]any{"code": "not_found"}
	switch {
	case c.Method == http.MethodGet && ok:
		return http.StatusOK, o
	case c.Method == http.MethodGet:
		return f.list(c.Path, c.Query)
	case !ok:
		return http.StatusNotFound, notFound
	case c.Version != "" && text(o["version"]) != c.Version:
		return http.StatusPreconditionFailed, map[string]any{"code": "version_conflict"}
	case c.Method == http.MethodDelete:
		delete(f.objects, c.Path)
		return http.StatusNoContent, nil
	}
	for k, v := range c.Body {
		o[k] = v
	}
	o["version"] = o["version"].(float64) + 1
	return http.StatusOK, o
}

// list is the objects right under path, by id, a page of 50 from offset.
func (f *fakeAPI) list(path string, q url.Values) (int, any) {
	var all []map[string]any
	for k, o := range f.objects {
		if rest, ok := strings.CutPrefix(k, path+"/"); ok && !strings.Contains(rest, "/") {
			all = append(all, o)
		}
	}
	if len(all) == 0 {
		return http.StatusNotFound, map[string]any{"code": "not_found"}
	}
	slices.SortFunc(all, func(a, b map[string]any) int { return cmp.Compare(a["id"].(float64), b["id"].(float64)) })
	from, _ := strconv.Atoi(q.Get("offset"))
	page := all[min(from, len(all)):min(from+50, len(all))]
	return http.StatusOK, map[string]any{"items": page, "total": len(all)}
}

// put adds an object, its numbers as JSON has them.
func (f *fakeAPI) put(path string, o map[string]any) {
	raw, _ := json.Marshal(o)
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path] = v
}

func (f *fakeAPI) set(path, field string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path][field] = v
}

func (f *fakeAPI) get(path string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objects[path]
}

func (f *fakeAPI) when(on func(c call) (int, any, bool)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on = on
}

// writes are the calls that were not readings.
func (f *fakeAPI) writes() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.Method != http.MethodGet {
			out = append(out, c)
		}
	}
	return out
}

// events counts what the run told.
type events struct {
	mu    sync.Mutex
	items int
	done  []Plan
}

func (e *events) Item(int64, Item) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.items++
}

func (e *events) Done(pl Plan) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.done = append(e.done, pl)
}

type fixture struct {
	s    *Service
	api  *fakeAPI
	clk  *clock.Fake
	db   *db.DB
	dir  string
	evts *events
}

// newFixture opens a database with carla (an administrator), ana (an operator) and a conversation
// of each, and an API with three checks only an administrator changes.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	exec(t, d, `INSERT INTO users (id, username, password_hash, role, language, created_at, updated_at)
		VALUES (1, 'carla', 'x', 'admin', 'en', 'x', 'x'), (2, 'ana', 'x', 'operator', 'en', 'x', 'x');
		INSERT INTO conversations (id, user_id, title, agent, created_at, updated_at)
		VALUES (1, 1, 't', 'Epibot', 'x', 'x'), (2, 2, 't', 'Epibot', 'x', 'x')`)
	api := &fakeAPI{objects: map[string]map[string]any{}, admin: map[string]bool{
		"PATCH /checks/{id}": true, "DELETE /checks/{id}": true, "POST /checks": true,
	}}
	for i := 1; i <= 3; i++ {
		api.put("/checks/"+strconv.Itoa(i), check(i))
	}
	api.put("/hosts/web1", map[string]any{"id": 1, "name": "web1", "version": 1})
	f := &fixture{api: api, clk: clock.NewFake(time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)), db: d, dir: dir, evts: &events{}}
	f.s = New(d, f.clk, api, f.evts)
	t.Cleanup(f.s.wait) // before the database closes: cleanups run last first
	return f
}

func check(i int) map[string]any {
	return map[string]any{"id": i, "name": "web" + strconv.Itoa(i) + "/ping", "interval_s": 30, "enabled": true, "version": 1}
}

func exec(t *testing.T, d *db.DB, q string, args ...any) {
	t.Helper()
	if err := d.Write(ctx, func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err }); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) build(t *testing.T, p Person, conv int64, a Ask) Plan {
	t.Helper()
	pl, err := f.s.Build(ctx, p, conv, a)
	if err != nil {
		t.Fatalf("build %s: %v", a.Action, err)
	}
	return pl
}

// approve decides a plan in the interface and waits for its run.
func (f *fixture) approve(t *testing.T, p Person, id int64, d Decision) Plan {
	t.Helper()
	d.Approve = true
	if err := f.s.Decide(ctx, p, Interface, id, d); err != nil {
		t.Fatalf("decide: %v", err)
	}
	f.s.wait()
	return f.get(t, p, id)
}

func (f *fixture) get(t *testing.T, p Person, id int64) Plan {
	t.Helper()
	pl, err := f.s.Get(ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// states is the state of every item, in order.
func states(pl Plan) string {
	var out []string
	for _, it := range pl.Items {
		out = append(out, it.State)
	}
	return strings.Join(out, " ")
}
