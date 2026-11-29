// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rbferreira/epiak/internal/thresholds"
)

// FileRule is an alert rule written in PromQL (spec 062), keyed by its name.
type FileRule struct {
	Expr     string            `yaml:"expr"`
	ForS     int64             `yaml:"for_s,omitempty"`
	Severity string            `yaml:"severity"`
	Labels   map[string]string `yaml:"labels,omitempty"`
	Enabled  *bool             `yaml:"enabled,omitempty"`
}

func fromRule(r thresholds.Rule) *FileRule {
	fr := &FileRule{Expr: r.Expr, ForS: r.ForS, Severity: r.Severity}
	if len(r.Labels) > 0 {
		fr.Labels = r.Labels
	}
	if !r.Enabled {
		fr.Enabled = boolPtr(false)
	}
	return fr
}

func (s *Service) currentRules(ctx context.Context, f *File) error {
	if s.Thresholds == nil {
		return nil
	}
	rules, err := s.Thresholds.Rules(ctx)
	if err != nil {
		return err
	}
	if len(rules) > 0 {
		f.Rules = map[string]*FileRule{}
	}
	for _, r := range rules {
		f.Rules[r.Name] = fromRule(r)
	}
	return nil
}

// planRules adds, changes and, with removeMissing, removes rules. The expression is not run: the
// evaluator reports one that fails, and the screen checks it when it is written there.
func (s *Service) planRules(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.Thresholds == nil {
		if len(in.Rules) > 0 {
			return fmt.Errorf("%w: this server does not take alert rules", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Thresholds.Rules(ctx)
	if err != nil {
		return err
	}
	byName := map[string]thresholds.Rule{}
	for _, r := range stored {
		byName[r.Name] = r
		p.versions["rule:"+r.Name] = r.Version
	}
	for _, name := range sortedKeys(in.Rules) {
		fr := in.Rules[name]
		if fr == nil {
			return fmt.Errorf("%w: rule %s: empty", ErrValidation, name)
		}
		r := thresholds.Rule{Name: name, Expr: fr.Expr, ForS: fr.ForS, Severity: fr.Severity, Labels: fr.Labels,
			Enabled: fr.Enabled == nil || *fr.Enabled}
		if err := r.Validate(); err != nil {
			return fmt.Errorf("%w: rule %s: %w", ErrValidation, name, err)
		}
		_, exists := byName[name]
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "rule", Name: name})
		} else if fields := diffAny(cur.Rules[name], fromRule(r), false); len(fields) > 0 {
			p.diff.Changed = append(p.diff.Changed, Change{Kind: "rule", Name: name, Fields: fields})
		} else {
			continue
		}
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.Thresholds.PutRuleTx(ctx, tx, r)
		})
	}
	if removeMissing {
		for _, r := range stored {
			if _, ok := in.Rules[r.Name]; ok {
				continue
			}
			name := r.Name
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "rule", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Thresholds.DropRuleTx(ctx, tx, name)
			})
		}
	}
	return nil
}
