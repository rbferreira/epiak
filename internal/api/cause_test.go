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
)

// TestProbableCauseOnTheIncident is spec 010's FR-015 and FR-020 through the API: the cause in the
// reader's language, rated by operators, refused for viewers and for incidents without one.
func TestProbableCauseOnTheIncident(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:pve1", true, "no reply to ping", e.clock.Now())
	}
	id := int64(a.do("GET", "/incidents", nil).list[0].(map[string]any)["id"].(float64))
	path := fmt.Sprintf("/incidents/%d", id)
	if r := a.do("GET", path, nil); r.body["probable_cause"] != nil || r.body["cause_rating"] != nil {
		t.Fatalf("no cause yet: %v %v", r.body["probable_cause"], r.body["cause_rating"])
	}
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("POST", path+"/cause/rating", map[string]any{"verdict": "up"}), 409, "no_probable_cause")

	c := cause.Cause{IncidentID: id, FoundAt: e.clock.Now(), Candidates: []cause.Candidate{{Kind: cause.Change, At: e.clock.Now().Add(-20 * time.Minute),
		Ref: "audit:1", Params: map[string]string{"who": "alex", "action": "host.update", "object": "pve1", "minutes": "20"}}}}
	if err := e.api.Causes.Save(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	r := a.do("GET", path, nil, "Accept-Language", "pt-BR")
	pc, _ := r.body["probable_cause"].(map[string]any)
	cands, _ := pc["candidates"].([]any)
	if len(cands) != 1 || !strings.Contains(cands[0].(map[string]any)["text"].(string), "pve1 alterado por alex, 20 min antes") {
		t.Fatalf("probable cause: %v", r.body["probable_cause"])
	}

	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("POST", path+"/cause/rating", map[string]any{"verdict": "up"}), 403, "forbidden")
	e.expect(op.do("POST", path+"/cause/rating", map[string]any{"verdict": "maybe"}), 400, "invalid_choice")
	r = op.do("POST", path+"/cause/rating", map[string]any{"verdict": "down"})
	e.expect(r, 200, "")
	if r.body["source"] != "rules" || r.body["rated_by"] != "op" {
		t.Errorf("rating: %v", r.body)
	}
	if err := e.api.Causes.SetModelText(context.Background(), id, "PostgreSQL ran out of memory.", "fake-1"); err != nil {
		t.Fatal(err)
	}
	e.expect(a.do("POST", path+"/cause/rating", map[string]any{"verdict": "up"}), 200, "")
	r = a.do("GET", path, nil)
	if rt, _ := r.body["cause_rating"].(map[string]any); rt["verdict"] != "up" || rt["source"] != "fake-1" || rt["rated_by"] != "admin" {
		t.Errorf("latest rating: %v", r.body["cause_rating"])
	}
	if pc, _ := r.body["probable_cause"].(map[string]any); pc["model_text"] != "PostgreSQL ran out of memory." || pc["model"] != "fake-1" {
		t.Errorf("model text: %v", pc)
	}
	if r := a.do("GET", "/audit?action=incident.cause_rating", nil); len(r.list) != 2 {
		t.Errorf("audit: %v", r.list)
	}
}
