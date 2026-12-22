// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
)

// Spec 114, FR-007: a person's own things change without asking them first, so they can be put back
// for an hour. What puts an item back is kept where a reading keeps its answer: the arguments of the
// opposite action.

// UndoLife is how long a plan of a person's own things can be undone.
const UndoLife = time.Hour

// ErrNotUndoable: the plan is of another kind, did not end well, is older than UndoLife or was
// already undone.
var ErrNotUndoable = errors.New("plans: cannot be undone")

// opposite is the action that puts back what an own action did: a creation is deleted, a deletion
// created again, an edit edited back. ok is false for what has none (a rating, an order), which the
// person simply gives again.
func opposite(a actions.Action) (actions.Action, bool) {
	var name string
	switch list, _, _ := strings.Cut(a.Path(), "/{"); a.Method() {
	case http.MethodPost:
		name = "DELETE " + list + "/{id}"
	case http.MethodDelete:
		name = "POST " + list
	case http.MethodPatch:
		name = a.Name
	}
	o, ok := actions.Get(name)
	return o, ok && o.Risk == actions.Own
}

// putBack is the arguments of the opposite action for an item that ran, or nil: from the object as it
// was and, for a creation, the answer.
func putBack(a actions.Action, it Item, obj map[string]any, answer []byte) []byte {
	o, ok := opposite(a)
	if !ok || a.Risk != actions.Own {
		return nil
	}
	args := map[string]any{}
	switch a.Method() {
	case http.MethodPost:
		var made struct {
			ID json.Number `json:"id"`
		}
		if json.Unmarshal(answer, &made) != nil || made.ID == "" {
			return nil
		}
		args["id"] = made.ID
	case http.MethodDelete:
		for _, f := range o.Fields {
			if v := obj[f.Name]; v != nil && v != "" && !slices.Contains([]string{"id", "created_at", "position", "version"}, f.Name) { // Epiak's own
				args[f.Name] = v
			}
		}
	case http.MethodPatch:
		for _, name := range a.Args() {
			args[name] = it.Args[name]
		}
		for _, c := range it.Changes {
			args[c.Field] = c.Before
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil
	}
	return raw
}

// Undoable says whether Undo would put a plan back now.
func (s *Service) Undoable(pl Plan) bool {
	if pl.Risk != actions.Own || pl.State != Done || pl.Detail != nil {
		return false
	}
	return slices.ContainsFunc(pl.Items, func(it Item) bool {
		return it.State == Done && it.answer != nil && it.At != nil && s.clock.Now().Sub(*it.At) < UndoLife
	})
}

// Undo puts back what a plan of p's own things did, the last item first, through the same routes and
// as p. It is done once; when an item cannot be put back it says so, and what was is not undone twice.
func (s *Service) Undo(ctx context.Context, p Person, id int64) error {
	pl, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	a, _ := actions.Get(pl.Action)
	o, ok := opposite(a)
	if !ok || !s.Undoable(pl) {
		return ErrNotUndoable
	}
	claimed := false
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE plans SET detail = '{"code":"undone"}' WHERE id = ? AND detail IS NULL`, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		claimed = n == 1
		return nil
	})
	if err != nil {
		return fmt.Errorf("plans: undo: %w", err)
	}
	if !claimed {
		return ErrNotUndoable
	}
	var failed error
	for _, it := range slices.Backward(pl.Items) {
		if it.State != Done || it.answer == nil {
			continue
		}
		if err := s.undoItem(ctx, p, "", o, it.answer); err != nil { // the person pressed Undo, not the agent
			failed = errors.Join(failed, fmt.Errorf("%s: %w", it.Name, err))
			continue
		}
		s.settle(ctx, `UPDATE plan_items SET answer = NULL WHERE plan_id = ? AND n = ?`, id, it.N)
	}
	if failed != nil { // what was put back is not put back again; the rest may be tried again
		s.settle(ctx, `UPDATE plans SET detail = NULL WHERE id = ?`, id)
	}
	if s.events != nil {
		s.events.Item(id, Item{})
	}
	if failed != nil {
		return &Refusal{Reason: failed.Error()}
	}
	return nil
}

// settle writes down how far an undo went. Were it to fail, the next undo would say what is already so.
func (s *Service) settle(ctx context.Context, query string, args ...any) {
	_ = s.db.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, query, args...); return err })
}

func (s *Service) undoItem(ctx context.Context, p Person, agent string, o actions.Action, raw []byte) error {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	b := reader{s: s, p: p, agent: agent}
	it, err := b.item(ctx, o, args, map[string]bool{})
	if err != nil {
		return err
	}
	state, detail, _ := s.runItem(ctx, p, Plan{Action: o.Name, Agent: agent}, it, nil)
	if state != Done {
		code := state
		if detail != nil {
			code += " " + detail.Code
		}
		return errors.New(code)
	}
	return nil
}
