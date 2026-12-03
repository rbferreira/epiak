// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/untrusted"
)

// The agent is a feature like the others: off until an administrator turns it on and listed in
// Settings > AI.
func TestAgentFeatureIsOffByDefault(t *testing.T) {
	s := newStore(t)
	f, err := s.Feature(ctx, Agent)
	if err != nil || f.Enabled {
		t.Fatalf("the agent feature at the start: %+v %v", f, err)
	}
	fs, err := s.Features(ctx)
	if err != nil || fs[len(fs)-1].Feature != Agent {
		t.Errorf("the agent is not listed in Settings > AI: %+v %v", fs, err)
	}
	if _, err := s.SetFeature(ctx, Agent, FeaturePatch{Enabled: ptr(true)}, f.Version, "alex"); !errors.Is(err, ErrNoProvider) {
		t.Errorf("turning it on without a provider: %v", err)
	}
}

// A plugin's ask_model brings its own instructions and schema: they replace the feature's, Epiak's
// sentence about fenced text follows them, the call is recorded under the agent feature, and the
// plugin's schema being refused by a provider never makes other features lose theirs.
func TestAskModelWithAPluginsInstructions(t *testing.T) {
	fake := aitest.New().Answer(`{"ok":true}`)
	r, s, stop := newRunner(t, fake)
	defer stop()
	go r.Run(ctx)
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`)
	res := r.Do(ctx, Call{Feature: Agent, Trigger: "ana", System: "You are Epibot.", Schema: schema,
		User: func(context.Context, Feature) (string, error) { return "the question", nil }})
	if res.Err != nil || res.Answer.Text != `{"ok":true}` {
		t.Fatalf("%+v", res)
	}
	var body struct {
		Messages []struct{ Role, Content string }
		Format   struct {
			JSONSchema struct{ Schema map[string]any } `json:"json_schema"`
		} `json:"response_format"`
	}
	if err := json.Unmarshal(fake.Bodies()[0], &body); err != nil {
		t.Fatal(err)
	}
	system := body.Messages[0].Content
	if !strings.HasPrefix(system, "You are Epibot. ") || !strings.Contains(system, untrusted.Rule) || strings.Contains(system, "Answer in") {
		t.Errorf("system %q", system)
	}
	if body.Messages[1].Content != "the question" || body.Format.JSONSchema.Schema["type"] != "object" {
		t.Errorf("request %+v", body)
	}
	if got := calls(t, s.DB); got["done:"] != 1 {
		t.Errorf("records %v", got)
	}
	var feature string
	if err := s.DB.Read().QueryRow(`SELECT feature FROM ai_calls`).Scan(&feature); err != nil || feature != Agent {
		t.Errorf("recorded as %q %v", feature, err)
	}

	// A provider that refuses the plugin's schema gets the plain request; the other features keep
	// their structured output.
	fake.RefuseSchema()
	res = r.Do(ctx, Call{Feature: Agent, System: "s", Schema: schema, User: func(context.Context, Feature) (string, error) { return "q", nil }})
	if res.Err != nil {
		t.Fatalf("plain fallback: %v", res.Err)
	}
	f, _ := s.Feature(ctx, Agent)
	if !r.Structured(mustProvider(t, s).BaseURL, ModelFor(mustProvider(t, s), f)) {
		t.Error("a plugin's schema made the provider's refusal of structured output stick")
	}
}

func mustProvider(t *testing.T, s *Store) Provider {
	t.Helper()
	p, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Without a system the request is the feature's own, byte for byte: nothing changed for the others.
func TestBodyWithoutASystemIsBodyFor(t *testing.T) {
	for _, f := range []string{ProbableCause, IncidentSummary, DraftRewrite, PromQLAssist} {
		if string(BodyFor(f, "m", "en", "u", true)) != string(BodyWith(f, "m", "en", "", "u", Schema(f), true)) {
			t.Errorf("%s: BodyWith with no system differs from BodyFor", f)
		}
	}
}
