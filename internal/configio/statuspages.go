// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rbferreira/epiak/internal/statuspages"
)

// FileStatusPage is a public status page (spec 055), keyed by its name. The link's secret is never
// in the file: a page that an import creates has no link until an administrator issues one.
type FileStatusPage struct {
	Open    bool              `yaml:"open,omitempty"`
	Entries []FileStatusEntry `yaml:"entries"`
}

// FileStatusEntry is one row of a status page.
type FileStatusEntry struct {
	Kind        string `yaml:"kind"` // host, check or label
	Ref         string `yaml:"ref"`  // a host name, a check id, or key=value
	DisplayName string `yaml:"display_name"`
}

func fromStatusPage(p statuspages.Page) *FileStatusPage {
	f := &FileStatusPage{Open: p.Open, Entries: make([]FileStatusEntry, len(p.Entries))}
	for i, e := range p.Entries {
		f.Entries[i] = FileStatusEntry{Kind: e.Kind, Ref: e.Ref, DisplayName: e.DisplayName}
	}
	return f
}

func statusInput(name string, f *FileStatusPage) statuspages.Input {
	in := statuspages.Input{Name: name, Open: f.Open, Entries: make([]statuspages.Entry, len(f.Entries))}
	for i, e := range f.Entries {
		in.Entries[i] = statuspages.Entry{Kind: e.Kind, Ref: e.Ref, DisplayName: e.DisplayName}
	}
	return in
}

func (s *Service) livePages(ctx context.Context) (map[string]statuspages.Page, error) {
	ps, err := s.StatusPages.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]statuspages.Page{}
	for _, p := range ps {
		if p.RevokedAt == nil {
			out[p.Name] = p
		}
	}
	return out, nil
}

func (s *Service) currentStatusPages(ctx context.Context, f *File) error {
	if s.StatusPages == nil {
		return nil
	}
	live, err := s.livePages(ctx)
	if err != nil {
		return err
	}
	if len(live) > 0 {
		f.StatusPages = map[string]*FileStatusPage{}
	}
	for name, p := range live {
		f.StatusPages[name] = fromStatusPage(p)
	}
	return nil
}

// planStatusPages adds, changes and, with removeMissing, revokes status pages. A page made by an
// import has no link; revoking one ends its link.
func (s *Service) planStatusPages(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.StatusPages == nil {
		if len(in.StatusPages) > 0 {
			return fmt.Errorf("%w: this server does not take status pages", ErrBadFile)
		}
		return nil
	}
	opens := 0
	for _, fp := range in.StatusPages {
		if fp != nil && fp.Open {
			opens++
		}
	}
	if opens > 1 {
		return fmt.Errorf("%w: only one status page can be open without a secret", ErrValidation)
	}
	live, err := s.livePages(ctx)
	if err != nil {
		return err
	}
	for _, name := range sortedKeys(live) {
		p.versions["status_page:"+name] = live[name].UpdatedAt.UnixNano()
	}
	if removeMissing { // first, so that a page that was open frees its place
		for _, name := range sortedKeys(live) {
			if _, ok := in.StatusPages[name]; ok {
				continue
			}
			id := live[name].ID
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "status_page", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.StatusPages.RevokeTx(ctx, tx, id)
			})
		}
	}
	for _, name := range sortedKeys(in.StatusPages) {
		fp := in.StatusPages[name]
		if fp == nil {
			return fmt.Errorf("%w: status page %s is empty", ErrBadFile, name)
		}
		input, err := statuspages.Clean(statusInput(name, fp))
		if err != nil {
			return fmt.Errorf("%w: status page %s: %w", ErrValidation, name, err)
		}
		old, exists := live[name]
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "status_page", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				_, _, err := s.StatusPages.CreateTx(ctx, tx, input, "config.import", false)
				return err
			})
			continue
		}
		var curPage *FileStatusPage
		if cur != nil {
			curPage = cur.StatusPages[name]
		}
		fields := diffAny(curPage, fromStatusPage(statuspages.Page{Open: input.Open, Entries: input.Entries}), false)
		if len(fields) == 0 {
			continue
		}
		id := old.ID
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "status_page", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			err := s.StatusPages.UpdateTx(ctx, tx, id, input)
			if errors.Is(err, statuspages.ErrNotFound) {
				return fmt.Errorf("%w: status page %s", ErrStaleDiff, name)
			}
			return err
		})
	}
	return nil
}
