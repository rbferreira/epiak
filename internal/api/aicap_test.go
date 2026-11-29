// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestAICap is spec 015 end to end: the cap is set on its screen's route and audited; past it the
// automatic cause is not asked and says why, while the Test button of a person still works; the
// first crossing is in the audit log once.
func TestAICap(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("GET", "/ai/cap", nil), 403, "forbidden")

	r := a.do("GET", "/ai/cap", nil)
	e.expect(r, 200, "")
	if r.body["state"] != "none" || r.body["monthly_tokens"].(float64) != 0 || r.body["month"] != e.clock.Now().UTC().Format("2006-01") {
		t.Fatalf("a fresh installation: %v", r.body)
	}
	version := fmt.Sprint(r.body["version"])
	e.expect(a.do("PUT", "/ai/cap", map[string]any{"monthly_tokens": 100}), 428, "if_match_required")
	e.expect(a.do("PUT", "/ai/cap", map[string]any{"monthly_tokens": -1}, "If-Match", version), 400, "out_of_range")
	e.expect(a.do("PUT", "/ai/cap", map[string]any{"monthly_tokens": 100}, "If-Match", "99"), 409, "version_conflict")
	r = a.do("PUT", "/ai/cap", map[string]any{"monthly_tokens": 100}, "If-Match", version)
	e.expect(r, 200, "")
	if r.body["monthly_tokens"].(float64) != 100 || r.body["state"] != "ok" {
		t.Fatalf("set: %v", r.body)
	}
	if l := a.do("GET", "/audit?action=ai.cap.update", nil).list; len(l) != 1 {
		t.Errorf("audit of the change: %d entries", len(l))
	}

	enableAI(t, e, a, "probable_cause")
	// A person's Test: 120 tokens, over the cap of 100, and it is answered.
	e.expect(a.do("POST", "/ai/provider/test", nil), 200, "")
	if r := a.do("GET", "/ai/cap", nil); r.body["state"] != "reached" || r.body["used"].(float64) != 120 {
		t.Fatalf("after the test: %v", r.body)
	}
	if l := a.do("GET", "/audit?action=ai.cap.reached", nil).list; len(l) != 1 {
		t.Errorf("audit of the crossing: %d entries", len(l))
	}
	e.expect(a.do("POST", "/ai/provider/test", nil), 200, "")
	if l := a.do("GET", "/audit?action=ai.cap.reached", nil).list; len(l) != 1 {
		t.Errorf("the crossing was announced again: %d entries", len(l))
	}

	// An incident opens: the rules' cause is there, the model is not asked, and the cause says why.
	sent := e.ai.Count()
	id := openIncident(t, e, a)
	ctx := context.Background()
	if err := e.api.Causes.Save(ctx, causeOf(id, e)); err != nil {
		t.Fatal(err)
	}
	e.api.Assist.CauseFound(ctx, id)
	waitFor(t, "the skipped cause", func() bool {
		c, err := e.api.Causes.Get(ctx, id)
		return err == nil && c.ModelSkipped != nil
	})
	if e.ai.Count() != sent {
		t.Errorf("the model was asked past the cap: %d requests, %d before", e.ai.Count(), sent)
	}
	if raw := a.do("GET", fmt.Sprintf("/incidents/%d", id), nil).raw; !strings.Contains(raw, `"model_skipped":"cap_reached"`) {
		t.Errorf("the incident does not say why: %s", raw)
	}
	if u := a.do("GET", "/ai/usage", nil); !strings.Contains(u.raw, `"skipped":1`) {
		t.Errorf("usage does not count the skipped call: %s", u.raw)
	}

	// Removing the cap is today's behaviour again.
	v := fmt.Sprint(a.do("GET", "/ai/cap", nil).body["version"])
	r = a.do("PUT", "/ai/cap", map[string]any{"monthly_tokens": 0}, "If-Match", v)
	e.expect(r, 200, "")
	if r.body["state"] != "none" {
		t.Errorf("removed: %v", r.body)
	}
}
