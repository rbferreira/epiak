// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/internal/watch"
)

// incidentOf is the newest incident of an object by its name, in a state ("" for any).
func incidentOf(t *testing.T, database *db.DB, name, state string) int64 {
	t.Helper()
	list, err := incident.List(context.Background(), database, incident.Filter{State: state, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	for _, in := range list {
		if in.RootName == name && in.ID > id {
			id = in.ID
		}
	}
	if id == 0 {
		t.Fatalf("no %s incident of %s", state, name)
	}
	return id
}

func TestShowcaseCitedAnswerOnTheOpenIncident(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, _ := showcase(t)
	id := incidentOf(t, database, "git1/http", "open")
	c, err := (&cause.Store{DB: database, Clock: clock.NewFake(time.Now())}).Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if c.Model == nil || *c.Model != CannedModel || c.ModelText == nil || len(c.ModelAnswer) == 0 {
		t.Fatalf("the open incident has no canned answer: model %v, text %v", c.Model, c.ModelText)
	}
	var ans ai.CitedAnswer
	if err := json.Unmarshal(c.ModelAnswer, &ans); err != nil {
		t.Fatal(err)
	}
	if !ans.Structured || ans.Confidence != "medium" || ans.Dropped != 1 || len(ans.Claims) < 3 {
		t.Errorf("answer: structured %v, confidence %q, dropped %d, %d claims", ans.Structured, ans.Confidence, ans.Dropped, len(ans.Claims))
	}
	refs := map[string]bool{}
	for _, cand := range c.Candidates {
		refs[cand.Ref] = true
	}
	kinds, onRules := map[string]bool{}, false
	for _, cl := range ans.Claims {
		if len(cl.Facts) == 0 || cl.Text == "" {
			t.Errorf("claim without facts: %+v", cl)
		}
		for _, f := range cl.Facts {
			kinds[f.Kind] = true
			onRules = onRules || refs[f.ID] // the page shows these in the reader's language
			if f.Text == "" {
				t.Errorf("fact %s has no words", f.ID)
			}
		}
		for _, host := range []string{"proxy1"} { // the invented claim was left out
			if strings.Contains(cl.Text, host) {
				t.Errorf("an unsupported claim was kept: %q", cl.Text)
			}
		}
	}
	for _, k := range []string{"incident", "knowledge", "audit", "chart"} {
		if !kinds[k] {
			t.Errorf("no claim cites a fact of kind %s: %v", k, kinds)
		}
	}
	if !onRules {
		t.Error("no claim cites one of the rules' candidates")
	}
}

func TestShowcaseWatchesAFixThatHeldAndOneThatRuns(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, _ := showcase(t)
	type row struct {
		state, source, note, by string
		passes                  int
	}
	watches := func(id int64) map[string]row {
		rows, err := database.Read().QueryContext(ctx, `SELECT state, source, IFNULL(note, ''), IFNULL(started_by, ''), passes
			FROM incident_watches WHERE incident_id = ?`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		out := map[string]row{}
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.state, &r.source, &r.note, &r.by, &r.passes); err != nil {
				t.Fatal(err)
			}
			out[r.state] = r
		}
		return out
	}
	events := func(id int64) map[string]bool {
		d, err := incident.Get(ctx, database, id)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, e := range d.Timeline {
			out[e.Kind] = true
		}
		return out
	}
	dbInc := incidentOf(t, database, "db1/postgres", "resolved")
	held := watches(dbInc)[watch.Held]
	if held.source != watch.FromPerson || held.note != dbNote || held.by != "admin" || held.passes < 15 {
		t.Errorf("the database's fix: %+v", watches(dbInc))
	}
	for _, k := range []string{"acknowledged", "watch_started", "fix_held"} {
		if !events(dbInc)[k] {
			t.Errorf("the database incident's timeline has no %s", k)
		}
	}
	// Its timeline is in the order things happened: taken and watched, resolved, then held.
	rows, err := database.Read().QueryContext(ctx, `SELECT kind, at FROM incident_events WHERE incident_id = ? ORDER BY id`, dbInc)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	prev := ""
	for rows.Next() {
		var kind, at string
		if err := rows.Scan(&kind, &at); err != nil {
			t.Fatal(err)
		}
		if at < prev {
			t.Errorf("%s at %s comes after an event at %s", kind, at, prev)
		}
		prev = at
		kinds = append(kinds, kind)
	}
	_ = rows.Close()
	if got := strings.Join(kinds, ","); got != "opened,acknowledged,watch_started,resolved,fix_held" {
		t.Errorf("the database incident's timeline: %s", got)
	}
	gitInc := incidentOf(t, database, "git1/http", "open")
	got := watches(gitInc)
	if w := got[watch.Watching]; w.note != gitNote || w.by != "admin" {
		t.Errorf("the git incident's watch: %+v", got)
	}
	if p := got[watch.Proposed]; p.source != watch.FromModel {
		t.Errorf("the answer's proposal was not kept: %+v", got)
	}
	var acked string
	if err := database.Read().QueryRowContext(ctx, `SELECT IFNULL(acknowledged_by, '') FROM incidents WHERE id = ?`, gitInc).Scan(&acked); err != nil || acked != "admin" {
		t.Errorf("the git incident was not taken: %q %v", acked, err)
	}
	var audits int
	if err := database.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log WHERE action IN ('incident.watch_start', 'incident.watch_held', 'incident.acknowledge')`).
		Scan(&audits); err != nil || audits < 5 {
		t.Errorf("audit entries of the watches: %d %v", audits, err)
	}
}

func TestShowcaseHasNoProviderAndSpentNothing(t *testing.T) {
	ctx := context.Background()
	_, database, _, _, _ := showcase(t)
	for _, q := range []string{`SELECT COUNT(*) FROM ai_provider`, `SELECT COUNT(*) FROM ai_calls`} {
		var n int
		if err := database.Read().QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d %v", q, n, err)
		}
	}
	var on int
	if err := database.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_features WHERE enabled = 1`).Scan(&on); err != nil || on != 0 {
		t.Errorf("AI features on: %d %v", on, err)
	}
}

func TestScenarioQueryAnswersCheckResultsAMinuteApart(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	sc := Build(now, 30*24*time.Hour)
	o, ok := (&Demo{Scenario: sc}).outageOf("db1", "postgres", false)
	if !ok {
		t.Fatal("no database outage")
	}
	q := scenarioQuery{sc}
	cases := []struct {
		name, qs string
		at       time.Time
		want     []float64
	}{
		{"during the outage", `epiak_check_up{check="postgres",host="db1"}[180s]`, o.from.Add(10 * time.Minute), []float64{0, 0, 0}},
		{"as it ends", `epiak_check_up{check="postgres",host="db1"}[180s]`, o.to.Add(time.Minute), []float64{0, 1, 1}},
		{"between minutes", `epiak_check_up{check="postgres",host="db1"}[120s]`, o.to.Add(90 * time.Second), []float64{1, 1}},
		{"another series", `epiak_check_latency_seconds{check="postgres",host="db1"}[180s]`, o.to, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := q.Raw(context.Background(), c.qs, c.at)
			if err != nil {
				t.Fatal(err)
			}
			if c.want == nil {
				if len(got) != 0 {
					t.Errorf("answered %v", got)
				}
				return
			}
			if len(got) != 1 || len(got[0].Values) != len(c.want) {
				t.Fatalf("got %+v, want %v", got, c.want)
			}
			for i, v := range c.want {
				if got[0].Values[i] != v || got[0].Times[i]%60000 != 0 {
					t.Errorf("sample %d: %v at %d, want %v", i, got[0].Values[i], got[0].Times[i], v)
				}
			}
		})
	}
}

func TestCannedCauseCitesOnlyWhatTheDocumentHas(t *testing.T) {
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	fact := func(id, kind, text string) knowledge.Fact {
		return knowledge.Fact{ID: id, Kind: kind, At: &at, Text: text}
	}
	full := map[string]knowledge.Fact{}
	for _, f := range []knowledge.Fact{
		fact("incident:7", "incident", "Incident #7 git1/http"), fact("incident:9", "incident", "Incident #9 git1/http"),
		fact("event:40", "event", "2026-11-20 12:00 UTC opened · reason=@http_status|503|200-299"), fact("knowledge:2", "knowledge", "Git 503 after a restart"),
		fact("chart:git1/cpu@1700000000", "chart", "CPU of git1 out of its range"), fact("audit:5", "audit", "check changed"),
	} {
		full[f.ID] = f
	}
	cases := []struct {
		name            string
		facts           map[string]knowledge.Fact
		claims, dropped int
		confidence      string
	}{
		{"every fact in the document", full, 4, 1, "medium"},
		{"an empty document", map[string]knowledge.Fact{}, 0, 1, "low"},
		{"only the past incidents", map[string]knowledge.Fact{"incident:7": full["incident:7"], "incident:9": full["incident:9"]}, 2, 1, "medium"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ans, ok := ai.ReadCited(cannedCause(c.facts, cannedRefs{opened: "event:40", change: "audit:5", past: []int64{7, 9}, checkID: 3}), c.facts)
			if !ok || !ans.Structured {
				t.Fatalf("the canned answer cannot be read: %v %+v", ok, ans)
			}
			if len(ans.Claims) != c.claims || ans.Dropped != c.dropped || ans.Confidence != c.confidence {
				t.Errorf("claims %d dropped %d confidence %q, want %d %d %q", len(ans.Claims), ans.Dropped, ans.Confidence, c.claims, c.dropped, c.confidence)
			}
			for _, cl := range ans.Claims {
				for _, f := range cl.Facts {
					if _, ok := c.facts[f.ID]; !ok || f.ID == "incident:12" {
						t.Errorf("cites %s, which it should not", f.ID)
					}
				}
			}
			if ans.Watch == nil || ans.Watch.Condition != "passes" || ans.Watch.Fact != "object:check:3" {
				t.Errorf("proposal: %+v", ans.Watch)
			}
		})
	}
}

// TestCannedCauseIsAnchoredToItsIncident: a document with two candidates of each kind, ids across a
// digit boundary, and the fact the invented claim names under its old id (review of spec 097). The
// claims cite this incident's opening and the change to its check, and the invented claim is
// always left out.
func TestCannedCauseIsAnchoredToItsIncident(t *testing.T) {
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	fact := func(id, kind, text string) knowledge.Fact {
		return knowledge.Fact{ID: id, Kind: kind, At: &at, Text: text}
	}
	facts := map[string]knowledge.Fact{}
	for _, f := range []knowledge.Fact{
		fact("event:9", "event", "2026-11-20 12:00 UTC opened · reason=@http_status|503|200-299"),
		fact("event:10", "event", "2026-11-19 10:00 UTC opened · reason=@refused"),
		fact("audit:9", "audit", "git1/http changed by admin"), fact("audit:10", "audit", "db1 changed by admin"),
		fact("host_event:proxy1/1", "host_event", "proxy1 rebooted"), fact("incident:7", "incident", "#7 git1/http"),
	} {
		facts[f.ID] = f
	}
	refs := cannedRefs{opened: "event:9", change: "audit:9", past: []int64{7}, checkID: 3}
	ans, ok := ai.ReadCited(cannedCause(facts, refs), facts)
	if !ok {
		t.Fatal("the canned answer cannot be read")
	}
	cited := map[string]bool{}
	for _, c := range ans.Claims {
		for _, f := range c.Facts {
			cited[f.ID] = true
		}
	}
	for id, want := range map[string]bool{"event:9": true, "audit:9": true, "event:10": false, "audit:10": false, "host_event:proxy1/1": false} {
		if cited[id] != want {
			t.Errorf("cites %s: %v, want %v", id, cited[id], want)
		}
	}
	if ans.Dropped != 1 {
		t.Errorf("dropped %d, want 1", ans.Dropped)
	}
}

// allUp answers the watch service's reads of check results with a pass a minute: the check is
// fixed.
type allUp struct{ scenarioQuery }

func (allUp) Raw(_ context.Context, qs string, at time.Time) ([]query.Series, error) {
	m := checkUp.FindStringSubmatch(qs)
	if m == nil {
		return nil, nil
	}
	secs, _ := strconv.Atoi(m[3])
	s := query.Series{}
	for t := at.Add(-time.Duration(secs) * time.Second).Truncate(time.Minute).Add(time.Minute); !t.After(at); t = t.Add(time.Minute) {
		s.Times, s.Values = append(s.Times, t.UnixMilli()), append(s.Values, 1)
	}
	return []query.Series{s}, nil
}

// TestDefaultSpanAnswerAndProposal seeds the default three months (review of spec 097): the
// answer cites the open incident's own opening and the change to its check, the invented claim is
// left out, and the proposal, accepted as "Watch this instead" does, watches the check itself and
// holds once it has passed twenty times in a row.
func TestDefaultSpanAnswerAndProposal(t *testing.T) {
	if testing.Short() {
		t.Skip("writes three months of samples")
	}
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Minute)
	d, err := Seed(ctx, Options{DataDir: dir, Now: now, Span: 90 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	id := incidentOf(t, database, "git1/http", "open")
	c, err := (&cause.Store{DB: database, Clock: clock.NewFake(now)}).Get(ctx, id)
	if err != nil || len(c.ModelAnswer) == 0 {
		t.Fatalf("no answer: %v", err)
	}
	var ans ai.CitedAnswer
	if err := json.Unmarshal(c.ModelAnswer, &ans); err != nil {
		t.Fatal(err)
	}
	git, _ := d.outageOf("git1", "http", true)
	refs, err := d.refsOf(ctx, database, id, d.ids["git1/http"], git.from.Add(inventory.DefaultConfirmS*time.Second))
	if err != nil || refs.opened == "" || refs.change == "" {
		t.Fatalf("refs %+v %v", refs, err)
	}
	cited := map[string]bool{}
	for _, cl := range ans.Claims {
		for _, f := range cl.Facts {
			cited[f.ID] = true
			if (f.Kind == "event" && f.ID != refs.opened) || (f.Kind == "audit" && f.ID != refs.change) {
				t.Errorf("cites %s (%s), which is not this incident's", f.ID, f.Text)
			}
		}
	}
	if !cited[refs.opened] || !cited[refs.change] || ans.Dropped != 1 || len(ans.Claims) != 4 {
		t.Errorf("opening %s %v, change %s %v, dropped %d, %d claims", refs.opened, cited[refs.opened], refs.change, cited[refs.change], ans.Dropped, len(ans.Claims))
	}

	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	inv := inventory.New(database, clock.NewFake(now), sealer)
	k, err := d.newAIKit(ctx, database, inv, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(now.Add(time.Minute))
	ws := k.watches(d.Scenario, clk)
	ws.Query = allUp{}
	w, err := ws.Accept(ctx, id, "", "admin")
	if err != nil {
		t.Fatalf("accepting the proposal: %v", err)
	}
	if w.Kind != watch.CheckPasses || w.Target != fmt.Sprintf("check:%d", d.ids["git1/http"]) || w.Times == nil || *w.Times != 20 || w.Source != watch.FromModel {
		t.Fatalf("the accepted watch: %+v", w)
	}
	steps := 0
	for ; steps < 40; steps++ {
		clk.Advance(watch.Every)
		if err := ws.Step(ctx); err != nil {
			t.Fatal(err)
		}
		var state string
		var passes int
		if err := database.Read().QueryRowContext(ctx, `SELECT state, passes FROM incident_watches WHERE id = ?`, w.ID).Scan(&state, &passes); err != nil {
			t.Fatal(err)
		}
		if state == watch.Held {
			if passes < 20 {
				t.Errorf("held after %d passes", passes)
			}
			break
		}
	}
	if steps >= 40 {
		t.Error("the accepted proposal never held")
	}
}
