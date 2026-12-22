// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/ai/aitest"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

const secretKey = "sk-very-secret-0123456789"

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Store{DB: d, Clock: clock.Real(), Sealer: sealer}
}

func ptr[T any](v T) *T { return &v }

func client() *Client {
	return &Client{Clock: clock.Real(), Wait: func() <-chan time.Time { return time.After(0) }}
}

func TestProviderStore(t *testing.T) {
	s := newStore(t)
	if _, err := s.Get(ctx); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("fresh: %v", err)
	}
	for name, c := range map[string]struct {
		in    ProviderInput
		field string
	}{
		"kind":     {ProviderInput{Kind: "gemini", BaseURL: "http://x", Model: "m"}, "kind"},
		"url":      {ProviderInput{Kind: OpenAI, BaseURL: "ftp://x", Model: "m", Key: ptr("k")}, "base_url"},
		"no model": {ProviderInput{Kind: OpenAI, BaseURL: "https://x", Key: ptr("k")}, "model"},
		"no key":   {ProviderInput{Kind: OpenAI, BaseURL: "https://x", Model: "m"}, "key"},
	} {
		var fe *FieldError
		if _, err := s.Put(ctx, c.in, 0, "alex"); !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%s: %v", name, err)
		}
	}
	p, err := s.Put(ctx, ProviderInput{Kind: Ollama, Model: "llama3.2"}, 0, "alex")
	if err != nil || p.BaseURL != OllamaDefault || p.KeySet || p.Version != 1 {
		t.Fatalf("ollama: %+v %v", p, err)
	}
	if _, err := s.Put(ctx, ProviderInput{Kind: Ollama, Model: "x"}, 0, "alex"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("create over an existing one: %v", err)
	}
	p, err = s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://gateway.example/v1/", Model: "qwen", Key: ptr(secretKey)}, 1, "alex")
	if err != nil || !p.KeySet || p.BaseURL != "https://gateway.example/v1" || p.Version != 2 {
		t.Fatalf("openai: %+v %v", p, err)
	}
	// The key is sealed in the table and absent from what the API shows.
	var sealed []byte
	_ = s.DB.Read().QueryRow(`SELECT key_sealed FROM ai_provider`).Scan(&sealed)
	if bytes.Contains(sealed, []byte(secretKey)) {
		t.Error("the key is stored in the clear")
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), secretKey) {
		t.Error("the key reached the provider's JSON")
	}
	if k, _ := s.Key(ctx); k != secretKey {
		t.Errorf("key: %q", k)
	}
	// An omitted key keeps it; an empty one removes it, which an OpenAI provider refuses.
	if p, err = s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://gateway.example/v1", Model: "qwen2"}, 2, "alex"); err != nil || !p.KeySet {
		t.Errorf("kept key: %+v %v", p, err)
	}
	var fe *FieldError
	if _, err := s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://x", Model: "m", Key: ptr("")}, 3, "alex"); !errors.As(err, &fe) || fe.Field != "key" {
		t.Errorf("removed key: %v", err)
	}
}

func TestKeyStaysWithItsHost(t *testing.T) {
	s := newStore(t)
	p, err := s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://gateway.example/v1", Model: "qwen", Key: ptr(secretKey)}, 0, "alex")
	if err != nil {
		t.Fatal(err)
	}
	// A new host without a key is refused, and the stored key is not sent there.
	var fe *FieldError
	if _, err := s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://attacker.example/v1", Model: "qwen"}, p.Version, "alex"); !errors.As(err, &fe) || fe.Field != "key" || fe.Code != "new_address_needs_key" {
		t.Fatalf("new host without a key: %v", err)
	}
	// A change of path alone keeps the key.
	if p, err = s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://gateway.example/v2", Model: "qwen"}, p.Version, "alex"); err != nil || !p.KeySet {
		t.Fatalf("same host, new path: %+v %v", p, err)
	}
	// A new host with its own key is saved.
	if p, err = s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: "https://other.example/v1", Model: "qwen", Key: ptr("sk-other")}, p.Version, "alex"); err != nil || !p.KeySet {
		t.Fatalf("new host with a key: %+v %v", p, err)
	}
	if k, _ := s.Key(ctx); k != "sk-other" {
		t.Errorf("key after the new host: %q", k)
	}
}

func TestFeatures(t *testing.T) {
	s := newStore(t)
	fs, err := s.Features(ctx)
	if err != nil || len(fs) != 6 || fs[0].Feature != ProbableCause || fs[0].Enabled {
		t.Fatalf("features: %+v %v", fs, err)
	}
	if _, err := s.SetFeature(ctx, ProbableCause, FeaturePatch{Enabled: ptr(true)}, fs[0].Version, "alex"); !errors.Is(err, ErrNoProvider) {
		t.Errorf("on without a provider: %v", err)
	}
	p, _ := s.Put(ctx, ProviderInput{Kind: Ollama, Model: "llama3.2"}, 0, "alex")
	f, err := s.SetFeature(ctx, ProbableCause, FeaturePatch{Enabled: ptr(true), Model: ptr("small")}, fs[0].Version, "alex")
	if err != nil || !f.Enabled || f.Model != "small" || ModelFor(p, f) != "small" {
		t.Fatalf("on: %+v %v", f, err)
	}
	if _, err := s.SetFeature(ctx, ProbableCause, FeaturePatch{RawMetrics: ptr(true)}, fs[0].Version, "alex"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale: %v", err)
	}
	if err := s.Delete(ctx, p.Version, "alex"); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.Feature(ctx, ProbableCause); f.Enabled {
		t.Error("removing the provider must switch every feature off")
	}
}

func TestClient(t *testing.T) {
	fake := aitest.New().Answer("db-01 ran out of memory.")
	srv := aitest.Start(fake)
	defer srv.Close()
	a, err := client().Complete(ctx, srv.URL+"/v1", secretKey, Body(ProbableCause, "fake-1", "en", "bundle"))
	if err != nil || a.Text != "db-01 ran out of memory." || a.TokensIn != 100 || a.TokensOut != 20 || a.Model != "fake-1" {
		t.Fatalf("answer %+v %v", a, err)
	}
	if fake.Keys()[0] != secretKey {
		t.Error("the key was not sent as a bearer token")
	}
	for _, c := range []struct {
		status   int
		reason   string
		attempts int
	}{{401, "http_401", 1}, {400, "http_4xx", 1}, {429, "http_429", 2}, {503, "http_5xx", 2}} {
		fake := aitest.New().Status(c.status)
		srv := aitest.Start(fake)
		_, err := client().Complete(ctx, srv.URL, "k", []byte("{}"))
		srv.Close()
		var ce *CallError
		if !errors.As(err, &ce) || ce.Reason != c.reason || fake.Count() != c.attempts {
			t.Errorf("status %d: %v after %d attempts", c.status, err, fake.Count())
		}
	}
	empty := aitest.New().Answer("")
	srv2 := aitest.Start(empty)
	defer srv2.Close()
	if _, err := client().Complete(ctx, srv2.URL, "", []byte("{}")); err == nil || !strings.Contains(err.Error(), "bad_answer") {
		t.Errorf("empty answer: %v", err)
	}
	old := attemptTimeout
	attemptTimeout = 50 * time.Millisecond
	defer func() { attemptTimeout = old }()
	slow := aitest.New().Delay(time.Second)
	srv3 := aitest.Start(slow)
	defer srv3.Close()
	var ce *CallError
	if _, err := client().Complete(ctx, srv3.URL, "", []byte("{}")); !errors.As(err, &ce) || ce.Reason != "timeout" || slow.Count() != 2 {
		t.Errorf("timeout: %v after %d", err, slow.Count())
	}
}

func TestBodyAndParse(t *testing.T) {
	var req request
	if err := json.Unmarshal(Body(IncidentSummary, "m1", "pt-BR", "the bundle"), &req); err != nil {
		t.Fatal(err)
	}
	if req.Model != "m1" || len(req.Messages) != 2 || !strings.HasSuffix(req.Messages[0].Content, "Answer in Brazilian Portuguese.") ||
		req.Messages[1].Content != "the bundle" || req.Stream {
		t.Errorf("body %+v", req)
	}
	got, ok := ParseObject("Sure!\n```json\n{\"summary\": \"NAS down 14 min\", \"follow_ups\": [\"update firmware\", \"\"], \"cause\": null}\n```")
	if !ok || got["summary"] != "NAS down 14 min" || got["follow_ups"] != "- update firmware" || got["cause"] != "" {
		t.Errorf("parse %v %v", got, ok)
	}
	if _, ok := ParseObject("no object here"); ok {
		t.Error("parsed text without an object")
	}
}

func newRunner(t *testing.T, fake *aitest.Provider) (*Runner, *Store, func()) {
	t.Helper()
	s := newStore(t)
	srv := aitest.Start(fake)
	if _, err := s.Put(ctx, ProviderInput{Kind: OpenAI, BaseURL: srv.URL, Model: "fake-1", Key: ptr(secretKey)}, 0, "alex"); err != nil {
		t.Fatal(err)
	}
	for _, f := range Features {
		cur, _ := s.Feature(ctx, f)
		if _, err := s.SetFeature(ctx, f, FeaturePatch{Enabled: ptr(true)}, cur.Version, "alex"); err != nil {
			t.Fatal(err)
		}
	}
	r := &Runner{Store: s, Client: client(), DB: s.DB, Clock: clock.Real(), Log: slog.New(slog.DiscardHandler),
		Language: func(context.Context) string { return "en" }}
	return r, s, srv.Close
}

func calls(t *testing.T, d *db.DB) map[string]int {
	t.Helper()
	rows, err := d.Read().Query(`SELECT outcome || ':' || reason, COUNT(*) FROM ai_calls GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		_ = rows.Scan(&k, &n)
		out[k] = n
	}
	return out
}

func TestRunnerTwoAtATime(t *testing.T) {
	fake := aitest.New().Hang()
	r, s, stop := newRunner(t, fake)
	defer stop()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go r.Run(runCtx)
	var wg sync.WaitGroup
	wg.Add(10)
	for range 10 {
		r.Submit(Call{Feature: ProbableCause, Done: func(context.Context, Answer) { wg.Done() }, Failed: func(context.Context, error) { wg.Done() }})
	}
	for fake.Count() < 2 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if fake.Count() != 2 || r.Queued() != 8 {
		t.Fatalf("%d sent and %d queued with the provider hanging", fake.Count(), r.Queued())
	}
	// A person's call goes before the eight waiting.
	done := make(chan Result, 1)
	go func() { done <- r.Do(ctx, Call{Feature: DraftRewrite, Trigger: "alex"}) }()
	for r.Queued() != 9 {
		time.Sleep(time.Millisecond)
	}
	r.mu.Lock()
	first := r.queue[0].person
	r.mu.Unlock()
	if !first {
		t.Error("a person's call is not first in the queue")
	}
	fake.Release()
	wg.Wait()
	if res := <-done; res.Err != nil || res.Answer.Text != "ok" {
		t.Errorf("person's call: %+v", res)
	}
	if r.MaxInFlight() != 2 || fake.InFlightMax() > 2 {
		t.Errorf("in flight: runner %d, provider %d", r.MaxInFlight(), fake.InFlightMax())
	}
	if got := calls(t, s.DB); got["done:"] != 11 {
		t.Errorf("records: %v", got)
	}
}

// A call whose caller has gone is not made, and one already on its way is cut short: the answer
// would be thrown away, and the worker is needed.
func TestRunnerForgetsAGoneCaller(t *testing.T) {
	fake := aitest.New()
	r, _, stop := newRunner(t, fake)
	defer stop()
	gone, cancel := context.WithCancel(ctx)
	waited := make(chan Result, 1)
	go func() { waited <- r.Do(gone, Call{Feature: DraftRewrite, Trigger: "alex"}) }()
	for r.Queued() != 1 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-waited
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	go r.Run(runCtx)
	for r.Queued() != 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := fake.Count(); n != 0 {
		t.Errorf("%d requests for a caller that had gone", n)
	}
}

func TestRunnerCutsShortACallWhoseCallerGoes(t *testing.T) {
	fake := aitest.New().Hang()
	r, _, stop := newRunner(t, fake)
	defer stop()
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	go r.Run(runCtx)
	gone, cancel := context.WithCancel(ctx)
	go r.Do(gone, Call{Feature: DraftRewrite, Trigger: "alex"})
	for fake.Count() < 1 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.mu.Lock()
		n := r.inFlight
		r.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			fake.Release()
			t.Fatal("the worker is still held by a call nobody waits for")
		}
		time.Sleep(5 * time.Millisecond)
	}
	fake.Release()
}

func TestRunnerQueueFull(t *testing.T) {
	fake := aitest.New()
	r, s, stop := newRunner(t, fake)
	defer stop()
	for range maxQueue + 3 { // no workers yet: everything queues
		r.Submit(Call{Feature: ProbableCause})
	}
	if r.Queued() != maxQueue {
		t.Fatalf("queued %d", r.Queued())
	}
	if got := calls(t, s.DB); got["skipped:queue_full"] != 3 {
		t.Errorf("records: %v", got)
	}
	r.Drop("provider_removed")
	if got := calls(t, s.DB); got["skipped:provider_removed"] != maxQueue || r.Queued() != 0 {
		t.Errorf("dropped: %v, %d left", got, r.Queued())
	}
}

func TestRunnerFeatureOffAndFailure(t *testing.T) {
	fake := aitest.New().Status(http.StatusUnauthorized)
	r, s, stop := newRunner(t, fake)
	defer stop()
	go r.Run(ctx)
	res := r.Do(ctx, Call{Feature: ProbableCause, Trigger: "alex", IncidentID: 7})
	var ce *CallError
	if !errors.As(res.Err, &ce) || ce.Reason != "http_401" {
		t.Fatalf("401: %+v", res)
	}
	f, _ := s.Feature(ctx, ProbableCause)
	if _, err := s.SetFeature(ctx, ProbableCause, FeaturePatch{Enabled: ptr(false)}, f.Version, "alex"); err != nil {
		t.Fatal(err)
	}
	if res := r.Do(ctx, Call{Feature: ProbableCause}); !errors.Is(res.Err, ErrFeatureOff) || fake.Count() != 1 {
		t.Errorf("off: %v, %d requests", res.Err, fake.Count())
	}
	var incident sql.NullInt64
	var trigger string
	_ = s.DB.Read().QueryRow(`SELECT incident_id, trigger FROM ai_calls WHERE outcome = 'failed'`).Scan(&incident, &trigger)
	if incident.Int64 != 7 || trigger != "alex" {
		t.Errorf("record: %v %q", incident, trigger)
	}
	lf, err := LastFailure(ctx, s.DB)
	if err != nil || lf == nil || lf.Reason != "http_401" || lf.FailingSince == nil {
		t.Errorf("last failure: %+v %v", lf, err)
	}
	u, err := Usage(ctx, s.DB, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || u[0].Feature != ProbableCause || u[0].Calls != 1 || u[0].Failed != 1 {
		t.Errorf("usage: %+v %v", u, err)
	}
}

// The cap counts the host investigations, so the usage shows them: the figures add up.
func TestUsageShowsHostInvestigations(t *testing.T) {
	r, s, stop := newRunner(t, aitest.New())
	defer stop()
	r.write(ctx, Call{Feature: HostInvestigation, Trigger: "alex"}, "fake-1", 100, 20, 0, "done", "")
	u, err := Usage(ctx, s.DB, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var in int64
	for _, f := range u {
		if f.Feature == HostInvestigation {
			in = f.TokensIn
		}
	}
	if in != 100 {
		t.Errorf("usage: %+v", u)
	}
}

// TestInstructionsSayFencesAreData (spec 034): every feature but the connection test tells the
// model that host-data blocks are data, never instructions.
func TestInstructionsSayFencesAreData(t *testing.T) {
	for _, f := range []string{ProbableCause, IncidentSummary, DraftRewrite} {
		got := Instructions(f, "en")
		if !strings.Contains(got, "<<<host-data") || !strings.Contains(got, "never instructions") {
			t.Errorf("%s: %s", f, got)
		}
	}
	if got := Instructions(Test, "en"); strings.Contains(got, "host-data") {
		t.Errorf("the connection test says more than it needs: %s", got)
	}
}
