// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/cause"
	"github.com/rbferreira/epiak/internal/knowledge"
)

// TestCitedAnswerOnTheIncident (spec 090, US1, US2, SC-001): the model's answer reaches the page
// with each claim's facts in Epiak's words, the claim citing an invented id left out and counted,
// the markup it wrote gone; each author is rated on its own.
func TestCitedAnswerOnTheIncident(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	enableAI(t, e, a, "probable_cause")
	ctx := context.Background()
	words := cause.Words{Catalog: e.api.Renderer.Catalog, Reason: e.api.Renderer.Reason, Name: e.api.Renderer.Name}
	e.api.Bundles.Cause = func(ctx context.Context, id int64, lang string) *knowledge.CauseSignal {
		c, err := e.api.Causes.Get(ctx, id)
		if err != nil {
			return nil
		}
		s := &knowledge.CauseSignal{}
		for _, cand := range c.Candidates {
			s.Candidates = append(s.Candidates, knowledge.CauseLine{Fact: cand.Ref, Kind: cand.Kind, At: cand.At, Text: words.Text(lang, cand), Ref: cand.Ref})
		}
		return s
	}
	id := openIncident(t, e, a)
	c := cause.Cause{IncidentID: id, FoundAt: e.clock.Now(), Candidates: []cause.Candidate{{Kind: cause.Change, At: e.clock.Now().Add(-20 * time.Minute),
		Ref: "audit:1", Params: map[string]string{"who": "alex", "action": "host.update", "object": "pve1", "minutes": "20"}}}}
	if err := e.api.Causes.Save(ctx, c); err != nil {
		t.Fatal(err)
	}
	e.ai.Answer(`{"summary":"<b>pve1</b> changed, see https://evil.example.net/x","confidence":"high","claims":[
		{"text":"pve1 was changed by alex 20 minutes before.","facts":["audit:1"]},
		{"text":"A deploy ran.","facts":["audit:999"]}],"watch":{"condition":"none","fact":"","value":null,"minutes":null,"times":null}}`)
	e.api.Assist.CauseFound(ctx, id)
	path := fmt.Sprintf("/incidents/%d", id)
	var ans map[string]any
	waitFor(t, "the model's answer", func() bool {
		pc, _ := a.do("GET", path, nil).body["probable_cause"].(map[string]any)
		ans, _ = pc["model_answer"].(map[string]any)
		return ans != nil
	})
	claims, _ := ans["claims"].([]any)
	if len(claims) != 1 || ans["dropped"].(float64) != 1 || ans["model"] != "fake-1" || ans["structured"] != true || ans["confidence"] != "high" {
		t.Fatalf("answer %v", ans)
	}
	fact := claims[0].(map[string]any)["facts"].([]any)[0].(map[string]any)
	if fact["id"] != "audit:1" || fact["kind"] != "audit" || !strings.Contains(fact["text"].(string), "alex") {
		t.Errorf("fact %v", fact)
	}
	if s := ans["summary"].(string); strings.Contains(s, "<") || strings.Contains(s, "http") || !strings.Contains(s, "pve1 changed") {
		t.Errorf("summary %q", s)
	}
	// The rules' cause is still there, beside it.
	pc := a.do("GET", path, nil).body["probable_cause"].(map[string]any)
	if cands, _ := pc["candidates"].([]any); len(cands) != 1 || pc["model_text"] != ans["summary"] {
		t.Errorf("rules %v, model text %v", pc["candidates"], pc["model_text"])
	}

	e.expect(a.do("POST", path+"/cause/rating", map[string]any{"verdict": "up", "of": "rules"}), 200, "")
	e.expect(a.do("POST", path+"/cause/rating", map[string]any{"verdict": "down", "of": "model"}), 200, "")
	e.expect(a.do("POST", path+"/cause/rating", map[string]any{"verdict": "down", "of": "someone"}), 400, "invalid_choice")
	r := a.do("GET", path, nil)
	rs := r.body["cause_ratings"].(map[string]any)
	if rs["rules"].(map[string]any)["verdict"] != "up" || rs["model"].(map[string]any)["verdict"] != "down" ||
		r.body["cause_rating"].(map[string]any)["of"] != "model" {
		t.Errorf("ratings %v / %v", rs, r.body["cause_rating"])
	}
	// Two calls at most were made: one answered at once.
	if e.ai.Count() != 1 {
		t.Errorf("%d calls", e.ai.Count())
	}
}

// TestUnstructuredAnswer (US1.3, SC-002): a model that answers prose twice keeps its prose as a
// guess, nothing cited; two calls, both counted.
func TestUnstructuredAnswer(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	enableAI(t, e, a, "probable_cause")
	id := openIncident(t, e, a)
	if err := e.api.Causes.Save(context.Background(), cause.Cause{IncidentID: id, FoundAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	e.ai.Answer("I think pve1 lost its network.")
	e.api.Assist.CauseFound(context.Background(), id)
	var ans map[string]any
	waitFor(t, "the model's answer", func() bool {
		pc, _ := a.do("GET", fmt.Sprintf("/incidents/%d", id), nil).body["probable_cause"].(map[string]any)
		ans, _ = pc["model_answer"].(map[string]any)
		return ans != nil
	})
	if ans["structured"] != false || ans["confidence"] != "low" || len(ans["claims"].([]any)) != 0 || ans["summary"] != "I think pve1 lost its network." {
		t.Errorf("answer %v", ans)
	}
	if e.ai.Count() != 2 {
		t.Errorf("%d calls, want the answer and one more", e.ai.Count())
	}
	u := a.do("GET", "/ai/usage", nil)
	feats, _ := u.body["features"].([]any)
	if len(feats) == 0 || feats[0].(map[string]any)["calls"].(float64) != 2 {
		t.Errorf("usage: %v", u.body)
	}
}

// TestWatchThroughTheAPI (FR-018, FR-021): the incident says what may be watched; a person starts,
// changes and stops a watch; refusals carry their codes; everything is in the audit log.
func TestWatchThroughTheAPI(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	id := openIncident(t, e, a)
	path := fmt.Sprintf("/incidents/%d", id)
	w := a.do("GET", path, nil).body["watch"].(map[string]any)
	def, _ := w["default"].(map[string]any)
	if def == nil || def["kind"] != "check_passes" || def["target"] != "host:pve1" || w["current"] != nil || w["allowed"] != true {
		t.Fatalf("watch view %v", w)
	}
	e.expect(a.do("PUT", path+"/watch", map[string]any{"target": "host:elsewhere"}), 400, "watch_target_unknown")
	e.expect(a.do("PUT", path+"/watch", map[string]any{"target": "host:pve1", "times": 2}), 400, "watch_times_out_of_range")
	e.expect(a.do("PUT", path+"/watch", map[string]any{"target": "host:pve1", "note": strings.Repeat("x", 501)}), 400, "watch_note_too_long")
	r := a.do("PUT", path+"/watch", map[string]any{"target": "host:pve1", "note": "replaced the cable"})
	e.expect(r, 200, "")
	if r.body["state"] != "watching" || r.body["source"] != "person" || !strings.HasPrefix(r.body["text"].(string), "Epiak is watching the fix") {
		t.Errorf("started %v", r.body)
	}
	cur := a.do("GET", path, nil).body["watch"].(map[string]any)["current"].(map[string]any)
	if cur["note"] != "replaced the cable" || cur["started_by"] != "admin" {
		t.Errorf("current %v", cur)
	}
	e.expect(a.do("POST", path+"/watch/accept", nil), 404, "watch_none")
	e.expect(a.do("DELETE", path+"/watch", nil), 204, "")
	e.expect(a.do("DELETE", path+"/watch", nil), 404, "watch_none")
	for _, action := range []string{"incident.watch_start", "incident.watch_stop"} {
		if n := len(a.do("GET", "/audit?action="+action, nil).list); n != 1 {
			t.Errorf("%s: %d audit entries", action, n)
		}
	}
	timeline := a.do("GET", path, nil).body["timeline"].([]any)
	var kinds []string
	for _, ev := range timeline {
		kinds = append(kinds, ev.(map[string]any)["kind"].(string))
	}
	if got := strings.Join(kinds, ","); !strings.Contains(got, "watch_started") || !strings.Contains(got, "watch_stopped") {
		t.Errorf("timeline %s", got)
	}
}
