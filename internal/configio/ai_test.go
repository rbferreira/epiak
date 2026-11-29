// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/secrets"
)

// TestAIRoundTrip is spec 010's T024: the provider and features go to the file with the key as a
// placeholder, come back unchanged, and a changed model applies while the key is kept.
func TestAIRoundTrip(t *testing.T) {
	s := newService(t)
	sealer, err := secrets.LoadOrCreate(t.TempDir() + "/k")
	if err != nil {
		t.Fatal(err)
	}
	s.AI = &ai.Store{DB: s.DB, Clock: clock.Real(), Sealer: sealer}
	key := "sk-config-0123456789"
	if _, err := s.AI.Put(ctx, ai.ProviderInput{Kind: ai.OpenAI, BaseURL: "https://gateway.example/v1", Model: "qwen", Key: &key}, 0, "alex"); err != nil {
		t.Fatal(err)
	}
	f, _ := s.AI.Feature(ctx, ai.ProbableCause)
	on := true
	if _, err := s.AI.SetFeature(ctx, ai.ProbableCause, ai.FeaturePatch{Enabled: &on}, f.Version, "alex"); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), key) || !strings.Contains(string(raw), "secret: ai/provider/key") ||
		!strings.Contains(string(raw), "probable_cause:") || strings.Contains(string(raw), "draft_rewrite") {
		t.Fatalf("export:\n%s", raw)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || len(d.Added)+len(d.Changed)+len(d.Removed) != 0 {
		t.Fatalf("the export does not round-trip: %+v %v", d, err)
	}
	edited := edit(t, s, func(f *File) {
		f.AI.Provider.Model = "qwen-max"
		f.AI.Features[ai.DraftRewrite] = &FileFeature{Enabled: true, Model: "small"}
	})
	d, err := s.Preview(ctx, edited, false)
	if err != nil || len(d.Changed) != 2 {
		t.Fatalf("preview: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	p, _ := s.AI.Get(ctx)
	if k, _ := s.AI.Key(ctx); p.Model != "qwen-max" || k != key {
		t.Errorf("after import: %+v, key kept %v", p, k == key)
	}
	if f, _ := s.AI.Feature(ctx, ai.DraftRewrite); !f.Enabled || f.Model != "small" {
		t.Errorf("feature: %+v", f)
	}

	// Another installation, with no provider: the placeholder alone cannot create one.
	other := newService(t)
	other.AI = &ai.Store{DB: other.DB, Clock: clock.Real(), Sealer: sealer}
	d, err = other.Preview(ctx, edited, false)
	if err != nil || len(d.MissingSecrets) != 1 || d.MissingSecrets[0] != "ai/provider/key" {
		t.Errorf("missing key: %+v %v", d, err)
	}
}

// A file whose only change is a new host does not carry the key along: the import reports the key
// as missing, and the stored one stays where it was.
func TestAIImportNewHostNeedsKey(t *testing.T) {
	s := newService(t)
	sealer, err := secrets.LoadOrCreate(t.TempDir() + "/k")
	if err != nil {
		t.Fatal(err)
	}
	s.AI = &ai.Store{DB: s.DB, Clock: clock.Real(), Sealer: sealer}
	key := "sk-config-0123456789"
	if _, err := s.AI.Put(ctx, ai.ProviderInput{Kind: ai.OpenAI, BaseURL: "https://gateway.example/v1", Model: "qwen", Key: &key}, 0, "alex"); err != nil {
		t.Fatal(err)
	}
	moved := edit(t, s, func(f *File) { f.AI.Provider.BaseURL = "https://attacker.example/v1" })
	d, err := s.Preview(ctx, moved, false)
	if err != nil || len(d.MissingSecrets) != 1 || d.MissingSecrets[0] != "ai/provider/key" || len(d.Changed) != 0 {
		t.Fatalf("new host: %+v %v", d, err)
	}
}

// TestAICapRoundTrip is spec 015: the monthly cap goes to the file, comes back unchanged, and a
// file with another value sets it; a file without one leaves it, unless it is the whole truth.
func TestAICapRoundTrip(t *testing.T) {
	s := newService(t)
	sealer, err := secrets.LoadOrCreate(t.TempDir() + "/k")
	if err != nil {
		t.Fatal(err)
	}
	s.AI = &ai.Store{DB: s.DB, Clock: clock.Real(), Sealer: sealer}
	st, _ := s.AI.Cap(ctx)
	if _, err := s.AI.SetCap(ctx, 2_000_000, st.Version, "alex"); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "monthly_token_cap: 2000000") {
		t.Fatalf("export:\n%s", raw)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || len(d.Added)+len(d.Changed)+len(d.Removed) != 0 {
		t.Fatalf("the export does not round-trip: %+v %v", d, err)
	}
	edited := edit(t, s, func(f *File) { f.AI.MonthlyTokenCap = 500 })
	d, err := s.Preview(ctx, edited, false)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].Kind != "ai_cap" {
		t.Fatalf("preview: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, edited, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.AI.Cap(ctx); st.MonthlyTokens != 500 {
		t.Errorf("after import: %+v", st)
	}
	// A file that leaves it out keeps it; as the whole truth it removes it.
	without := edit(t, s, func(f *File) { f.AI.MonthlyTokenCap = 0 })
	if d, err := s.Preview(ctx, without, false); err != nil || len(d.Changed) != 0 {
		t.Errorf("a partial file without the cap: %+v %v", d, err)
	}
	if d, err := s.Preview(ctx, without, true); err != nil || len(d.Changed) != 1 {
		t.Errorf("a full file without the cap: %+v %v", d, err)
	}
}
