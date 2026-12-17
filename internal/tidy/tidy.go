// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package tidy prepares what the learning mode proposes for the team's knowledge after a general study
// (spec 115, FR-007): the drafts of the review queue rewritten, and the entries about what is gone
// archived. Each is one card that any operator decides, in Epiak or in Telegram; nothing changes
// until then, and while one waits no other of its kind is made.
package tidy

import (
	"context"
	"errors"
	"log/slog"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/plans"
)

// MaxItems is the most one card holds: a sitting of a few minutes.
const MaxItems = 40

// maxFailures in a row is when the model is taken to be down, and the rest waits a week.
const maxFailures = 3

// Service makes the cards.
type Service struct {
	Knowledge *knowledge.Store
	Plans     *plans.Service
	// Rewrite asks the administrator's model, as the review queue's own button does (ai.Assist.Rewrite).
	Rewrite    func(ctx context.Context, who string, e knowledge.Entry) (ai.Proposal, error)
	CapReached func(ctx context.Context) bool // the monthly cap is used up; nil: there is none
	Who        string                         // what the model's calls are recorded under
	Agent      func(ctx context.Context) string
	Log        *slog.Logger
}

// Run makes the cards there is something for and says how many.
func (s *Service) Run(ctx context.Context) (int, error) {
	made := 0
	for _, f := range []func(context.Context) (bool, error){s.rewrites, s.archive} {
		ok, err := f(ctx)
		if err != nil {
			return made, err
		}
		if ok {
			made++
		}
	}
	return made, nil
}

// rewrites has the model rewrite the drafts that could be confirmed, in the order of the queue, and
// proposes to accept them.
func (s *Service) rewrites(ctx context.Context) (bool, error) {
	if busy, err := s.Plans.Proposing(ctx, plans.AcceptRewrites); err != nil || busy {
		return false, err
	}
	var drafts []plans.Draft
	failed := 0
	err := s.each(ctx, knowledge.Draft, func(e knowledge.Entry) (bool, error) {
		if !plans.Confirmable(e.Type, e.Fields) {
			return true, nil // what fixed it is known only to who did: it waits for a person
		}
		if s.CapReached != nil && s.CapReached(ctx) {
			return false, nil
		}
		p, err := s.Rewrite(ctx, s.Who, e)
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err()
		case errors.Is(err, ai.ErrFeatureOff), errors.Is(err, ai.ErrNoProvider):
			return false, nil
		case err != nil:
			failed++
			s.Log.Warn("a draft could not be rewritten for the weekly proposals", "entry", e.ID, "err", err)
			return failed < maxFailures, nil
		}
		failed = 0
		drafts = append(drafts, plans.Draft{ID: e.ID, Version: e.Version, Type: e.Type, Title: e.Title, Body: e.Body, Fields: e.Fields,
			Rewrite: p.ID, NewTitle: p.Title, NewBody: p.Body, NewFields: p.Fields})
		return len(drafts) < MaxItems, nil
	})
	if err != nil || len(drafts) == 0 {
		return false, err
	}
	_, err = s.Plans.ProposeRewrites(ctx, s.Agent(ctx), drafts)
	return err == nil, err
}

// archive proposes to archive the confirmed entries whose every subject is gone.
func (s *Service) archive(ctx context.Context) (bool, error) {
	if busy, err := s.Plans.Proposing(ctx, plans.ArchiveEntries); err != nil || busy {
		return false, err
	}
	var stale []plans.Stale
	err := s.each(ctx, knowledge.Confirmed, func(e knowledge.Entry) (bool, error) {
		if err := s.Knowledge.MarkGone(ctx, &e); err != nil {
			return false, err
		}
		if len(e.Subjects) > 0 && len(e.SubjectsGone) == len(e.Subjects) {
			stale = append(stale, plans.Stale{ID: e.ID, Version: e.Version, Title: e.Title})
		}
		return len(stale) < MaxItems, nil
	})
	if err != nil || len(stale) == 0 {
		return false, err
	}
	_, err = s.Plans.ProposeArchive(ctx, s.Agent(ctx), stale)
	return err == nil, err
}

// each reads the entries of a status whole, one at a time, until fn says to stop.
func (s *Service) each(ctx context.Context, status string, fn func(knowledge.Entry) (bool, error)) error {
	const page = 200
	for at := 0; ; at += page {
		list, _, err := s.Knowledge.List(ctx, knowledge.Filter{Status: status, Limit: page, Offset: at})
		if err != nil {
			return err
		}
		for _, short := range list {
			e, err := s.Knowledge.Get(ctx, short.ID) // a list carries the beginning of a body
			if errors.Is(err, knowledge.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if more, err := fn(e); err != nil || !more {
				return err
			}
		}
		if len(list) < page {
			return nil
		}
	}
}
