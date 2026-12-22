// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/secrets"
)

// FileAI is the AI provider and its features (spec 010). The key is never in the file: a
// placeholder keeps the stored one, and a new OpenAI-compatible provider needs the value.
type FileAI struct {
	Provider *FileProvider           `yaml:"provider,omitempty"`
	Features map[string]*FileFeature `yaml:"features,omitempty"`
	// MonthlyTokenCap is the cap of tokens the AI features may use in a calendar month (spec 015);
	// left out when there is none.
	MonthlyTokenCap int64 `yaml:"monthly_token_cap,omitempty"`
}

// FileProvider is the provider.
type FileProvider struct {
	Kind    string `yaml:"kind"`
	BaseURL string `yaml:"base_url"`
	Model   string `yaml:"model"`
	Key     Secret `yaml:"key,omitempty"`
}

// FileFeature is one feature; defaults (off, the provider's model, no raw metrics) are left out.
type FileFeature struct {
	Enabled    bool   `yaml:"enabled,omitempty"`
	Model      string `yaml:"model,omitempty"`
	RawMetrics bool   `yaml:"raw_metrics,omitempty"`
}

const aiKeyPlaceholder = "ai/provider/key"

func (s *Service) currentAI(ctx context.Context, f *File) error {
	if s.AI == nil {
		return nil
	}
	out := &FileAI{}
	p, err := s.AI.Get(ctx)
	switch {
	case err == nil:
		out.Provider = &FileProvider{Kind: p.Kind, BaseURL: p.BaseURL, Model: p.Model}
		if p.KeySet {
			out.Provider.Key = Secret{Placeholder: aiKeyPlaceholder}
		}
	case !errors.Is(err, ai.ErrNoProvider):
		return err
	}
	fs, err := s.AI.Features(ctx)
	if err != nil {
		return err
	}
	for _, x := range fs {
		ff := &FileFeature{Enabled: x.Enabled, Model: x.Model, RawMetrics: x.RawMetrics}
		if *ff == (FileFeature{}) {
			continue
		}
		if out.Features == nil {
			out.Features = map[string]*FileFeature{}
		}
		out.Features[x.Feature] = ff
	}
	st, err := s.AI.Cap(ctx)
	if err != nil {
		return err
	}
	out.MonthlyTokenCap = st.MonthlyTokens
	if out.Provider != nil || out.Features != nil || out.MonthlyTokenCap != 0 {
		f.AI = out
	}
	return nil
}

// planAI sets the provider and the features as the file has them; with removeMissing, a file
// without a provider removes it. Nothing calls the provider.
func (s *Service) planAI(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.AI == nil {
		if in.AI != nil {
			return fmt.Errorf("%w: this server does not take an AI provider", ErrBadFile)
		}
		return nil
	}
	stored, err := s.AI.Get(ctx)
	exists := err == nil
	if err != nil && !errors.Is(err, ai.ErrNoProvider) {
		return err
	}
	if exists {
		p.versions["ai:provider"] = stored.Version
	}
	var want *FileProvider
	if in.AI != nil {
		want = in.AI.Provider
	}
	var curProvider *FileProvider
	if cur.AI != nil {
		curProvider = cur.AI.Provider
	}
	switch {
	case want == nil && exists && removeMissing:
		p.diff.Removed = append(p.diff.Removed, Change{Kind: "ai_provider", Name: "provider"})
		version := stored.Version
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.AI.DeleteTx(ctx, tx, version, "config.import")
		})
	case want != nil:
		input := ai.ProviderInput{Kind: want.Kind, BaseURL: want.BaseURL, Model: want.Model}
		if want.Key.Value != "" {
			k := want.Key.Value
			input.Key = &k
		}
		check := input
		if err := check.Clean(); err != nil {
			return fmt.Errorf("%w: ai provider: %w", ErrValidation, err)
		}
		if check.Kind == ai.OpenAI && input.Key == nil && (!exists || !stored.KeySet) {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, aiKeyPlaceholder)
			break
		}
		if input.Key == nil && exists && stored.KeySet && !secrets.SameEndpoint(stored.BaseURL, check.BaseURL) {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, aiKeyPlaceholder)
			break
		}
		next := &FileProvider{Kind: check.Kind, BaseURL: check.BaseURL, Model: check.Model}
		if exists && stored.KeySet || input.Key != nil {
			next.Key = Secret{Placeholder: aiKeyPlaceholder}
		}
		fields := diffAny(curProvider, next, input.Key != nil)
		if len(fields) == 0 {
			break
		}
		version := int64(0)
		if exists {
			version = stored.Version
			p.diff.Changed = append(p.diff.Changed, Change{Kind: "ai_provider", Name: "provider", Fields: fields})
		} else {
			p.diff.Added = append(p.diff.Added, Change{Kind: "ai_provider", Name: "provider"})
		}
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.AI.PutTx(ctx, tx, input, version, "config.import")
		})
	}
	fs, err := s.AI.Features(ctx)
	if err != nil {
		return err
	}
	for _, x := range fs {
		p.versions["ai:"+x.Feature] = x.Version
		var w *FileFeature
		if in.AI != nil {
			w = in.AI.Features[x.Feature]
		}
		if w == nil {
			if !removeMissing {
				continue
			}
			w = &FileFeature{}
		}
		now := &FileFeature{Enabled: x.Enabled, Model: x.Model, RawMetrics: x.RawMetrics}
		fields := diffAny(now, w, false)
		if len(fields) == 0 {
			continue
		}
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "ai_feature", Name: x.Feature, Fields: fields})
		name, version, patch := x.Feature, x.Version, ai.FeaturePatch{Enabled: &w.Enabled, Model: &w.Model, RawMetrics: &w.RawMetrics}
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.AI.SetFeatureTx(ctx, tx, name, patch, version, "config.import")
		})
	}
	if err := s.planAICap(ctx, in, p, removeMissing); err != nil {
		return err
	}
	if in.AI != nil {
		for name := range in.AI.Features {
			if _, ok := p.versions["ai:"+name]; !ok {
				return fmt.Errorf("%w: unknown AI feature %s", ErrBadFile, name)
			}
		}
	}
	return nil
}

// planAICap sets the monthly cap as the file has it; a file without one removes it only when it
// is meant to be the whole truth (removeMissing).
func (s *Service) planAICap(ctx context.Context, in *File, p *plan, removeMissing bool) error {
	st, err := s.AI.Cap(ctx)
	if err != nil {
		return err
	}
	p.versions["ai:cap"] = st.Version
	want := st.MonthlyTokens
	if in.AI != nil && (in.AI.MonthlyTokenCap != 0 || removeMissing) {
		want = in.AI.MonthlyTokenCap
	} else if in.AI == nil && removeMissing {
		want = 0
	}
	if want < 0 || want > ai.MaxCap {
		return fmt.Errorf("%w: ai monthly_token_cap must be between 0 and %d", ErrValidation, ai.MaxCap)
	}
	if want == st.MonthlyTokens {
		return nil
	}
	p.diff.Changed = append(p.diff.Changed, Change{Kind: "ai_cap", Name: "monthly_token_cap",
		Fields: []string{"monthly_tokens"}})
	version := st.Version
	p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
		return s.AI.SetCapTx(ctx, tx, want, version, "config.import")
	})
	return nil
}
