// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/cause"
)

const aiKey = "sk-test-0123456789abcdef"

// TestNothingLeavesWithoutAProvider is SC-001: a fresh installation has no provider and every
// feature off, and an incident opened and resolved makes no request to any model.
func TestNothingLeavesWithoutAProvider(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("GET", "/ai/provider", nil), 404, "ai_no_provider")
	r := a.do("GET", "/ai/features", nil)
	if len(r.list) != 6 {
		t.Fatalf("features: %v", r.list)
	}
	for _, f := range r.list {
		if f.(map[string]any)["enabled"] != false {
			t.Errorf("a feature is on by default: %v", f)
		}
	}
	id := openIncident(t, e, a)
	e.api.Assist.CauseFound(context.Background(), id)
	if err := e.api.Assist.SummarizeStep(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if e.ai.Count() != 0 {
		t.Errorf("%d requests reached a model with AI off", e.ai.Count())
	}
}

// openIncident makes pve1 fail and returns its incident's id.
func openIncident(t *testing.T, e *env, a *client) int64 {
	t.Helper()
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve1", "address": "192.0.2.1"}), 201, "")
	eng := e.api.Engine.(interface {
		Report(string, bool, string, time.Time)
	})
	for range 8 {
		e.clock.Advance(10 * time.Second)
		eng.Report("host:pve1", true, "no reply to ping", e.clock.Now())
	}
	r := a.do("GET", "/incidents", nil)
	if len(r.list) != 1 {
		t.Fatalf("incidents: %v", r.list)
	}
	return int64(r.list[0].(map[string]any)["id"].(float64))
}

func TestProviderAndFeatures(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("GET", "/ai/provider", nil), 403, "forbidden")

	e.expect(a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1"}), 400, "ai_key_required")
	r := a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1", "key": aiKey})
	e.expect(r, 200, "")
	if r.body["key_set"] != true || strings.Contains(r.raw, aiKey) {
		t.Fatalf("provider: %s", r.raw)
	}
	for _, path := range []string{"/ai/provider", "/audit?action=ai.provider.update", "/ai/usage", "/ai/features"} {
		if r := a.do("GET", path, nil); strings.Contains(r.raw, aiKey) {
			t.Errorf("the key is in %s", path)
		}
	}
	if k := e.ai.Keys(); len(k) != 0 {
		t.Fatalf("saving called the provider: %v", k)
	}

	r = a.do("POST", "/ai/provider/test", nil)
	e.expect(r, 200, "")
	if r.body["model"] != "fake-1" || r.body["tokens_in"].(float64) != 100 || e.ai.Keys()[0] != aiKey {
		t.Errorf("test: %v", r.body)
	}
	// The Test of an unsaved form uses the saved key when the form leaves the key empty.
	e.expect(a.do("POST", "/ai/provider/test", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "other", "key": ""}), 200, "")
	if k := e.ai.Keys(); k[len(k)-1] != aiKey {
		t.Errorf("unsaved test key: %v", k)
	}
	// The saved key goes only to the address it was given for, saved or tested (#449).
	elsewhere := aitest.New()
	other := httptest.NewServer(elsewhere)
	defer other.Close()
	form := map[string]any{"kind": "openai", "base_url": other.URL, "model": "fake-1"}
	e.expect(a.do("POST", "/ai/provider/test", form), 400, "new_address_needs_key")
	form["key"] = ""
	e.expect(a.do("POST", "/ai/provider/test", form), 400, "new_address_needs_key")
	if k := elsewhere.Keys(); len(k) != 0 {
		t.Fatalf("another address was called: %d times", len(k))
	}
	form["key"] = "typed-now"
	e.expect(a.do("POST", "/ai/provider/test", form), 200, "")
	if k := elsewhere.Keys(); len(k) != 1 || k[0] != "typed-now" {
		t.Errorf("another address got %v", k)
	}

	feature := a.do("GET", "/ai/features", nil).list[0].(map[string]any)
	e.expect(a.do("PUT", "/ai/features/probable_cause", map[string]any{"enabled": true}), 428, "if_match_required")
	r = a.do("PUT", "/ai/features/probable_cause", map[string]any{"enabled": true, "model": "small"}, "If-Match", fmt.Sprint(feature["version"]))
	e.expect(r, 200, "")
	if r.body["enabled"] != true || r.body["model"] != "small" {
		t.Errorf("feature: %v", r.body)
	}
	e.expect(a.do("PUT", "/ai/features/nope", map[string]any{"enabled": true}, "If-Match", "1"), 404, "not_found")
	// The host AI is switched only by PUT /ai/host-access, which asks for the password again.
	hf, err := e.api.AI.Feature(context.Background(), "host_investigation")
	if err != nil {
		t.Fatal(err)
	}
	e.expect(a.do("PUT", "/ai/features/host_investigation", map[string]any{"enabled": true}, "If-Match", fmt.Sprint(hf.Version)), 404, "not_found")
	e.expect(a.do("GET", "/ai/features/host_investigation/preview", nil), 404, "not_found")
	if hf, _ = e.api.AI.Feature(context.Background(), "host_investigation"); hf.Enabled {
		t.Error("the host AI was switched on by the generic feature route")
	}

	pv := a.do("GET", "/ai/provider", nil)
	e.expect(a.do("DELETE", "/ai/provider", nil, "If-Match", fmt.Sprint(pv.body["version"])), 204, "")
	if r := a.do("GET", "/ai/features", nil); r.list[0].(map[string]any)["enabled"] != false {
		t.Error("removing the provider left a feature on")
	}
}

// TestPreviewIsWhatIsSent is SC-005: the request "what would be sent" shows is, byte for byte,
// the body the provider receives for the same incident.
func TestPreviewIsWhatIsSent(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.ai.Answer(`{"summary": "PostgreSQL on db-01 ran out of memory.", "confidence": "low", "claims": [], "watch": {"condition": "none"}}`)
	r := a.do("GET", "/ai/features/probable_cause/preview", nil)
	e.expect(r, 200, "")
	if r.body["example"] != true {
		t.Errorf("no incident yet must show an example: %v", r.body)
	}
	e.expect(a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1", "key": aiKey}), 200, "")
	f := a.do("GET", "/ai/features", nil).list[0].(map[string]any)
	e.expect(a.do("PUT", "/ai/features/probable_cause", map[string]any{"enabled": true}, "If-Match", fmt.Sprint(f["version"])), 200, "")
	id := openIncident(t, e, a)
	r = a.do("GET", "/ai/features/probable_cause/preview", nil)
	e.expect(r, 200, "")
	if r.body["example"] != false || int64(r.body["incident_id"].(float64)) != id {
		t.Fatalf("preview: %v", r.body)
	}
	var shown struct {
		Request json.RawMessage `json:"request"`
	}
	_ = json.Unmarshal([]byte(r.raw), &shown)

	ctx := context.Background()
	if err := e.api.Causes.Save(ctx, causeOf(id, e)); err != nil {
		t.Fatal(err)
	}
	e.api.Assist.CauseFound(ctx, id)
	deadline := time.Now().Add(5 * time.Second)
	for e.ai.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.ai.Count() != 1 {
		t.Fatalf("%d requests", e.ai.Count())
	}
	sent := e.ai.Bodies()[0]
	// The preview was taken before the candidates were stored; take it again now for the same moment.
	r = a.do("GET", "/ai/features/probable_cause/preview", nil)
	_ = json.Unmarshal([]byte(r.raw), &shown)
	if !bytes.Equal(compact(t, shown.Request), compact(t, sent)) {
		t.Errorf("preview and sent differ:\npreview: %s\nsent:    %s", shown.Request, sent)
	}
	for time.Now().Before(deadline) {
		if c, err := e.api.Causes.Get(ctx, id); err == nil && c.ModelText != nil {
			if *c.ModelText != "PostgreSQL on db-01 ran out of memory." || *c.Model != "fake-1" {
				t.Errorf("model cause %q by %q", *c.ModelText, *c.Model)
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	u := a.do("GET", "/ai/usage", nil)
	feats, _ := u.body["features"].([]any)
	if len(feats) == 0 || feats[0].(map[string]any)["calls"].(float64) != 1 {
		t.Errorf("usage: %v", u.body)
	}
}

func compact(t *testing.T, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, b); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func causeOf(id int64, e *env) cause.Cause {
	return cause.Cause{IncidentID: id, FoundAt: e.clock.Now()}
}
