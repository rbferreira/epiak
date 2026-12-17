// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"context"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/db"
)

// The learning mode's own plans (spec 115): Epiak makes them after a general study, over the team's
// knowledge. They belong to nobody, any operator decides them, and they wait LearningLife.

// What the learning mode proposes.
const (
	AcceptRewrites = "accept_rewrites"
	ArchiveEntries = "POST /knowledge/{id}/archive"
)

// Draft is a draft of the knowledge base with what the model wrote of it.
type Draft struct {
	ID, Version       int64
	Type, Title, Body string
	Fields            map[string]string
	Rewrite           string // the id the rewriting answered
	NewTitle, NewBody string
	NewFields         map[string]string
}

// Stale is a confirmed entry whose every subject is gone.
type Stale struct {
	ID, Version int64
	Title       string
}

// Proposing says a plan of the learning mode for action waits or runs: no other is made until then.
func (s *Service) Proposing(ctx context.Context, action string) (bool, error) {
	var n int
	err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM plans WHERE user_id IS NULL AND action = ? AND state IN ('waiting', 'running')`, action).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("plans: proposing: %w", err)
	}
	return n > 0, nil
}

// ProposeRewrites keeps the card that accepts the rewriting of drafts and confirms each.
func (s *Service) ProposeRewrites(ctx context.Context, agent string, drafts []Draft) (Plan, error) {
	pl := Plan{Agent: agent, Action: AcceptRewrites, Risk: pairs[AcceptRewrites].risk, Secrets: []Secret{}}
	for _, d := range drafts {
		e := entry{Type: d.Type, Title: d.Title, Body: d.Body, Fields: d.Fields}
		pl.Items = append(pl.Items, rewriteItem(len(pl.Items)+1, e, map[string]any{"id": d.ID}, fmt.Sprint(d.Version),
			proposal{Rewrite: d.Rewrite, Title: d.NewTitle, Body: d.NewBody, Fields: d.NewFields}))
	}
	return s.keep(ctx, Person{}, pl)
}

// ProposeArchive keeps the card that archives entries about what is gone.
func (s *Service) ProposeArchive(ctx context.Context, agent string, entries []Stale) (Plan, error) {
	act, ok := actions.Get(ArchiveEntries)
	if !ok {
		return Plan{}, refuse("there is no %s", ArchiveEntries)
	}
	pl := Plan{Agent: agent, Action: act.Name, Risk: act.Risk, Secrets: []Secret{}}
	for i, e := range entries {
		pl.Items = append(pl.Items, Item{N: i + 1, Name: e.Title, Args: map[string]any{"id": e.ID}, Version: fmt.Sprint(e.Version),
			Changes: []Change{}, Chosen: true, State: Waiting})
	}
	return s.keep(ctx, Person{}, pl)
}

// Proposed is one plan of the learning mode, as a list shows it.
type Proposed struct {
	ID        int64     `json:"id"`
	Action    string    `json:"action"`
	Says      string    `json:"says" i18n:"translated"`
	State     string    `json:"state"`
	Items     int       `json:"items"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	DecidedBy string    `json:"decided_by,omitempty"`
}

// Proposals are the learning mode's plans, what waits first and then the newest, for who may decide
// them.
func (s *Service) Proposals(ctx context.Context, p Person, limit int) ([]Proposed, error) {
	if !mayDecideLearning(p) {
		return nil, ErrForbidden
	}
	rows, err := s.db.Read().QueryContext(ctx, `SELECT p.id, p.action, p.state, p.created_at, p.expires_at, IFNULL(p.decided_by, ''),
		(SELECT COUNT(*) FROM plan_items i WHERE i.plan_id = p.id) FROM plans p WHERE p.user_id IS NULL
		ORDER BY p.state IN ('waiting', 'running') DESC, p.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("plans: proposals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Proposed{}
	for rows.Next() {
		var pr Proposed
		var created, expires string
		if err := rows.Scan(&pr.ID, &pr.Action, &pr.State, &created, &expires, &pr.DecidedBy, &pr.Items); err != nil {
			return nil, fmt.Errorf("plans: proposals: %w", err)
		}
		pr.CreatedAt, _ = db.ParseTime(created)
		pr.ExpiresAt, _ = db.ParseTime(expires)
		out = append(out, pr)
	}
	return out, rows.Err()
}
