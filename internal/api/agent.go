// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/chat"
	"github.com/rbferreira/epiak/internal/investigate"
	"github.com/rbferreira/epiak/internal/knowledge"
	"github.com/rbferreira/epiak/internal/mcp"
	"github.com/rbferreira/epiak/internal/server"
)

// Spec 109, contracts/rest.md: the conversations with an agent plugin. A conversation is only ever
// its owner's: another person's answers 404, an administrator's too. Every route is for a session,
// not a token (a conversation is a person's, and a token has none), and while no agent plugin is on
// every route but GET /agent answers 404.
func (a *API) registerAgent() {
	read := access{perm: auth.PermRead, sessionOnly: true}
	a.handle("GET", "/agent", read, a.getAgentInfo)
	a.handle("GET", "/conversations", read, a.agentOnly(a.listConversations))
	a.handle("POST", "/conversations", read, a.agentOnly(a.startConversation))
	a.handle("GET", "/conversations/{id}", read, a.agentOnly(a.getConversation))
	a.handle("POST", "/conversations/{id}/messages", read, a.agentOnly(a.sayInConversation))
	a.handle("POST", "/conversations/{id}/proposals/{seq}/approve", access{perm: auth.PermOperate, sessionOnly: true}, a.agentOnly(a.decide(true)))
	a.handle("POST", "/conversations/{id}/proposals/{seq}/reject", access{perm: auth.PermOperate, sessionOnly: true}, a.agentOnly(a.decide(false)))
	a.handle("DELETE", "/conversations/{id}", read, a.agentOnly(a.deleteConversation))
}

// agentOn says whether an agent plugin is on now.
func (a *API) agentOn(ctx context.Context) bool {
	if a.Agent == nil {
		return false
	}
	_, ok := a.Agent.Agent(ctx)
	return ok
}

// agentOnly answers 404 while no agent plugin is on: there is no such place, no route, nothing.
func (a *API) agentOnly(fn handlerFunc) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		if !a.agentOn(r.Context()) {
			return server.Errorf(http.StatusNotFound, "not_found", nil)
		}
		return fn(w, r, p)
	}
}

// roleOf is the role an agent sees: an observer reads and nothing more.
func roleOf(r auth.Role) string {
	switch r {
	case auth.RoleAdmin:
		return agentapi.RoleAdmin
	case auth.RoleOperator:
		return agentapi.RoleOperator
	}
	return agentapi.RoleObserver
}

// personOf is the person asking, in their own language, or the installation's.
func (a *API) personOf(ctx context.Context, p auth.Principal) agentloop.Person {
	lang := p.User.Language
	if lang != agentapi.LangEN && lang != agentapi.LangPTBR {
		lang = knowledge.InstallationLanguage(ctx, a.DB)
	}
	return agentloop.Person{ID: p.User.ID, Name: p.User.Username, Role: roleOf(p.User.Role), Language: lang}
}

func (a *API) getAgentInfo(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if a.Agent == nil {
		server.WriteJSON(w, http.StatusOK, map[string]any{"on": false})
		return nil
	}
	brain, ok := a.Agent.Agent(r.Context())
	if !ok {
		server.WriteJSON(w, http.StatusOK, map[string]any{"on": false})
		return nil
	}
	per := a.personOf(r.Context(), p)
	suggestions := brain.Suggestions(per.Language)
	if suggestions == nil {
		suggestions = []string{}
	}
	hosts := 0
	if a.Investigations != nil {
		hosts = len(a.Investigations.Hosts(r.Context()))
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"on": true, "name": brain.Name(), "suggestions": suggestions,
		"can_run": p.Allows(auth.PermOperate), "hosts": hosts})
	return nil
}

// conversationJSON is a Conversation as the contract shows it.
func conversationJSON(c chat.Conversation) map[string]any {
	out := map[string]any{"id": c.ID, "title": c.Title, "agent": c.Agent, "state": c.State, "created_at": c.CreatedAt, "updated_at": c.UpdatedAt}
	if c.Subject.Incident != 0 {
		out["subject_incident"] = c.Subject.Incident
	}
	if c.Subject.Host != "" {
		out["subject_host"] = c.Subject.Host
	}
	return out
}

func (a *API) listConversations(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	list, err := a.Conversations.List(r.Context(), p.User.ID)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		out = append(out, conversationJSON(c))
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) startConversation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in struct {
		Text     string `json:"text" i18n:"external"`
		Incident int64  `json:"incident"`
		Host     string `json:"host"`
		Page     string `json:"page"` // where the person is (spec 114)
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Incident != 0 {
		var one int
		if a.DB.Read().QueryRowContext(r.Context(), `SELECT 1 FROM incidents WHERE id = ?`, in.Incident).Scan(&one) != nil {
			return server.Errorf(http.StatusNotFound, "not_found", nil)
		}
	}
	if in.Host != "" {
		if _, err := a.Inventory.GetHost(r.Context(), in.Host); err != nil {
			return err
		}
	}
	c, err := a.Agent.StartAt(r.Context(), a.personOf(r.Context(), p), in.Text, pagePath(in.Page), chat.Subject{Incident: in.Incident, Host: in.Host})
	if err != nil {
		return err
	}
	// What was said is never recorded: only that a conversation began, and about what.
	a.record(r.Context(), r, p, "conversation.started", "conversation:"+strconv.FormatInt(c.ID, 10), map[string]any{"incident": in.Incident, "host": in.Host})
	server.WriteJSON(w, http.StatusCreated, conversationJSON(c))
	return nil
}

func (a *API) getConversation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	v, err := a.Agent.View(r.Context(), a.personOf(r.Context(), p), id)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, map[string]any{"conversation": conversationJSON(v.Conversation), "entries": v.Entries, "doing": v.Doing})
	return nil
}

func (a *API) sayInConversation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Text string `json:"text" i18n:"external"`
		Page string `json:"page"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := a.Agent.SayAt(r.Context(), a.personOf(r.Context(), p), id, in.Text, pagePath(in.Page)); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "conversation.message", "conversation:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// decide approves or rejects a proposal of the conversation. Only its owner may, and only an
// operator or an administrator: the route says so, and the loop checks again. The audit entry is
// the investigation service's, which also holds what ran.
func (a *API) decide(approve bool) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
		id, err := pathID(r)
		if err != nil {
			return err
		}
		seq, err := strconv.Atoi(r.PathValue("seq"))
		if err != nil || seq < 1 {
			return server.Errorf(http.StatusNotFound, "not_found", nil)
		}
		if err := a.Agent.Decide(r.Context(), a.personOf(r.Context(), p), id, seq, approve); err != nil {
			switch {
			case errors.Is(err, investigate.ErrNoProposal):
				return server.Errorf(http.StatusConflict, "proposal_not_waiting", nil)
			case errors.Is(err, investigate.ErrExpired):
				return server.Errorf(http.StatusConflict, "proposal_expired", nil)
			case errors.Is(err, investigate.ErrModeChanged):
				return server.Errorf(http.StatusConflict, "repair_mode_changed", nil)
			}
			return err
		}
		w.WriteHeader(http.StatusAccepted)
		return nil
	}
}

func (a *API) deleteConversation(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.Conversations.Delete(r.Context(), p.User.ID, id); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "conversation.deleted", "conversation:"+strconv.FormatInt(id, 10), nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// pageQuery is the only query a page keeps: the tab or the view a screen opens on.
var pageQuery = regexp.MustCompile(`^(view|tab)=[a-z0-9_-]{1,30}$`)

// pagePath is a page the person's browser says they are on, held to a path of this interface, or ""
// when it is not one: it is a hint, so a message never fails over it. The agent reads it beside its
// instructions and a person can be led to a link, so what a link can be filled with (the query but
// for the view, the fragment, spaces, quotes) does not pass.
func pagePath(page string) string {
	path, _, _ := strings.Cut(page, "#")
	path, query, _ := strings.Cut(path, "?")
	if len(path) > agentapi.MaxPage || !strings.HasPrefix(path, "/") || strings.Contains(path, "//") || strings.Contains(path, "..") ||
		strings.ContainsFunc(path, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/-_.~:@", r)
		}) {
		return ""
	}
	if pageQuery.MatchString(query) {
		query = "?" + query
	} else {
		query = ""
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	for _, s := range actions.Screens() {
		p, _, _ := strings.Cut(strings.TrimPrefix(s.Path, "/"), "?")
		if p, _, _ = strings.Cut(p, "/"); p == first || first == "" {
			return path + query
		}
	}
	return ""
}

// agentError maps the errors of conversations to answers.
func agentError(err error) (error, bool) {
	switch {
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, agentloop.ErrNoAgent):
		return server.Errorf(http.StatusNotFound, "not_found", nil), true
	case errors.Is(err, chat.ErrBusy):
		return server.Errorf(http.StatusConflict, "conversation_busy", nil), true
	case errors.Is(err, chat.ErrPlanRuns):
		return server.Errorf(http.StatusConflict, "conversation_plan_running", nil), true
	case errors.Is(err, chat.ErrTooMany):
		return server.Errorf(http.StatusConflict, "conversation_limit", nil), true
	case errors.Is(err, chat.ErrFull):
		return server.Errorf(http.StatusConflict, "conversation_full", nil), true
	case errors.Is(err, agentloop.ErrEmptyText):
		return fieldError("text", "conversation_message_empty", nil), true
	case errors.Is(err, agentloop.ErrTextTooLong):
		return fieldError("text", "conversation_message_too_long", map[string]any{"max": agentloop.MaxMessage}), true
	case errors.Is(err, agentloop.ErrForbidden):
		return server.Errorf(http.StatusForbidden, "forbidden", nil), true
	case errors.Is(err, agentloop.ErrChangeNotWaiting):
		return server.Errorf(http.StatusConflict, "change_not_waiting", nil), true
	case errors.Is(err, agentloop.ErrChangeExpired):
		return server.Errorf(http.StatusConflict, "change_expired", nil), true
	}
	return nil, false
}

// agentPrincipalID marks the principal of an agent's tool: not a session (so no route reserved for
// sessions is reached) and no real token (so nothing is looked up or recorded as one). A change the
// person approved runs under it read-write, with the agent's name in TokenName (spec 113).
const agentPrincipalID = -1

type principalKey struct{}

// withPrincipal carries a signed-in person's identity to the handlers of an in-process call. Only
// code in this process can set it; nothing from the wire reaches the context.
func withPrincipal(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func principalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(auth.Principal)
	return p, ok
}

// AgentTools runs the read tools of the MCP server as a signed-in person, for an agent: through
// the same handlers, with the person's role, read scope, and no token minted or kept.
type AgentTools struct {
	API   *API
	MCP   *mcp.Server
	Words agentloop.Messages
}

// NewAgentTools returns the read tools of a, run as the people who ask.
func NewAgentTools(a *API, words agentloop.Messages) *AgentTools {
	return &AgentTools{API: a, MCP: &mcp.Server{API: a.Server.Handler, Now: a.Clock.Now}, Words: words}
}

// List offers every tool that does not write, then find_action and do_action (spec 114), through
// which anything else is asked for. Spec 113's changing tools are no longer offered: they stay on
// the MCP server, and a change already waiting in a conversation is still shown and made.
func (t *AgentTools) List(p agentloop.Person) []agentapi.Tool {
	var out []agentapi.Tool
	for _, tool := range mcp.ReadTools() {
		schema, _ := json.Marshal(tool.Schema())
		out = append(out, agentapi.Tool{Name: tool.Name, What: tool.Description, Args: schema})
	}
	return append(out, agentTools()...)
}

func roleFor(role string) auth.Role {
	switch role {
	case agentapi.RoleAdmin:
		return auth.RoleAdmin
	case agentapi.RoleOperator:
		return auth.RoleOperator
	}
	return auth.RoleViewer
}

// Run runs one read tool as the person.
func (t *AgentTools) Run(ctx context.Context, p agentloop.Person, name string, args json.RawMessage) (string, string, []agentloop.Ref, error) {
	if name == agentloop.ToolFindAction {
		result, summary, err := t.findAction(p, args)
		return result, summary, nil, err
	}
	var in map[string]any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return "", "", nil, errors.New("the arguments are not one JSON object")
		}
	}
	principal := auth.Principal{User: auth.User{ID: p.ID, Username: p.Name, Role: roleFor(p.Role), Language: p.Language},
		TokenID: agentPrincipalID, TokenName: "agent", Scope: auth.ScopeRead}
	ctx = mcp.WithLanguage(withPrincipal(ctx, principal), p.Language)
	body, err := t.MCP.RunRead(ctx, name, in)
	if err != nil {
		return "", "", nil, err
	}
	found, n := mcp.Refs(body)
	refs := make([]agentloop.Ref, len(found))
	for i, f := range found {
		refs[i] = agentloop.Ref{Ref: f.Ref, To: f.To}
	}
	return string(body), t.summary(p.Language, n), refs, nil
}
