// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/server"
)

// Spec 114, ADR-0023: the plans an agent asks for. A plan is read, decided and stopped by a person
// in a session, never by a token or a panel: its owner's, or, for one of the learning mode, any
// operator's. Approved, its items run through this API's own routes, in process, as that person.

// PlanEvent is the type of the live stream's event that a plan or one of its items changed.
const PlanEvent = "plan"

func (a *API) registerPlans() {
	acc := access{perm: auth.PermRead, sessionOnly: true}
	a.handle("GET", "/plans/{id}", acc, a.getPlan)
	a.handle("POST", "/plans/{id}/decide", acc, a.decidePlan)
	a.handle("POST", "/plans/{id}/stop", acc, a.stopPlan)
	a.handle("POST", "/plans/{id}/undo", acc, a.undoPlan)
}

// planPerson is a person as plans knows them: the role is the account's.
func planPerson(u auth.User) plans.Person {
	return plans.Person{ID: u.ID, Name: u.Username, Role: string(u.Role), Language: u.Language}
}

func (a *API) planID(r *http.Request) (int64, error) {
	if a.Plans == nil {
		return 0, server.Errorf(http.StatusNotFound, "not_found", nil)
	}
	return pathID(r)
}

func (a *API) getPlan(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := a.planID(r)
	if err != nil {
		return err
	}
	who := planPerson(p.User)
	pl, err := a.Plans.Get(r.Context(), who, id)
	if err != nil {
		return err
	}
	if made := a.Plans.Made(who, id); len(made) > 0 { // once, to the person who ran it
		for i := range pl.Items {
			pl.Items[i].Made = made[pl.Items[i].N]
		}
	}
	pl.Says, pl.Undo = actions.Sentence(pl.Action, a.language(r)), a.Plans.Undoable(pl)
	if pl.State != plans.Waiting { // the card shows them to be approved; asked again at every item, a long queue's weigh a megabyte
		for i := range pl.Items {
			pl.Items[i].Changes = []plans.Change{}
		}
	}
	server.WriteJSONGzip(w, r, http.StatusOK, pl)
	return nil
}

func (a *API) decidePlan(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := a.planID(r)
	if err != nil {
		return err
	}
	var in struct {
		Approve bool              `json:"approve"`
		Left    []int             `json:"left"`
		Secrets map[string]string `json:"secrets"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	who := planPerson(p.User)
	pl, err := a.Plans.Get(r.Context(), who, id)
	if err != nil {
		return err
	}
	if in.Approve { // what its screen protects with re-authentication, the card does too (ADR-0020)
		for _, c := range plans.Calls(pl.Action) {
			if acc, ok := a.access[actionRoute(c)]; ok && acc.reauth != reauthNever {
				if err := a.requireReauth(p); err != nil {
					return err
				}
			}
		}
	}
	ctx := withRunOrigin(r.Context(), runOrigin{reauthUntil: p.ReauthUntil, source: a.source(r)})
	err = a.Plans.Decide(ctx, who, plans.Interface, id, plans.Decision{Approve: in.Approve, Left: in.Left, Secrets: in.Secrets})
	if err != nil {
		return err
	}
	// How many and where, never what an argument holds.
	a.record(r.Context(), r, p, "plan.decided", "plan:"+strconv.FormatInt(id, 10), map[string]any{
		"action": pl.Action, "approved": in.Approve, "items": len(pl.Items), "unticked": len(in.Left), "where": plans.Interface})
	a.planMoved(r.Context(), id)
	if !in.Approve {
		a.planEnded(r.Context(), pl)
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (a *API) stopPlan(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := a.planID(r)
	if err != nil {
		return err
	}
	if err := a.Plans.Stop(r.Context(), planPerson(p.User), id); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "plan.stopped", "plan:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// undoPlan puts back a person's own things a plan changed, within the hour (FR-007).
func (a *API) undoPlan(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := a.planID(r)
	if err != nil {
		return err
	}
	if err := a.Plans.Undo(r.Context(), planPerson(p.User), id); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "plan.undone", "plan:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// actionRoute is the key of the access table for a catalogue action ("POST /users").
func actionRoute(action string) string {
	method, path, _ := strings.Cut(action, " ")
	return method + " " + Prefix + path
}

// planError maps the errors of plans to answers.
func planError(err error) (error, bool) {
	var refusal *plans.Refusal
	switch {
	case errors.Is(err, plans.ErrNotFound):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, plans.ErrDecided):
		return server.Errorf(http.StatusConflict, "plan_decided", nil), true
	case errors.Is(err, plans.ErrExpired):
		return server.Errorf(http.StatusConflict, "plan_expired", nil), true
	case errors.Is(err, plans.ErrNotRunning):
		return server.Errorf(http.StatusConflict, "plan_not_running", nil), true
	case errors.Is(err, plans.ErrNotUndoable):
		return server.Errorf(http.StatusConflict, "plan_not_undoable", nil), true
	case errors.Is(err, plans.ErrInterfaceOnly), errors.Is(err, plans.ErrNeedsApproval):
		return server.Errorf(http.StatusConflict, "plan_decided", nil), true
	case errors.Is(err, plans.ErrSecretMissing):
		field := strings.TrimPrefix(err.Error(), plans.ErrSecretMissing.Error()+": ")
		return fieldError(field, "plan_secret_missing", nil), true
	case errors.Is(err, plans.ErrBadDecision):
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil), true
	case errors.Is(err, plans.ErrForbidden):
		return server.Errorf(http.StatusForbidden, "forbidden", nil), true
	case errors.As(err, &refusal):
		return server.Errorf(http.StatusConflict, "plan_refused", nil), true
	}
	return nil, false
}

// runOrigin is what a run keeps of the request that approved it: when the re-authentication window
// of that session closes, and where the person was. It travels in the context of the run.
type runOrigin struct {
	reauthUntil time.Time
	source      string
}

type runOriginKey struct{}

func withRunOrigin(ctx context.Context, o runOrigin) context.Context {
	return context.WithValue(ctx, runOriginKey{}, o)
}

// PlanCaller is how a plan's items reach the API: its own handler, in process, as a person.
func (a *API) PlanCaller() plans.Caller { return planCaller{a: a} }

type planCaller struct{ a *API }

// Allows is the API's own rule: the permission the route asks of a role.
func (c planCaller) Allows(role, method, path string) bool {
	acc, ok := c.a.access[method+" "+Prefix+path]
	if !ok || acc.public {
		return false
	}
	return auth.Principal{User: auth.User{Role: auth.Role(role)}, Scope: auth.ScopeReadWrite}.Allows(acc.perm)
}

// Reauth is the API's own rule too: what decidePlan asks of a session before approving.
func (c planCaller) Reauth(method, path string) bool {
	acc, ok := c.a.access[method+" "+Prefix+path]
	return ok && acc.reauth != reauthNever
}

// Call calls one route as the person, as they are in the database now: their role, whether the
// account is disabled, must change its password or set up two-factor. The principal is a
// person's, not a token's (TokenID 0), so what only people may do is done (ADR-0015); it carries a
// CSRF value of its own, sent as the header, the re-authentication window of the session that
// approved (never longer) and the agent's name for the audit log.
func (c planCaller) Call(ctx context.Context, p plans.Person, agent, method, path string, query url.Values, body any, version string) (int, []byte, error) {
	a := c.a
	u, err := a.Auth.GetUser(ctx, p.ID)
	if errors.Is(err, auth.ErrNotFound) {
		return http.StatusUnauthorized, []byte(`{"code":"unauthenticated"}`), nil
	}
	if err != nil {
		return 0, nil, err
	}
	if u.Disabled {
		return http.StatusUnauthorized, []byte(`{"code":"unauthenticated"}`), nil
	}
	policy, err := a.Auth.TwoFactorPolicy(ctx)
	if err != nil {
		return 0, nil, err
	}
	csrf := make([]byte, 24)
	if _, err := rand.Read(csrf); err != nil {
		return 0, nil, err
	}
	origin, _ := ctx.Value(runOriginKey{}).(runOrigin)
	principal := auth.Principal{User: u, Scope: auth.ScopeReadWrite, CSRFToken: base64.RawURLEncoding.EncodeToString(csrf),
		ReauthUntil: origin.reauthUntil, MustSetUp: policy.Requires(u.Role) && !u.TwoFactor, Agent: agent}
	var rd *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(raw)
	}
	target := Prefix + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var req *http.Request
	if rd != nil {
		req, err = http.NewRequestWithContext(withPrincipal(ctx, principal), method, target, rd)
	} else {
		req, err = http.NewRequestWithContext(withPrincipal(ctx, principal), method, target, nil)
	}
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set(CSRFHeader, principal.CSRFToken)
	req.Header.Set("Accept", "application/json")
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if version != "" {
		req.Header.Set("If-Match", version)
	}
	if u.Language != "" {
		req.Header.Set("Accept-Language", u.Language)
	}
	if origin.source != "" {
		req.RemoteAddr = net.JoinHostPort(origin.source, "0")
	}
	rec := httptest.NewRecorder()
	a.Server.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes(), nil
}

// PlanEvents tells the live stream how a plan goes and, when it ends, the conversation it belongs
// to: its next step runs (spec 114).
func (a *API) PlanEvents() plans.Events { return planEvents{a: a} }

type planEvents struct{ a *API }

func (e planEvents) Item(planID int64, _ plans.Item) {
	e.a.publish(PlanEvent, map[string]int64{"id": planID})
	if e.a.Notify != nil {
		e.a.Notify.PlanProgress(context.Background(), planID)
	}
}

func (e planEvents) Done(pl plans.Plan) {
	e.a.planMoved(context.Background(), pl.ID)
	e.a.planEnded(context.Background(), pl)
}

// planMoved tells the live stream that a plan changed, and its Telegram message when it has one.
func (a *API) planMoved(ctx context.Context, id int64) {
	a.publish(PlanEvent, map[string]int64{"id": id})
	if a.Notify != nil {
		a.Notify.PlanMoved(ctx, id)
	}
}

// PlanDecidedInTelegram does for a decision taken in Telegram what decidePlan does after one: the
// same audit entry, the live stream, and the conversation's next step when it was declined.
func (a *API) PlanDecidedInTelegram(ctx context.Context, p plans.Person, pl plans.Plan, approved bool, unticked int) {
	err := a.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorUser, ActorID: p.ID, ActorName: p.Name, Action: "plan.decided",
		Object: "plan:" + strconv.FormatInt(pl.ID, 10), Source: plans.Telegram, Detail: map[string]any{
			"action": pl.Action, "approved": approved, "items": len(pl.Items), "unticked": unticked, "where": plans.Telegram}})
	if err != nil {
		a.Log.ErrorContext(ctx, "audit record failed", "action", "plan.decided", "err", err)
	}
	a.publish(PlanEvent, map[string]int64{"id": pl.ID})
	if !approved {
		a.planEnded(ctx, pl)
	}
}

// planEnded runs the next step of the conversation a plan belongs to, as its owner is now.
func (a *API) planEnded(ctx context.Context, pl plans.Plan) {
	if a.Agent == nil || pl.ConversationID == 0 || pl.UserID() == 0 {
		return
	}
	u, err := a.Auth.GetUser(ctx, pl.UserID())
	if err != nil || u.Disabled {
		return
	}
	a.Agent.Resume(ctx, a.personOf(ctx, auth.Principal{User: u}), pl.ConversationID)
}

// ExpirePlans writes down the plans that waited past their time, and tells their conversations.
func (a *API) ExpirePlans(ctx context.Context) error {
	if a.Plans == nil {
		return nil
	}
	gone, err := a.Plans.ExpireDue(ctx)
	if err != nil {
		return err
	}
	for _, pl := range gone {
		a.planMoved(ctx, pl.ID)
		a.planEnded(ctx, pl)
	}
	return nil
}

// Plan is where a plan of a conversation stands, for the agent's history (agentloop.Plans): its
// state, and the same in the plugin's English with the first ten items that failed or were
// skipped, and why. The names of the items are the objects' own and reach the plugin fenced.
func (a *API) Plan(ctx context.Context, p agentloop.Person, id int64) (agentapi.PlanState, string, error) {
	if a.Plans == nil {
		return agentapi.PlanState{}, "", plans.ErrNotFound
	}
	pl, err := a.Plans.Get(ctx, plans.Person{ID: p.ID, Name: p.Name, Role: string(roleFor(p.Role)), Language: p.Language}, id)
	if err != nil {
		return agentapi.PlanState{}, "", err
	}
	st := agentapi.PlanState{ID: pl.ID, Action: pl.Action, State: pl.State, Counts: map[string]int{}}
	for _, it := range pl.Items {
		st.Counts[it.State]++
	}
	return st, planWords(pl, st.Counts, p.Language), nil
}

// planWords says a plan's state to the plugin.
func planWords(pl plans.Plan, counts map[string]int, lang string) string {
	var w strings.Builder
	fmt.Fprintf(&w, "plan %d, %s on %d objects: ", pl.ID, pl.Action, len(pl.Items))
	switch pl.State {
	case plans.Waiting:
		w.WriteString("waiting for the person on its card; nothing has run.")
	case plans.Running:
		w.WriteString("running now, outside your step.")
	case plans.Declined:
		w.WriteString("the person declined it; nothing was done.")
	case plans.Expired:
		w.WriteString("nobody answered in time, so it expired; nothing was done.")
	default:
		fmt.Fprintf(&w, "%s.", pl.State)
	}
	var parts []string
	for _, s := range []string{plans.Done, plans.Failed, plans.Skipped, plans.Left, plans.Unknown} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	if len(parts) > 0 && pl.State != plans.Waiting {
		fmt.Fprintf(&w, " Items: %s.", strings.Join(parts, ", "))
	}
	if pl.Detail != nil {
		fmt.Fprintf(&w, " Why it ended: %s.", pl.Detail.Code)
	}
	shown := 0
	for _, it := range pl.Items {
		notDone := it.State == plans.Failed || it.State == plans.Skipped || it.State == plans.Left && !it.Chosen && it.Detail != nil
		if !notDone || shown == 10 {
			continue
		}
		if shown == 0 {
			w.WriteString(" Not done:")
		}
		shown++
		why := "no reason given"
		if it.Detail != nil {
			why = it.Detail.Code
			for _, k := range []string{"status", "code", "field", "message"} {
				if v := it.Detail.Params[k]; v != "" {
					if k == "field" {
						v = actions.Label("fields."+v, lang) // an entry's, as the person's screens call it
					}
					why += " " + v
				}
			}
		}
		fmt.Fprintf(&w, " item %d %q: %s, %s;", it.N, it.Name, it.State, why)
	}
	return w.String()
}
