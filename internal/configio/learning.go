// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/rbferreira/epiak/internal/study"
)

// FileLearning is the learning mode of the agent (spec 115). A file turns it off and never on: what
// goes to the model is for an administrator of this installation to decide, on its screen (ADR-0024).
type FileLearning struct {
	Enabled   bool   `yaml:"enabled"`
	Hour      int    `yaml:"hour"`
	Weekday   string `yaml:"weekday"` // of the general study
	MaxTokens int64  `yaml:"max_tokens"`
	Guidance  string `yaml:"guidance,omitempty"`
}

func toFileLearning(l study.Learning) *FileLearning {
	return &FileLearning{Enabled: l.Enabled, Hour: l.Hour, Weekday: weekdayNames[l.Weekday], MaxTokens: l.MaxTokens, Guidance: l.Guidance}
}

func (s *Service) currentLearning(ctx context.Context, f *File) error {
	if s.Learning == nil {
		return nil
	}
	l, err := s.Learning.Get(ctx)
	if err != nil {
		return err
	}
	if file := toFileLearning(l); *file != *toFileLearning(study.DefaultLearning()) {
		f.AgentLearning = file
	}
	return nil
}

func (s *Service) planLearning(ctx context.Context, in *File, p *plan, removeMissing bool) error {
	if s.Learning == nil {
		if in.AgentLearning != nil {
			return fmt.Errorf("%w: this server does not take learning mode settings", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Learning.Get(ctx)
	if err != nil {
		return err
	}
	p.versions["agent_learning"] = stored.Version
	want := study.DefaultLearning()
	switch f := in.AgentLearning; {
	case f != nil:
		day := slices.Index(weekdayNames, f.Weekday)
		if day < 0 {
			return fmt.Errorf("%w: agent_learning.weekday must be one of %v", ErrValidation, weekdayNames)
		}
		want.Enabled, want.Hour, want.Weekday, want.MaxTokens, want.Guidance = f.Enabled && stored.Enabled, f.Hour, day, f.MaxTokens, f.Guidance
	case !removeMissing:
		return nil
	}
	if err := want.Validate(); err != nil {
		return fmt.Errorf("%w: agent_learning: %w", ErrValidation, err)
	}
	fields := diffAny(*toFileLearning(stored), *toFileLearning(want), false)
	if len(fields) == 0 {
		return nil
	}
	p.diff.Changed = append(p.diff.Changed, Change{Kind: "agent_learning", Name: "learning mode", Fields: fields})
	want.Version = stored.Version
	p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
		return s.Learning.PutTx(ctx, tx, want, "config.import")
	})
	return nil
}
