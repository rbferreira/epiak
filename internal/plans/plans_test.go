// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
)

var threeChecks = Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"interval_s": 60}, Agent: "Epibot",
	Items: []map[string]any{{"id": 1}, {"id": 2}, {"id": 3}}}

// 1. Two decisions at the same moment, in the interface and in Telegram: one wins, the other is
// told it is decided, and each item runs once.
func TestDecidedOnce(t *testing.T) {
	f := newFixture(t)
	pl := f.build(t, carla, 1, threeChecks)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, where := range []string{Interface, Telegram} {
		wg.Go(func() { errs[i] = f.s.Decide(ctx, carla, where, pl.ID, Decision{Approve: true}) })
	}
	wg.Wait()
	f.s.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrDecided) {
		t.Fatalf("decisions: %v", errs)
	}
	var paths []string
	for _, c := range f.api.writes() {
		paths = append(paths, c.Path)
	}
	if slices.Sort(paths); !slices.Equal(paths, []string{"/checks/1", "/checks/2", "/checks/3"}) {
		t.Errorf("ran %v, want each check once", paths)
	}
	if got := f.get(t, carla, pl.ID); got.State != Done || states(got) != "done done done" || got.DecidedBy != "carla" {
		t.Errorf("plan %s by %s, items %s", got.State, got.DecidedBy, states(got))
	}
	if err := f.s.Decide(ctx, carla, Interface, pl.ID, Decision{}); !errors.Is(err, ErrDecided) {
		t.Errorf("declining a plan that ran: %v", err)
	}
}

// 2. What runs is the items shown with the arguments shown: the unticked one is left, and an
// object that appears in the reading after the card was made is not added.
func TestExactlyWhatWasShown(t *testing.T) {
	f := newFixture(t)
	pl := f.build(t, carla, 1, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"interval_s": 60, "enabled": false},
		ForEach: &Each{Action: "GET /checks", As: map[string]string{"id": "id"}}})
	if len(pl.Items) != 3 {
		t.Fatalf("%d items, want 3", len(pl.Items))
	}
	f.api.put("/checks/4", check(4))
	got := f.approve(t, carla, pl.ID, Decision{Left: []int{2}})
	if states(got) != "done left done" || got.Items[1].Chosen {
		t.Fatalf("items %s, the second chosen %v", states(got), got.Items[1].Chosen)
	}
	writes := f.api.writes()
	if len(writes) != 2 {
		t.Fatalf("ran %d calls: %+v", len(writes), writes)
	}
	for i, n := range []int{0, 2} {
		it, c := pl.Items[n], writes[i]
		want := map[string]any{"interval_s": it.Args["interval_s"], "enabled": it.Args["enabled"]}
		if c.Path != "/checks/"+text(it.Args["id"]) || !reflect.DeepEqual(c.Body, want) || c.Version != it.Version || c.As != "carla" {
			t.Errorf("item %d shown %+v ran as %+v", it.N, it, c)
		}
	}
}

// 3. An object that moved since the card is skipped, said why, and the others go on: the version
// kept is compared before the call and sent as If-Match; a conflict of the route is skipped, not
// failed, and so is an object gone.
func TestChangedObjectIsSkipped(t *testing.T) {
	for _, c := range []struct {
		name   string
		meddle func(f *fixture)
		code   string
	}{
		{"its version moved", func(f *fixture) { f.api.set("/checks/2", "version", 2.0) }, "changed"},
		{"it is gone", func(f *fixture) { f.api.mu.Lock(); delete(f.api.objects, "/checks/2"); f.api.mu.Unlock() }, "gone"},
		{"the route answers 409", routeAnswers(http.StatusConflict), "changed"},
		{"the route answers 412", routeAnswers(http.StatusPreconditionFailed), "changed"},
		{"the route answers 404", routeAnswers(http.StatusNotFound), "gone"},
		{"it has no version, and its value moved", func(f *fixture) {
			f.api.set("/checks/2", "version", nil)
			f.api.set("/checks/2", "interval_s", 45.0)
		}, "changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			pl := f.build(t, carla, 1, threeChecks)
			c.meddle(f)
			got := f.approve(t, carla, pl.ID, Decision{})
			if states(got) != "done skipped done" || got.Items[1].Detail == nil || got.Items[1].Detail.Code != c.code || got.State != Done {
				t.Errorf("plan %s, items %s, the second's detail %+v", got.State, states(got), got.Items[1].Detail)
			}
			for _, w := range f.api.writes() {
				if w.Version != "1" {
					t.Errorf("%s sent If-Match %q, want the version shown", w.Path, w.Version)
				}
			}
		})
	}
}

func routeAnswers(status int) func(f *fixture) {
	return func(f *fixture) {
		f.api.when(func(c call) (int, any, bool) {
			return status, map[string]any{"code": "version_conflict"}, c.Method == http.MethodPatch && c.Path == "/checks/2"
		})
	}
}

// 4. The person is read again before every item: disabled, or with a role that no longer allows
// the action, the run stops there, the rest is left and the plan says why.
func TestPersonIsReadAgain(t *testing.T) {
	for _, c := range []struct{ name, change, code string }{
		{"disabled", `UPDATE users SET disabled = 1 WHERE id = 1`, "person_disabled"},
		{"a lower role", `UPDATE users SET role = 'operator' WHERE id = 1`, "role_lowered"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			pl := f.build(t, carla, 1, threeChecks)
			f.api.when(func(k call) (int, any, bool) {
				if k.Path == "/checks/1" && k.Method == http.MethodPatch {
					exec(t, f.db, c.change)
				}
				return 0, nil, false
			})
			got := f.approve(t, carla, pl.ID, Decision{})
			if got.State != Stopped || states(got) != "done left left" || got.Detail == nil || got.Detail.Code != c.code {
				t.Errorf("plan %s %+v, items %s", got.State, got.Detail, states(got))
			}
			if n := len(f.api.writes()); n != 1 {
				t.Errorf("%d calls after the person changed, want the first alone", n)
			}
		})
	}
}

// 5. A secret the agent wrote is dropped and named; the value the person types on approval
// reaches the route and is nowhere in the database's files.
func TestSecretNeverKept(t *testing.T) {
	f := newFixture(t)
	const fromAgent, typed = "agent-wrote-this-5521", "typed-by-carla-7731"
	pl := f.build(t, carla, 1, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "interval_s": 60, "secret": fromAgent}})
	if !slices.Equal(pl.Secrets, []Secret{{"secret", true}}) || pl.Items[0].Args["secret"] != nil {
		t.Fatalf("secrets %v, args %v", pl.Secrets, pl.Items[0].Args)
	}
	if err := f.s.Decide(ctx, carla, Interface, pl.ID, Decision{Approve: true}); !errors.Is(err, ErrSecretMissing) {
		t.Fatalf("approved without the secret: %v", err)
	}
	f.approve(t, carla, pl.ID, Decision{Secrets: map[string]string{"secret": typed}})
	if w := f.api.writes(); len(w) != 1 || w[0].Body["secret"] != typed {
		t.Fatalf("the route got %+v", w)
	}
	files, _ := filepath.Glob(filepath.Join(f.dir, "*"))
	if len(files) == 0 {
		t.Fatal("no database file to search")
	}
	for _, name := range files {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{fromAgent, typed} {
			if bytes.Contains(raw, []byte(s)) {
				t.Errorf("%s holds %q", filepath.Base(name), s)
			}
		}
	}
}

// 6. for_each follows the reading to its last page, and refuses more than 500 objects with a
// sentence the agent can act on. A plan is one kind of action.
func TestForEach(t *testing.T) {
	drafts := func(f *fixture, n int) {
		for i := 1; i <= n; i++ {
			f.api.put("/knowledge/"+strconv.Itoa(i), map[string]any{"id": i, "type": "note", "title": "Draft " + strconv.Itoa(i), "status": "draft", "version": 1})
		}
	}
	rewriteAll := Ask{Action: "POST /knowledge/{id}/rewrite", ForEach: &Each{Action: "GET /knowledge", Args: map[string]any{"status": "draft"}, As: map[string]string{"id": "id"}}}
	f := newFixture(t)
	drafts(f, 275)
	pl := f.build(t, ana, 2, rewriteAll)
	if len(pl.Items) != 275 || pl.Items[274].Name != "Draft 275" || pl.Risk != "read" {
		t.Fatalf("%d items, the last %+v", len(pl.Items), pl.Items[len(pl.Items)-1])
	}
	f = newFixture(t)
	drafts(f, 501)
	_, err := f.s.Build(ctx, ana, 2, rewriteAll)
	if r := (*Refusal)(nil); !errors.As(err, &r) || !strings.Contains(r.Reason, "501 objects") || !strings.Contains(r.Reason, "at most 500") ||
		!strings.Contains(r.Reason, "status (in the query)") {
		t.Errorf("501 drafts: %v", err)
	}
	for name, a := range map[string]Ask{
		"an item of another action": {Action: "PATCH /checks/{id}", Items: []map[string]any{{"id": 1}, {"id": 2, "action": "DELETE /checks/{id}"}}},
		"a reading that writes":     {Action: "PATCH /checks/{id}", ForEach: &Each{Action: "DELETE /checks/{id}", As: map[string]string{"id": "id"}}},
		"items and for_each":        {Action: "PATCH /checks/{id}", Items: []map[string]any{{"id": 1}}, ForEach: &Each{Action: "GET /checks", As: map[string]string{"id": "id"}}},
	} {
		if _, err := f.s.Build(ctx, carla, 1, a); !errors.As(err, new(*Refusal)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// 7. What cannot be planned is refused with an English sentence that says what would be right.
func TestRefusals(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		name string
		p    Person
		a    Ask
		says []string
	}{
		{"an unknown action", carla, Ask{Action: "PATCH /nothing/{id}"}, []string{"there is no action", "find_action"}},
		{"one no agent gets", carla, Ask{Action: "POST /auth/login"}, []string{"never done by an agent"}},
		{"one the role does not allow", ana, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1}}, []string{"needs the role admin", "ana is operator"}},
		{"an argument it does not have", carla, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "colour": "red"}},
			[]string{`no argument "colour"`, "interval_s (a whole number)", "id (in the path)"}},
		{"an argument of another type", carla, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "interval_s": "ten"}},
			[]string{`"interval_s" must be a whole number, not "ten"`}},
		{"an object that does not exist", carla, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 99}}, []string{"no object with id 99"}},
		{"no object named", carla, Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"interval_s": 60}}, []string{`needs "id"`}},
	} {
		_, err := f.s.Build(ctx, c.p, c.p.ID, c.a) // each person's own conversation has their id
		var r *Refusal
		if !errors.As(err, &r) {
			t.Errorf("%s: %v, want a refusal", c.name, err)
			continue
		}
		for _, s := range c.says {
			if !strings.Contains(r.Reason, s) {
				t.Errorf("%s: %q does not say %q", c.name, r.Reason, s)
			}
		}
	}
}

// 8. A plan that only the interface may approve is refused from Telegram. A plan waits an hour in
// a conversation and seven days from the learning mode; past that it reads as expired and cannot
// be decided. What needs approval does not start by itself.
func TestWhereAndUntilWhen(t *testing.T) {
	f := newFixture(t)
	f.api.put("/checks/4", check(4))
	alone := f.build(t, carla, 1, Ask{Action: "DELETE /checks/{id}", Args: map[string]any{"id": 4}})
	if err := f.s.Decide(ctx, carla, Telegram, alone.ID, Decision{Approve: true}); !errors.Is(err, ErrInterfaceOnly) {
		t.Errorf("an alone plan from Telegram: %v", err)
	}
	if err := f.s.Start(ctx, carla, alone.ID); !errors.Is(err, ErrNeedsApproval) {
		t.Errorf("started without approval: %v", err)
	}
	if got := f.approve(t, carla, alone.ID, Decision{}); states(got) != "done" {
		t.Errorf("from the interface: %s", states(got))
	}
	// The same rule for a route that asks for re-authentication, and for a plan with secrets; a
	// plain change may be approved there, and any plan declined.
	plain := f.build(t, carla, 1, threeChecks)
	withSecret := plain
	withSecret.Secrets = []Secret{{Field: "password", Needed: true}}
	if !f.s.InTelegram(plain) || f.s.InTelegram(alone) || f.s.InTelegram(withSecret) {
		t.Errorf("in Telegram: plain %v, alone %v, with a secret %v", f.s.InTelegram(plain), f.s.InTelegram(alone), f.s.InTelegram(withSecret))
	}
	f.api.reauth = map[string]bool{"PATCH /checks/{id}": true}
	if f.s.InTelegram(plain) {
		t.Error("a route that asks for re-authentication, approvable in Telegram")
	}
	if err := f.s.Decide(ctx, carla, Telegram, plain.ID, Decision{Approve: true}); !errors.Is(err, ErrInterfaceOnly) {
		t.Errorf("re-authentication from Telegram: %v", err)
	}
	if err := f.s.Decide(ctx, carla, Telegram, plain.ID, Decision{}); err != nil {
		t.Errorf("declining from Telegram: %v", err)
	}
	f.api.reauth = nil

	inChat := f.build(t, carla, 1, threeChecks)
	learning := f.build(t, carla, 0, threeChecks)
	if !learning.ExpiresAt.Equal(f.clk.Now().Add(7 * 24 * time.Hour)) {
		t.Errorf("the learning mode's plan expires %v", learning.ExpiresAt)
	}
	if _, err := f.s.Get(ctx, ana, learning.ID); err != nil {
		t.Errorf("an operator reads the learning mode's plan: %v", err)
	}
	if _, err := f.s.Get(ctx, ana, inChat.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("ana read carla's plan: %v", err)
	}
	f.clk.Advance(time.Hour)
	if got := f.get(t, carla, inChat.ID); got.State != Expired {
		t.Errorf("an hour later: %s", got.State)
	}
	if err := f.s.Decide(ctx, carla, Interface, inChat.ID, Decision{Approve: true}); !errors.Is(err, ErrExpired) {
		t.Errorf("deciding an expired plan: %v", err)
	}
	if got := f.get(t, carla, learning.ID); got.State != Waiting {
		t.Errorf("the learning mode's plan after an hour: %s", got.State)
	}
	f.clk.Advance(7 * 24 * time.Hour)
	if err := f.s.Decide(ctx, carla, Interface, learning.ID, Decision{}); !errors.Is(err, ErrExpired) {
		t.Errorf("the learning mode's plan after a week: %v", err)
	}
	if n := len(f.api.writes()); n != 1 {
		t.Errorf("%d calls, want the alone plan's", n)
	}
}

// 9. Stop: the item running ends, the rest is left.
func TestStop(t *testing.T) {
	f := newFixture(t)
	f.api.put("/checks/4", check(4))
	ask := threeChecks
	ask.Items = append(slices.Clone(ask.Items), map[string]any{"id": 4})
	pl := f.build(t, carla, 1, ask)
	started, release := make(chan struct{}), make(chan struct{})
	f.api.when(func(c call) (int, any, bool) {
		if c.Method == http.MethodPatch && c.Path == "/checks/2" {
			close(started)
			<-release
		}
		return 0, nil, false
	})
	if err := f.s.Decide(ctx, carla, Interface, pl.ID, Decision{Approve: true}); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := f.s.Stop(ctx, carla, pl.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	f.s.Wait()
	got := f.get(t, carla, pl.ID)
	if got.State != Stopped || states(got) != "done done left left" || got.Detail.Params["person"] != "carla" {
		t.Errorf("plan %s %+v, items %s", got.State, got.Detail, states(got))
	}
	if err := f.s.Stop(ctx, carla, pl.ID); !errors.Is(err, ErrNotRunning) {
		t.Errorf("stopping a plan that ended: %v", err)
	}
	if len(f.evts.done) != 1 || f.evts.items != 4 {
		t.Errorf("events: %d done, %d items", len(f.evts.done), f.evts.items)
	}
}

// A plan that vanishes while it runs (its conversation was deleted) ends its run: the items after
// the one that was running are not called.
func TestARunWhoseHandIsGoneStops(t *testing.T) {
	f := newFixture(t)
	pl := f.build(t, carla, 1, threeChecks)
	started, release := make(chan struct{}), make(chan struct{})
	f.api.when(func(c call) (int, any, bool) {
		if c.Method == http.MethodPatch && c.Path == "/checks/1" {
			close(started)
			<-release
		}
		return 0, nil, false
	})
	if err := f.s.Decide(ctx, carla, Interface, pl.ID, Decision{Approve: true}); err != nil {
		t.Fatal(err)
	}
	<-started
	exec(t, f.db, `DELETE FROM plans WHERE id = ?`, pl.ID)
	close(release)
	f.s.Wait()
	if n := len(f.api.writes()); n != 1 {
		t.Errorf("%d writes after the plan was gone, want the one that was running", n)
	}
}

// The agent changes one thing of an access: what it leaves out is filled from the object, and its
// hosts, shown as objects, go back as the names the route takes.
func TestCompleteTakesBackWhatTheObjectShows(t *testing.T) {
	a, ok := actions.Get("PUT /ai/host-accesses/{id}")
	if !ok {
		t.Fatal("no such action")
	}
	obj := map[string]any{"name": "prod", "user": "epiak", "port": float64(22), "mode": "repair_ask", "version": float64(3),
		"hosts": []any{map[string]any{"name": "web1", "host_key": "SHA256:x"}, map[string]any{"name": "web2"}}}
	body := map[string]any{"mode": "diagnose"}
	complete(a, body, obj)
	hosts, _ := body["hosts"].([]any)
	if body["mode"] != "diagnose" || body["user"] != "epiak" || len(hosts) != 2 || hosts[0] != "web1" || hosts[1] != "web2" {
		t.Errorf("body: %v", body)
	}
	if _, has := body["version"]; has {
		t.Errorf("a field the route does not take: %v", body)
	}
}

// A lowered role approving a pair is forbidden, as it is for any other action: a 403, not a refusal.
func TestAPairForALoweredRoleIsForbidden(t *testing.T) {
	f := newFixture(t)
	if err := f.s.allowed(Person{ID: 9, Name: "vic", Role: "viewer"}, AcceptRewrites); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer and a pair: %v", err)
	}
}

// A pair's risk is the one written in the catalogue, where its tests keep it.
func TestPairRiskIsTheWrittenOne(t *testing.T) {
	for _, p := range actions.Pairs() {
		if _, ok := pairs[p.Name]; ok && pairRisk(p.Name) != p.Risk {
			t.Errorf("%s: %q, written %q", p.Name, pairRisk(p.Name), p.Risk)
		}
	}
	if pairRisk("nothing") != actions.Alone {
		t.Error("a pair that is not written does not ask for the most")
	}
}

// 10. After a restart, a plan that was running is interrupted: its running item unknown, the
// waiting ones left, and nothing runs by itself.
func TestRecover(t *testing.T) {
	f := newFixture(t)
	running := f.build(t, carla, 1, threeChecks)
	waiting := f.build(t, carla, 1, threeChecks)
	exec(t, f.db, `UPDATE plans SET state = 'running' WHERE id = ?`, running.ID)
	exec(t, f.db, `UPDATE plan_items SET state = 'done' WHERE plan_id = ? AND n = 1`, running.ID)
	exec(t, f.db, `UPDATE plan_items SET state = 'running' WHERE plan_id = ? AND n = 2`, running.ID)
	if err := f.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	f.s.Wait()
	got := f.get(t, carla, running.ID)
	if got.State != Interrupted || states(got) != "done unknown left" || got.Detail.Code != "restarted" {
		t.Errorf("plan %s %+v, items %s", got.State, got.Detail, states(got))
	}
	if got := f.get(t, carla, waiting.ID); got.State != Waiting || states(got) != "waiting waiting waiting" {
		t.Errorf("a waiting plan after the restart: %s %s", got.State, states(got))
	}
	if n := len(f.api.writes()); n != 0 {
		t.Errorf("%d calls after a restart", n)
	}
}

// 11. The changes a card shows: for a PATCH or PUT the fields that differ, with what they are now
// and will be; for a create the fields given; for a delete none.
func TestChanges(t *testing.T) {
	f := newFixture(t)
	f.api.put("/knowledge/1", map[string]any{"id": 1, "type": "note", "title": "Old", "body": "Same", "status": "draft", "version": 4})
	for _, c := range []struct {
		name string
		a    Ask
		want []Change
	}{
		{"a PATCH", Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "interval_s": 30, "enabled": false}},
			[]Change{{"enabled", true, false}}},
		{"a PUT", Ask{Action: "PUT /knowledge/{id}", Args: map[string]any{"id": 1, "type": "note", "title": "New", "body": "Same"}},
			[]Change{{"title", "Old", "New"}}},
		{"a create", Ask{Action: "POST /checks", Args: map[string]any{"host": "web1", "name": "ping", "type": "ping"}},
			[]Change{{"host", nil, "web1"}, {"name", nil, "ping"}, {"type", nil, "ping"}}},
		{"a delete", Ask{Action: "DELETE /checks/{id}", Args: map[string]any{"id": 1}}, []Change{}},
	} {
		pl := f.build(t, carla, 1, c.a)
		if got := pl.Items[0].Changes; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// 12. 500 items are made in under two seconds and read back whole (Service.read: two queries).
func TestFiveHundredItems(t *testing.T) {
	f := newFixture(t)
	a := Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"interval_s": 60}}
	for i := 1; i <= MaxItems; i++ {
		f.api.put("/checks/"+strconv.Itoa(i), check(i))
		a.Items = append(a.Items, map[string]any{"id": i})
	}
	start := time.Now()
	pl := f.build(t, carla, 1, a)
	built := time.Since(start)
	if built > 2*time.Second {
		t.Errorf("500 items took %v", built)
	}
	start = time.Now()
	if got := f.get(t, carla, pl.ID); len(got.Items) != MaxItems || got.Items[499].Name != "web500/ping" {
		t.Fatalf("%d items read", len(got.Items))
	}
	t.Logf("built in %v, read in %v", built, time.Since(start))
	a.Items = append(a.Items, map[string]any{"id": 1})
	if _, err := f.s.Build(ctx, carla, 1, a); !errors.As(err, new(*Refusal)) {
		t.Errorf("501 items: %v", err)
	}
}

// 13. accept_rewrites: each draft rewritten is accepted, then confirmed with what the acceptance
// answered. A resolution without its fix is shown, cannot be chosen and says what is missing.
// Accepted and not confirmed, an item fails saying it was rewritten and still waits.
func TestAcceptRewrites(t *testing.T) {
	for _, c := range []struct {
		name          string
		confirmFails  bool
		states, entry string
	}{
		{"both calls answer", false, "done done left", "confirmed"},
		{"the confirmation fails", true, "done failed left", "draft"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			for i, typ := range []string{"note", "resolution", "resolution"} {
				f.api.put("/knowledge/"+strconv.Itoa(i+1), map[string]any{"id": i + 1, "type": typ, "title": "Draft " + strconv.Itoa(i+1), "body": "old",
					"fields": map[string]any{}, "subjects": []string{"host:web1"}, "incidents": []int{}, "status": "draft", "version": 1})
			}
			var confirms []call
			f.api.when(knowledgeRoutes(f, c.confirmFails, &confirms))
			rw := f.build(t, ana, 2, Ask{Action: knowledgeRewrite, ForEach: &Each{Action: "GET /knowledge", Args: map[string]any{"status": "draft"}, As: map[string]string{"id": "id"}}})
			if err := f.s.Start(ctx, ana, rw.ID); err != nil {
				t.Fatal(err)
			}
			f.s.Wait()
			pl := f.build(t, ana, 2, Ask{Action: "accept_rewrites", Args: map[string]any{"plan": rw.ID}})
			third := pl.Items[2]
			if third.Chosen || third.State != Left || third.Detail == nil || third.Detail.Code != "missing_field" || third.Detail.Params["field"] != "fix" {
				t.Fatalf("a resolution without its fix: %+v", third)
			}
			if ch := pl.Items[0].Changes; len(ch) != 3 || ch[0] != (Change{"title", "Draft 1", "Better 1"}) || ch[2] != (Change{"fields.fix", "", "restart it"}) {
				t.Errorf("changes of the first: %+v", ch)
			}
			got := f.approve(t, ana, pl.ID, Decision{})
			if states(got) != c.states {
				t.Fatalf("items %s, want %s", states(got), c.states)
			}
			for _, k := range confirms {
				if k.Version != "2" || k.Body["title"] != "Better "+strings.Split(k.Path, "/")[2] || k.As != "ana" {
					t.Errorf("confirmed %+v, want the accepted entry at version 2", k)
				}
			}
			if len(confirms) != 2 {
				t.Errorf("%d confirmations", len(confirms))
			}
			if c.confirmFails {
				if d := got.Items[1].Detail; d == nil || d.Code != "rewritten_not_confirmed" {
					t.Errorf("detail %+v", d)
				}
			}
			if e := f.api.get("/knowledge/2"); e["status"] != c.entry || e["title"] != "Better 2" {
				t.Errorf("the second entry: %v", e)
			}
			if e := f.api.get("/knowledge/3"); e["title"] != "Draft 3" {
				t.Errorf("the draft without its fix was touched: %v", e)
			}
		})
	}
}

// knowledgeRoutes answers a rewrite with a proposal (the third without its fix), an acceptance by
// applying it and a confirmation by confirming, or with a 500 for the second when it should fail.
func knowledgeRoutes(f *fixture, confirmFails bool, confirms *[]call) func(c call) (int, any, bool) {
	return func(c call) (int, any, bool) {
		parts := strings.Split(c.Path, "/") // "", "knowledge", id, …
		if c.Method != http.MethodPost || len(parts) < 4 {
			return 0, nil, false
		}
		id, entry := parts[2], "/knowledge/"+parts[2]
		e := f.api.get(entry)
		switch strings.Join(parts[3:], "/") {
		case "rewrite":
			fix := "restart it"
			if id == "3" {
				fix = ""
			}
			return http.StatusOK, map[string]any{"rewrite": "r" + id, "title": "Better " + id, "body": "new", "fields": map[string]any{"fix": fix}}, true
		case "rewrite/accept":
			if c.Body["rewrite"] != "r"+id || c.Version != text(e["version"]) {
				return http.StatusConflict, map[string]any{"code": "rewrite_expired"}, true
			}
			f.api.set(entry, "title", "Better "+id)
			f.api.set(entry, "version", e["version"].(float64)+1)
			return http.StatusOK, f.api.get(entry), true
		case "confirm":
			*confirms = append(*confirms, c)
			if confirmFails && id == "2" {
				return http.StatusInternalServerError, map[string]any{"code": "internal_error"}, true
			}
			f.api.set(entry, "status", "confirmed")
			return http.StatusOK, f.api.get(entry), true
		}
		return 0, nil, false
	}
}

// Prune removes what was decided more than its retention ago, and keeps what waits or runs.
func TestPrune(t *testing.T) {
	f := newFixture(t)
	old := f.build(t, carla, 1, threeChecks)
	if err := f.s.Decide(ctx, carla, Interface, old.ID, Decision{}); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(31 * 24 * time.Hour)
	fresh := f.build(t, carla, 1, threeChecks)
	if n, err := f.s.Prune(ctx, 30*24*time.Hour); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if _, err := f.s.Get(ctx, carla, old.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the old plan: %v", err)
	}
	if _, err := f.s.Get(ctx, carla, fresh.ID); err != nil {
		t.Errorf("the fresh plan: %v", err)
	}
}

// What the review of the engine found: a create offers the secrets the agent did not name, and
// refuses to run without the ones it cannot do without.
func TestSecretsAreOffered(t *testing.T) {
	f := newFixture(t)
	user := f.build(t, carla, 1, Ask{Action: "POST /users", Args: map[string]any{"username": "bia", "role": "operator"}})
	if !slices.Equal(user.Secrets, []Secret{{"password", true}}) {
		t.Fatalf("a new user asks for %v", user.Secrets)
	}
	if err := f.s.Decide(ctx, carla, Interface, user.ID, Decision{Approve: true}); !errors.Is(err, ErrSecretMissing) {
		t.Errorf("a user without a password: %v", err)
	}
	check := f.build(t, carla, 1, Ask{Action: "POST /checks", Args: map[string]any{"name": "http", "type": "http"}})
	if !slices.Equal(check.Secrets, []Secret{{"secret", false}}) {
		t.Fatalf("a new check offers %v", check.Secrets)
	}
	f.approve(t, carla, check.ID, Decision{Secrets: map[string]string{"secret": " "}})
	if w := f.api.writes(); len(w) != 1 || w[0].Body["secret"] != nil {
		t.Errorf("left empty, the route got %+v", w)
	}
}

// Another conflict than the version's is the route's refusal, not the object having changed.
func TestOtherConflictIsARefusal(t *testing.T) {
	for code, want := range map[string]string{"version_conflict": Skipped, "name_taken": Failed} {
		raw, _ := json.Marshal(map[string]string{"code": code})
		state, d := outcome(http.StatusConflict, raw, nil)
		if state != want || d.Params["code"] != code {
			t.Errorf("409 %s: %s %+v", code, state, d)
		}
	}
}

// A path argument is an object's name, never another address.
func TestPathArgumentIsAName(t *testing.T) {
	f := newFixture(t)
	for _, name := range []any{"..", ".", "", "../users/1", "a//b"} {
		var r *Refusal
		if _, err := f.s.Build(ctx, carla, 1, Ask{Action: "DELETE /hosts/{name}", Args: map[string]any{"name": name}}); !errors.As(err, &r) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if n := len(f.api.writes()); n != 0 {
		t.Errorf("%d writes", n)
	}
}

// A reading with a limit of its own is asked for all a plan may hold, not for its default page.
func TestForEachIsNotCutByADefault(t *testing.T) {
	f := newFixture(t)
	f.api.when(func(c call) (int, any, bool) {
		if id, ok := strings.CutPrefix(c.Path, "/incidents/"); ok {
			return http.StatusOK, map[string]any{"id": id, "root_name": "web" + id}, true
		}
		if c.Path != "/incidents" {
			return 0, nil, false
		}
		n, _ := strconv.Atoi(cmp.Or(c.Query.Get("limit"), "100"))
		list := make([]map[string]any, min(n, 180))
		for i := range list {
			list[i] = map[string]any{"id": i + 1, "root_name": "x", "version": 1}
		}
		return http.StatusOK, list, true
	})
	pl, err := f.s.Build(ctx, carla, 1, Ask{Action: "POST /incidents/{id}/ack", ForEach: &Each{Action: "GET /incidents", As: map[string]string{"id": "id"}}})
	if err != nil || len(pl.Items) != 180 || pl.Items[2].Name != "web3" {
		t.Errorf("%d items, want 180, the third called web3 (%v)", len(pl.Items), err)
	}
}

// A host or a check that is not there is refused before anybody is asked to approve it.
func TestWhatIsNamedExists(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"object": "host:gpu1", "kind": "switch"}, `no host "gpu1"`},
		{map[string]any{"object": "check:99", "kind": "switch"}, `no check "99"`},
		{map[string]any{"object": "host:web1", "kind": "switch"}, ""},
		{map[string]any{"object": "check:2", "kind": "switch"}, ""},
	} {
		_, err := f.s.Build(ctx, carla, 1, Ask{Action: "POST /maintenance", Args: c.args})
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// What a route says of a refusal is kept with the item and told to the agent, so it never carries
// what the person typed.
func TestARefusalThatRepeatsASecret(t *testing.T) {
	f := newFixture(t)
	says := "Not valid."
	f.api.when(func(c call) (int, any, bool) {
		return http.StatusBadRequest, map[string]any{"code": "invalid", "message": says}, c.Method != http.MethodGet
	})
	ask := Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "secret": "x"}}
	d := Decision{Secrets: map[string]string{"secret": "typed-7731"}}
	if got := f.approve(t, carla, f.build(t, carla, 1, ask).ID, d); got.Items[0].Detail.Params["message"] != says {
		t.Errorf("the route's reason is lost: %+v", got.Items[0].Detail)
	}
	says = `"typed-7731" is not valid.`
	if got := f.approve(t, carla, f.build(t, carla, 1, ask).ID, d); got.Items[0].State != Failed || got.Items[0].Detail.Params["message"] != "" {
		t.Errorf("the secret is kept: %+v", got.Items[0].Detail)
	}
}

// What an action made and nobody came for is forgotten when it is due, read or not.
func TestWhatWasMadeIsForgotten(t *testing.T) {
	f := newFixture(t)
	f.s.keepMade(7, carla.ID, 1, []byte(`{"token":"t"}`))
	if _, err := f.s.ExpireDue(ctx); err != nil || len(f.s.made) != 1 {
		t.Fatalf("%d kept, %v", len(f.s.made), err)
	}
	f.clk.Advance(MadeLife)
	if _, err := f.s.ExpireDue(ctx); err != nil || len(f.s.made) != 0 {
		t.Errorf("%d kept after its time, %v", len(f.s.made), err)
	}
}

// A limit the agent gave is the number of objects it gets, not the size of a page.
func TestForEachKeepsItsLimit(t *testing.T) {
	f := newFixture(t)
	f.api.when(func(c call) (int, any, bool) {
		if id, ok := strings.CutPrefix(c.Path, "/incidents/"); ok {
			return http.StatusOK, map[string]any{"id": id, "root_name": "web" + id}, true
		}
		n, _ := strconv.Atoi(cmp.Or(c.Query.Get("limit"), "100"))
		list := make([]map[string]any, min(n, 30))
		for i := range list {
			list[i] = map[string]any{"id": i + 1}
		}
		return http.StatusOK, map[string]any{"items": list, "total": 30}, true
	})
	pl := f.build(t, carla, 1, Ask{Action: "POST /incidents/{id}/ack", ForEach: &Each{Action: "GET /incidents", Args: map[string]any{"limit": 5}, As: map[string]string{"id": "id"}}})
	if len(pl.Items) != 5 {
		t.Errorf("%d items, want the 5 asked for", len(pl.Items))
	}
}

// A restart forgets the rewrites, not what was approved: the entry is confirmed as the card showed it.
func TestAcceptRewritesAfterARestart(t *testing.T) {
	f := newFixture(t)
	f.api.put("/knowledge/1", map[string]any{"id": 1, "type": "resolution", "title": "Draft", "body": "same", "fields": map[string]any{"symptom": "no ping", "fix": "reboot"},
		"subjects": []string{"host:web1"}, "incidents": []int{7}, "status": "draft", "version": 3})
	var confirmed call
	f.api.when(func(c call) (int, any, bool) {
		switch {
		case strings.HasSuffix(c.Path, "/rewrite"):
			return http.StatusOK, map[string]any{"rewrite": "r1", "title": "Better", "body": "same", "fields": map[string]any{"symptom": "no ping", "fix": "rebooted it"}}, true
		case strings.HasSuffix(c.Path, "/accept"):
			return http.StatusConflict, map[string]any{"code": "rewrite_expired"}, true
		case strings.HasSuffix(c.Path, "/confirm"):
			confirmed = c
			return http.StatusOK, map[string]any{"id": 1}, true
		}
		return 0, nil, false
	})
	rw := f.build(t, ana, 2, Ask{Action: knowledgeRewrite, Items: []map[string]any{{"id": 1}}})
	if err := f.s.Start(ctx, ana, rw.ID); err != nil {
		t.Fatal(err)
	}
	f.s.Wait()
	got := f.approve(t, ana, f.build(t, ana, 2, Ask{Action: "accept_rewrites", Args: map[string]any{"plan": rw.ID}}).ID, Decision{})
	if states(got) != "done" {
		t.Fatalf("%s %+v", states(got), got.Items[0].Detail)
	}
	want := map[string]any{"type": "resolution", "title": "Better", "body": "same", "fields": map[string]any{"symptom": "no ping", "fix": "rebooted it"},
		"subjects": []any{"host:web1"}, "incidents": []any{7.0}}
	if confirmed.Version != "3" || !reflect.DeepEqual(confirmed.Body, want) {
		t.Errorf("confirmed at %s: %v", confirmed.Version, confirmed.Body)
	}
}

// The card of rewritten drafts waits as long as the rewrites do, and a decision after that is
// refused as expired, on the screen and in Telegram alike (#695).
func TestRewritesCardExpiresWithTheRewrites(t *testing.T) {
	f := newFixture(t)
	pl, err := f.s.ProposeRewrites(ctx, "ops", []Draft{{ID: 1, Version: 3, Type: "resolution", Title: "Draft", Body: "old",
		Fields: map[string]string{"symptom": "no ping", "fix": "reboot"}, Rewrite: "r1", NewTitle: "Better", NewBody: "new",
		NewFields: map[string]string{"symptom": "no ping", "fix": "rebooted it"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !pl.ExpiresAt.Equal(f.clk.Now().Add(RewriteLife)) {
		t.Errorf("the card expires %v", pl.ExpiresAt)
	}
	f.clk.Advance(RewriteLife + time.Minute)
	if err := f.s.Decide(ctx, ana, Interface, pl.ID, Decision{Approve: true}); !errors.Is(err, ErrExpired) {
		t.Errorf("decided after a day: %v", err)
	}
}
