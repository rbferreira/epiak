// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tsstore "github.com/rbferreira/epiak/internal/store"
)

// writeProbe stores one series of a metric nobody else writes, with a value whose digits are
// recognisable, one minute before the fake clock: the catalog must name it, never its value.
func writeProbe(e *env, host string, value float64) {
	e.t.Helper()
	app := e.series.Appender(e.t.Context())
	ts := e.clock.Now().Add(-time.Minute)
	l := tsstore.Labels("__name__", "epiak_probe_gauge", "job", "probe", "instance", host, "host", host)
	if _, err := app.Append(0, l, ts.UnixMilli(), value); err != nil {
		e.t.Fatal(err)
	}
	if err := app.Commit(); err != nil {
		e.t.Fatal(err)
	}
}

// enablePromQL sets a provider and switches the PromQL feature on, as an administrator would.
func enablePromQL(t *testing.T, e *env, a *client) {
	t.Helper()
	e.expect(a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1", "key": aiKey}), 200, "")
	f := promqlFeature(a)
	e.expect(a.do("PUT", "/ai/features/promql_assist", map[string]any{"enabled": true}, "If-Match", fmt.Sprint(f["version"])), 200, "")
}

func promqlFeature(a *client) map[string]any {
	for _, f := range a.do("GET", "/ai/features", nil).list {
		if m := f.(map[string]any); m["feature"] == "promql_assist" {
			return m
		}
	}
	return nil
}

// TestPromQLNothingLeavesWhenOff: with no provider, or the feature off, nothing reaches a model
// and the review refuses too (spec 072, FR-002).
func TestPromQLNothingLeavesWhenOff(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	if f := promqlFeature(a); f == nil || f["enabled"] != false {
		t.Fatalf("promql_assist must be listed and off by default: %v", f)
	}
	e.expect(a.do("POST", "/ai/promql/preview", map[string]any{"question": "disk?"}), 409, "ai_no_provider")
	e.expect(a.do("POST", "/ai/promql", map[string]any{"question": "disk?"}), 409, "ai_no_provider")

	e.expect(a.do("PUT", "/ai/provider", map[string]any{"kind": "openai", "base_url": e.aiURL, "model": "fake-1", "key": aiKey}), 200, "")
	e.expect(a.do("POST", "/ai/promql/preview", map[string]any{"question": "disk?"}), 409, "ai_feature_off")
	e.expect(a.do("POST", "/ai/promql", map[string]any{"question": "disk?"}), 409, "ai_feature_off")
	time.Sleep(20 * time.Millisecond)
	if n := e.ai.Count(); n != 0 {
		t.Fatalf("%d requests reached a model with the feature off", n)
	}
}

// TestPromQLRequestNamesNotValues: the request carries the names that exist and never a sample
// value, and the review is byte-identical to what the provider receives (spec 072, FR-005, FR-006).
func TestPromQLRequestNamesNotValues(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	writeProbe(e, "pve1", 7351.25)
	enablePromQL(t, e, a)
	e.ai.Answer(`{"promql": "epiak_probe_gauge{host=\"pve1\"}"}`)

	r := a.do("POST", "/ai/promql/preview", map[string]any{"question": "how big is the probe gauge?"})
	e.expect(r, 200, "")
	var pv struct {
		Request json.RawMessage `json:"request"`
	}
	if err := json.Unmarshal([]byte(r.raw), &pv); err != nil {
		t.Fatal(err)
	}
	body := string(pv.Request)
	for _, want := range []string{"epiak_probe_gauge", "host", "how big is the probe gauge?"} {
		if !strings.Contains(body, want) {
			t.Errorf("the request lacks %q", want)
		}
	}
	for _, not := range []string{"7351", "7.35", "pve1"} { // the value, and a label value of the series
		if strings.Contains(body, not) {
			t.Errorf("the request carries a value: %q", not)
		}
	}

	e.expect(a.do("POST", "/ai/promql", map[string]any{"question": "how big is the probe gauge?"}), 200, "")
	sent := e.ai.Bodies()
	if len(sent) != 1 {
		t.Fatalf("%d requests, want 1", len(sent))
	}
	if !bytes.Equal(sent[0], pv.Request) {
		t.Errorf("the review is not what was sent:\nreview %s\nsent   %s", pv.Request, sent[0])
	}
}

// TestPromQLRefusesWhatDoesNotParse: an answer that is not a PromQL query is a failure, and no
// suggestion is offered (spec 072, FR-008).
func TestPromQLRefusesWhatDoesNotParse(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	enablePromQL(t, e, a)
	for _, answer := range []string{
		"ok",
		"up == 0 and",
		`{"promql": ""}`,
		`{"query": "up"}`,
		`{"promql": "sum(("}`,
	} {
		e.ai.Answer(answer)
		r := a.do("POST", "/ai/promql", map[string]any{"question": "is anything down?"})
		e.expect(r, 502, "ai_promql_invalid")
		if r.body["token"] != nil {
			t.Errorf("a refused answer was offered: %v", r.body)
		}
	}
	e.ai.Answer("```json\n{\"promql\": \"up == 0\"}\n```")
	r := a.do("POST", "/ai/promql", map[string]any{"question": "is anything down?"})
	e.expect(r, 200, "")
	if r.body["query"] != "up == 0" || r.body["token"] == nil {
		t.Fatalf("a fenced answer is read: %v", r.body)
	}
	if r.body["model"] != "fake-1" {
		t.Errorf("the model that answered: %v", r.body["model"])
	}
}

// TestPromQLRatingCounts: the latest rating of a suggestion counts once, a suggestion older than an
// hour cannot be rated, and Insights shows the hit rate (spec 072, FR-012 to FR-014).
func TestPromQLRatingCounts(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	enablePromQL(t, e, a)
	e.ai.Answer(`{"promql": "up == 0"}`)
	s := a.do("POST", "/ai/promql", map[string]any{"question": "is anything down?"})
	e.expect(s, 200, "")
	token := s.body["token"].(string)

	e.expect(a.do("POST", "/ai/promql/rating", map[string]any{"token": token, "verdict": "maybe"}), 400, "invalid_choice")
	e.expect(a.do("POST", "/ai/promql/rating", map[string]any{"token": token, "verdict": "up"}), 204, "")
	e.expect(a.do("POST", "/ai/promql/rating", map[string]any{"token": token, "verdict": "down"}), 204, "")
	rates := func() map[string]any {
		now := e.clock.Now().UTC()
		q := fmt.Sprintf("/insights?from=%s&to=%s", now.Add(-24*time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
		return a.do("GET", q, nil).body["promql"].(map[string]any)
	}
	if h := rates(); h["rated"] != float64(1) || h["right"] != float64(0) || h["unrated"] != float64(0) {
		t.Fatalf("after two ratings of one suggestion: %v", h)
	}

	e.clock.Advance(2 * time.Hour)
	e.expect(a.do("POST", "/ai/promql/rating", map[string]any{"token": token, "verdict": "up"}), 409, "suggestion_expired")
	e.expect(a.do("POST", "/ai/promql/rating", map[string]any{"token": "nope", "verdict": "up"}), 409, "suggestion_expired")
}
