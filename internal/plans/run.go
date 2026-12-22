// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plans

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/db"
)

// Decide is p's answer to a waiting plan, where they gave it. It is taken once: of two answers at
// the same moment, from the interface and from Telegram, the second gets ErrDecided. An approved
// plan runs at once in the background, as p.
func (s *Service) Decide(ctx context.Context, p Person, where string, id int64, d Decision) error {
	if where != Interface && where != Telegram {
		return fmt.Errorf("plans: decided in %q", where)
	}
	pl, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if err := s.decidable(ctx, pl); err != nil {
		return err
	}
	if !d.Approve {
		return s.take(ctx, p, pl.ID, Declined, where, nil)
	}
	if where == Telegram && !s.InTelegram(pl) {
		return ErrInterfaceOnly
	}
	if err := s.allowed(p, pl.Action); err != nil {
		return err
	}
	given := map[string]string{}
	for _, f := range pl.Secrets {
		switch v := d.Secrets[f.Field]; {
		case strings.TrimSpace(v) != "":
			given[f.Field] = v
		case f.Needed:
			return fmt.Errorf("%w: %s", ErrSecretMissing, f.Field)
		}
	}
	for f := range d.Secrets {
		if !slices.ContainsFunc(pl.Secrets, func(s Secret) bool { return s.Field == f }) {
			return fmt.Errorf("%w: secret %s", ErrBadDecision, f)
		}
	}
	for _, n := range d.Left {
		if n < 1 || n > len(pl.Items) {
			return fmt.Errorf("%w: item %d", ErrBadDecision, n)
		}
	}
	if err := s.take(ctx, p, pl.ID, Running, where, d.Left); err != nil {
		return err
	}
	s.start(ctx, pl.ID, p, given)
	return nil
}

// InTelegram says whether a plan may be approved in Telegram, which can ask for neither the
// password, the second factor nor a secret (ADR-0023): not a plan of risk alone, nor one with
// secrets, nor one whose routes ask for re-authentication. Its message offers Decline alone, and
// Decide refuses its approval from there.
func (s *Service) InTelegram(pl Plan) bool {
	if pl.Risk == actions.Alone || len(pl.Secrets) > 0 {
		return false
	}
	for _, c := range Calls(pl.Action) {
		method, path, _ := strings.Cut(c, " ")
		if s.caller.Reauth(method, path) {
			return false
		}
	}
	return true
}

// Start runs at once a plan that needs nobody's approval: readings and a person's own things.
func (s *Service) Start(ctx context.Context, p Person, id int64) error {
	pl, err := s.Get(ctx, p, id)
	if err != nil {
		return err
	}
	if err := s.decidable(ctx, pl); err != nil {
		return err
	}
	if (pl.Risk != actions.Read && pl.Risk != actions.Own) || len(pl.Secrets) > 0 {
		return ErrNeedsApproval
	}
	if err := s.take(ctx, p, pl.ID, Running, "", nil); err != nil {
		return err
	}
	s.start(ctx, pl.ID, p, nil)
	return nil
}

// Stop asks a running plan to stop: the item running ends, the rest is left.
func (s *Service) Stop(ctx context.Context, p Person, id int64) error {
	if _, err := s.Get(ctx, p, id); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stop, ok := s.stops[id]
	if !ok {
		return ErrNotRunning
	}
	stop.CompareAndSwap(nil, &p.Name)
	return nil
}

// decidable refuses a plan no longer waiting, writing down that one past its time expired.
func (s *Service) decidable(ctx context.Context, pl Plan) error {
	switch pl.State {
	case Waiting:
		return nil
	case Expired:
		return s.expire(ctx, pl.ID)
	}
	return ErrDecided
}

func (s *Service) expire(ctx context.Context, id int64) error {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE plans SET state = 'expired' WHERE id = ? AND state = 'waiting' AND expires_at <= ?`,
			id, db.FormatTime(s.clock.Now()))
		return err
	})
	if err != nil {
		return fmt.Errorf("plans: expire: %w", err)
	}
	return ErrExpired
}

// take moves a waiting plan to state in one statement that only a waiting, unexpired plan passes:
// what makes a plan decided once. Declined, every item is left; running, the unticked ones are.
func (s *Service) take(ctx context.Context, p Person, id int64, state, where string, left []int) error {
	now := db.FormatTime(s.clock.Now())
	in := any(where)
	if where == "" {
		in = nil
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE plans SET state = ?, decided_at = ?, decided_by = ?, decided_in = ?
			WHERE id = ? AND state = 'waiting' AND expires_at > ?`, state, now, p.Name, in, id, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrDecided
		}
		if state == Declined {
			_, err = tx.ExecContext(ctx, `UPDATE plan_items SET state = 'left', chosen = 0, at = ? WHERE plan_id = ? AND state = 'waiting'`, now, id)
			return err
		}
		for _, n := range left {
			if _, err := tx.ExecContext(ctx, `UPDATE plan_items SET state = 'left', chosen = 0, at = ? WHERE plan_id = ? AND n = ? AND state = 'waiting'`, now, id, n); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, ErrDecided) {
		if pl, rerr := s.read(ctx, id); rerr == nil && pl.State == Expired {
			return s.expire(ctx, id)
		}
		return ErrDecided
	}
	if err != nil {
		return fmt.Errorf("plans: decide: %w", err)
	}
	return nil
}

// allowed says whether p's role allows every call of an action or a pair.
func (s *Service) allowed(p Person, action string) error {
	var err error
	if pr, ok := pairs[action]; ok {
		err = s.allowedPair(p, action, pr)
	} else {
		_, err = s.action(p, action)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrForbidden, err)
	}
	return nil
}

// start runs a plan in the background. The secrets live in this closure until the run ends.
func (s *Service) start(ctx context.Context, id int64, p Person, secrets map[string]string) {
	stop := &atomic.Pointer[string]{}
	s.mu.Lock()
	s.stops[id] = stop
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.stops, id)
			s.mu.Unlock()
		}()
		s.run(context.WithoutCancel(ctx), id, p, secrets, stop)
	}()
}

// Wait waits for the runs in the background to end: at shutdown, once the server takes no more.
func (s *Service) Wait() { s.wg.Wait() }

// run runs the chosen items of a plan one after another. Before each one, the person is read
// again: an account disabled or a role that no longer allows the action stops the run there.
func (s *Service) run(ctx context.Context, id int64, approver Person, secrets map[string]string, stop *atomic.Pointer[string]) {
	pl, err := s.read(ctx, id)
	if err != nil { // it was taken, so it says it is running: without this, until the next restart
		_ = s.finish(ctx, id, Interrupted, &Detail{Code: "store_failed"})
		return
	}
	end, why := Done, (*Detail)(nil)
	for _, it := range pl.Items {
		if it.State != Waiting || !it.Chosen {
			continue
		}
		if by := stop.Load(); by != nil {
			end, why = Stopped, &Detail{Code: "stopped_by", Params: map[string]string{"person": *by}}
			break
		}
		p, reason, err := s.again(ctx, approver.ID, pl.Action)
		if err == nil && reason != nil {
			end, why = Stopped, reason
			break
		}
		if err == nil {
			err = s.mark(ctx, id, &it, Running, nil, nil)
		}
		if err != nil {
			end, why = Interrupted, &Detail{Code: "store_failed"}
			break
		}
		state, detail, answer := s.runItem(ctx, p, pl, it, secrets)
		if err := s.mark(ctx, id, &it, state, detail, answer); err != nil {
			end, why = Interrupted, &Detail{Code: "store_failed"}
			break
		}
	}
	if err := s.finish(ctx, id, end, why); err != nil {
		return
	}
	if s.events != nil {
		if pl, err := s.read(ctx, id); err == nil {
			s.events.Done(pl)
		}
	}
}

// again reads the person as they are now. A reason is why the run stops.
func (s *Service) again(ctx context.Context, id int64, action string) (Person, *Detail, error) {
	var p Person
	var lang sql.NullString
	var disabled bool
	err := s.db.Read().QueryRowContext(ctx, `SELECT id, username, role, language, disabled FROM users WHERE id = ?`, id).
		Scan(&p.ID, &p.Name, &p.Role, &lang, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return p, &Detail{Code: "person_gone"}, nil
	}
	if err != nil {
		return p, nil, fmt.Errorf("plans: person: %w", err)
	}
	p.Language = lang.String
	if disabled {
		return p, &Detail{Code: "person_disabled", Params: map[string]string{"person": p.Name}}, nil
	}
	if s.allowed(p, action) != nil {
		return p, &Detail{Code: "role_lowered", Params: map[string]string{"person": p.Name, "role": p.Role}}, nil
	}
	return p, nil, nil
}

// mark writes how an item is, and tells the live stream.
func (s *Service) mark(ctx context.Context, id int64, it *Item, state string, detail *Detail, answer []byte) error {
	d, err := stored(detail)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	var at, kept any
	if state != Running {
		at = db.FormatTime(now)
		it.At = &now
	}
	if answer != nil {
		kept = string(answer)
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE plan_items SET state = ?, detail = ?, answer = ?, at = ? WHERE plan_id = ? AND n = ?`,
			state, d, kept, at, id, it.N)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 { // the plan is gone: its run ends here, nothing is left to record
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("plans: item: %w", err)
	}
	it.State, it.Detail = state, detail
	if s.events != nil {
		s.events.Item(id, *it)
	}
	return nil
}

// finish ends a run: the plan's state and why, and every item still waiting is left.
func (s *Service) finish(ctx context.Context, id int64, state string, why *Detail) error {
	d, err := stored(why)
	if err != nil {
		return err
	}
	now := db.FormatTime(s.clock.Now())
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE plan_items SET state = 'left', at = ? WHERE plan_id = ? AND state = 'waiting'`, now, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE plans SET state = ?, detail = ? WHERE id = ? AND state = 'running'`, state, d, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("plans: finish: %w", err)
	}
	return nil
}

// itemTime is the most one item may take. Each route has its own limits, the longest a model's answer;
// this one is for what has none, so that a run always ends.
const itemTime = 5 * time.Minute

// maxAnswer is the most of a reading's answer an item keeps for the pair that follows it.
const maxAnswer = 64 << 10

// runItem runs one item of a catalogue action, or of a pair, and says how it ended. The object is
// read again first: gone, or at another version than the one shown, the item is skipped. answer
// is kept for a reading that shows nothing secret.
func (s *Service) runItem(ctx context.Context, p Person, pl Plan, it Item, secrets map[string]string) (string, *Detail, []byte) {
	ctx, cancel := context.WithTimeout(ctx, itemTime)
	defer cancel()
	if pr, ok := pairs[pl.Action]; ok {
		state, detail := pr.run(ctx, s, p, pl, it)
		return state, detail, nil
	}
	a, _ := actions.Get(pl.Action)
	obj, state, detail := s.unchanged(ctx, p, pl.Agent, a, it)
	if state != "" {
		return state, detail, nil
	}
	version := ""
	if a.IfMatch {
		version = it.Version
	}
	body := bodyOf(a, it.Args, secrets)
	complete(a, body, obj)
	status, answer, err := s.caller.Call(ctx, p, pl.Agent, a.Method(), fill(a.Path(), it.Args), queryOf(a, it.Args), body, version)
	state, detail = outcome(status, answer, err)
	for _, v := range secrets { // kept with the item and told to the agent: never with what was typed
		if detail != nil && v != "" && strings.Contains(detail.Params["message"], v) {
			delete(detail.Params, "message")
		}
	}
	if state == Done && a.MakesSecret { // for the person's one reading, and nowhere else
		s.keepMade(pl.ID, p.ID, it.N, answer)
	}
	if state == Done && a.Risk == actions.Own {
		return state, detail, putBack(a, it, obj, answer)
	}
	if state != Done || pl.Action != knowledgeRewrite || len(answer) > maxAnswer { // only what a pair takes up
		answer = nil
	}
	return state, detail, answer
}

// complete adds to the body of an edit what its route takes whole and the agent left out, as the
// object has it now: without it the route refuses, or empties the field without a word. Nothing of
// this is on the card, since nothing of it changes.
func complete(a actions.Action, body, obj map[string]any) {
	if body == nil || obj == nil || a.Method() != http.MethodPatch && a.Method() != http.MethodPut {
		return
	}
	for _, f := range a.Fields {
		now, has := obj[f.Name]
		if _, given := body[f.Name]; given || !has || now == nil || slices.Contains(a.Secret, f.Name) {
			continue
		}
		if !a.Whole { // a pointer, and in a PATCH raw JSON or a map, says by itself that it was left out
			if strings.HasPrefix(f.Type, "*") || strings.HasPrefix(f.Type, "optional[") ||
				a.Method() == http.MethodPatch && (f.Type == "json.RawMessage" || strings.HasPrefix(f.Type, "map[")) {
				continue
			}
		}
		if !fits(f.Type, now) { // the object shows the field in a shape the route does not take back
			names, ok := namesOf(now)
			if !ok || f.Type != "[]string" {
				continue
			}
			now = names
		}
		body[f.Name] = now
	}
}

// namesOf reads a list of objects as the names they carry: an access shows its hosts as objects
// and takes them back as names.
func namesOf(v any) ([]any, bool) {
	xs, ok := v.([]any)
	if !ok {
		return nil, false
	}
	names := make([]any, 0, len(xs))
	for _, x := range xs {
		o, _ := x.(map[string]any)
		name, ok := o["name"].(string)
		if !ok {
			return nil, false
		}
		names = append(names, name)
	}
	return names, true
}

// unchanged reads an item's object again, and returns it: with a state when it is gone or moved
// since it was shown.
func (s *Service) unchanged(ctx context.Context, p Person, agent string, a actions.Action, it Item) (map[string]any, string, *Detail) {
	b := reader{s: s, p: p, agent: agent}
	obj, found, read, err := b.object(ctx, a, it.Args)
	switch {
	case err != nil:
		return nil, Failed, &Detail{Code: "read_failed", Params: map[string]string{"error": err.Error()}}
	case !read:
		return nil, "", nil
	case !found:
		return nil, Skipped, &Detail{Code: "gone"}
	}
	if now := text(obj["version"]); it.Version != "" && now != it.Version {
		return nil, Skipped, &Detail{Code: "changed", Params: map[string]string{"was": it.Version, "now": now}}
	}
	if it.Version == "" && !reflect.DeepEqual(changes(a, obj, it.Args), it.Changes) { // no version to tell: what the card showed is no longer so
		return nil, Skipped, &Detail{Code: "changed"}
	}
	return obj, "", nil
}

// outcome is how a route's answer ends an item. A conflict of versions is the object changed
// meanwhile, and a 404 is the object gone: skipped, not failed. Another conflict (a name already
// taken) is the route's refusal, with its code.
func outcome(status int, answer []byte, err error) (string, *Detail) {
	switch {
	case err != nil:
		return Failed, &Detail{Code: "call_failed", Params: map[string]string{"error": err.Error()}}
	case status >= 200 && status < 300:
		return Done, nil
	case status == http.StatusNotFound:
		return Skipped, &Detail{Code: "gone"}
	case status == http.StatusPreconditionFailed || status == http.StatusConflict && codeOf(answer) == "version_conflict":
		return Skipped, &Detail{Code: "changed", Params: map[string]string{"code": codeOf(answer)}}
	}
	return Failed, &Detail{Code: "refused", Params: map[string]string{"status": strconv.Itoa(status), "code": codeOf(answer), "message": messageOf(answer)}}
}
