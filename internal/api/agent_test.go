// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/agentloop"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/chat"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/notebook"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/study"
)

// testAgent is the agent plugin of the API tests: off until a test turns it on, and answering each
// turn from a function.
type testAgent struct {
	mu  sync.Mutex
	on  bool
	fn  func(n int, in agentapi.In) agentapi.Out
	ins []agentapi.In
}

func (t *testAgent) Agent(context.Context) (agentapi.Brain, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t, t.on
}

func (t *testAgent) Name() string { return "Epibot" }
func (t *testAgent) Suggestions(lang string) []string {
	if lang == "pt-BR" {
		return []string{"Verifique o alerta"}
	}
	return []string{"Check the alert"}
}

func (t *testAgent) Turn(_ context.Context, in agentapi.In) (agentapi.Out, error) {
	t.mu.Lock()
	t.ins = append(t.ins, in)
	n, fn := len(t.ins), t.fn
	t.mu.Unlock()
	if fn == nil {
		return agentapi.Out{Say: &agentapi.Say{Text: "hello"}}, nil
	}
	return fn(n, in), nil
}

func (t *testAgent) turn(on bool, fn func(n int, in agentapi.In) agentapi.Out) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.on, t.fn = on, fn
}

type noModel struct{}

func (noModel) Ask(context.Context, string, string, string, json.RawMessage, int64) (string, int, int, error) {
	return "", 0, 0, agentloop.ErrFeatureOff
}

// wireAgent gives an API the conversations of spec 109 over a fake agent plugin, with the real read
// tools and the real host bridge.
func wireAgent(a *API, cat *i18n.Catalog) *testAgent {
	ta := &testAgent{}
	a.Conversations = chat.New(a.DB, a.Clock)
	a.Agent = &agentloop.Service{Store: a.Conversations, Brains: ta, Models: noModel{}, Hosts: &agentloop.HostBridge{Inv: a.Investigations},
		Words: cat, Audit: a.Audit, Log: a.Log, Timeout: 10 * time.Second}
	a.Agent.Tools = NewAgentTools(a, cat)
	a.Plans = plans.New(a.DB, a.Clock, a.PlanCaller(), a.PlanEvents()) // spec 114
	a.Agent.Plans = a
	a.Learnings = &study.LearningStore{DB: a.DB, Clock: a.Clock} // spec 115
	a.Study = &study.Night{DB: a.DB, Notebook: notebook.New(a.DB, a.Clock, func() *time.Location { return time.UTC }), Brains: ta,
		Learning: a.Learnings.Get, Clock: a.Clock, Loc: func() *time.Location { return time.UTC }, Wake: make(chan struct{}, 1),
		Changed: func() { a.publish(StudyEvent, nil) },
		Ask: func(context.Context, string, string, json.RawMessage) (string, int, int, error) {
			return "{}", 5, 5, nil
		}}
	return ta
}

// as signs in a new user with a role, or the administrator.
func (e *env) as(role string) *client {
	e.t.Helper()
	admin := e.client()
	e.expect(admin.login(auth.DefaultAdminName, newPassword), 200, "")
	if role == "admin" {
		return admin
	}
	name := "u" + role + fmt.Sprint(time.Now().UnixNano()%100000)
	e.expect(admin.do("POST", "/users", map[string]any{"username": name, "password": newPassword, "role": role}), 201, "")
	c := e.client()
	e.expect(c.login(name, newPassword), 200, "")
	return c
}

func (e *env) openIncident() int64 {
	e.t.Helper()
	var id int64
	err := e.api.DB.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(context.Background(), `INSERT INTO incidents (root, root_name, severity, state, opened_at)
			VALUES ('host:web1', 'web1', 'high', 'open', ?)`, db.FormatTime(e.clock.Now()))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// settled reads a conversation until its step is over.
func (e *env) settled(c *client, id any) resp {
	e.t.Helper()
	for range 200 {
		r := c.do("GET", fmt.Sprintf("/conversations/%v", id), nil)
		if r.status != 200 {
			e.t.Fatalf("reading the conversation: %d %v", r.status, r.body)
		}
		if conv, _ := r.body["conversation"].(map[string]any); conv["state"] == "idle" {
			return r
		}
		time.Sleep(25 * time.Millisecond)
	}
	e.t.Fatal("the conversation never went idle")
	return resp{}
}

func entryRoles(r resp) string {
	var out []string
	for _, x := range r.body["entries"].([]any) {
		out = append(out, x.(map[string]any)["role"].(string))
	}
	return strings.Join(out, ",")
}

// While no agent plugin is on there is no place, no route, nothing: every route but GET /agent
// answers 404, and so do the host AI's own.
func TestAgentRoutesAre404WithoutAnAgent(t *testing.T) {
	e := newEnv(t, newPassword)
	admin := e.as("admin")
	if r := admin.do("GET", "/agent", nil); r.status != 200 || r.body["on"] != false {
		t.Fatalf("GET /agent: %d %v", r.status, r.body)
	}
	for _, route := range [][2]string{{"GET", "/conversations"}, {"POST", "/conversations"}, {"GET", "/conversations/1"},
		{"POST", "/conversations/1/messages"}, {"POST", "/conversations/1/proposals/2/approve"}, {"POST", "/conversations/1/proposals/2/reject"},
		{"DELETE", "/conversations/1"}, {"GET", "/ai/host-access"}, {"GET", "/ai/host-accesses"}, {"GET", "/ai/host-accesses/1"},
		{"GET", "/incidents/1/investigations"}, {"POST", "/incidents/1/investigations"}, {"GET", "/investigations/1"},
		{"POST", "/investigations/1/approve"}, {"POST", "/investigations/1/decline"}} {
		var body any
		if route[0] != "GET" && route[0] != "DELETE" {
			body = map[string]any{"text": "hi"}
		}
		e.expect(admin.do(route[0], route[1], body), 404, "not_found")
	}
	e.agent.turn(true, nil)
	e.expect(admin.do("GET", "/ai/host-accesses", nil), 200, "")
	if r := admin.do("GET", "/agent", nil); r.body["on"] != true || r.body["name"] != "Epibot" {
		t.Errorf("GET /agent with an agent: %v", r.body)
	}
}

func TestAgentInfoSaysWhatThePersonMay(t *testing.T) {
	e := newEnv(t, newPassword)
	e.agent.turn(true, nil)
	op, viewer := e.as("operator"), e.as("viewer")
	if r := op.do("GET", "/agent", nil); r.body["can_run"] != true || r.body["hosts"] != float64(0) || fmt.Sprint(r.body["suggestions"]) != "[Check the alert]" {
		t.Errorf("operator: %v", r.body)
	}
	if r := viewer.do("GET", "/agent", nil); r.body["can_run"] != false {
		t.Errorf("viewer: %v", r.body)
	}
}

// A question, the agent consulting a read tool as the person (through the real handlers, no token),
// an answer with one fact that has a source and one that has none; the audit log says that it
// happened and what, never the words.
func TestConversationEndToEnd(t *testing.T) {
	e := newEnv(t, newPassword)
	inc := e.openIncident()
	e.agent.turn(true, func(n int, in agentapi.In) agentapi.Out {
		if n == 1 {
			return agentapi.Out{Consult: &agentapi.Consult{Tool: "list_incidents", Args: json.RawMessage(`{"state":"open"}`)}}
		}
		return agentapi.Out{Say: &agentapi.Say{Text: "web1 is down", Conclusion: "The web1 incident is open", CheckFirst: "its checks", Facts: []agentapi.Fact{
			{Ref: fmt.Sprintf("incident:%d", inc), Text: "it is open"}, {Ref: "incident:9999", Text: "made up"}}}}
	})
	op := e.as("operator")
	r := op.do("POST", "/conversations", map[string]any{"text": "SECRET-QUESTION what happened to web1?", "host": "web1"})
	if r.status != 404 { // web1 is not a monitored host in this environment
		t.Fatalf("a conversation about a host that does not exist: %d %v", r.status, r.body)
	}
	e.expect(op.do("POST", "/conversations", map[string]any{"text": "q", "incident": 424242}), 404, "not_found")
	e.expect(op.do("POST", "/conversations", map[string]any{"text": "   "}), 400, "conversation_message_empty")
	e.expect(op.do("POST", "/conversations", map[string]any{"text": strings.Repeat("a", agentloop.MaxMessage+1)}), 400, "conversation_message_too_long")
	r = op.do("POST", "/conversations", map[string]any{"text": "SECRET-QUESTION what happened?", "incident": inc})
	e.expect(r, 201, "")
	if r.body["state"] != "working" || r.body["agent"] != "Epibot" || r.body["subject_incident"] != float64(inc) {
		t.Errorf("the new conversation: %v", r.body)
	}
	id := r.body["id"]
	view := e.settled(op, id)
	if got := entryRoles(view); got != "person,tool,agent" {
		t.Fatalf("entries %s: %s", got, view.raw)
	}
	entries := view.body["entries"].([]any)
	tool := entries[1].(map[string]any)["body"].(map[string]any)
	if tool["ok"] != true || tool["name"] != "list_incidents" || tool["result"] != nil || tool["args"] != nil {
		t.Errorf("tool entry %v", tool)
	}
	answer := entries[2].(map[string]any)["body"].(map[string]any)
	facts, _ := answer["facts"].([]any)
	if answer["dropped"] != float64(1) || len(facts) != 1 || facts[0].(map[string]any)["to"] != fmt.Sprintf("/incidents/%d", inc) {
		t.Errorf("answer %v", answer)
	}
	if view.body["doing"] != nil {
		t.Errorf("doing %v on an idle conversation", view.body["doing"])
	}
	// The tool ran as the operator, through the API, and minted no token.
	var tokens int
	if err := e.api.DB.Read().QueryRow(`SELECT COUNT(*) FROM api_tokens`).Scan(&tokens); err != nil || tokens != 0 {
		t.Errorf("%d tokens after an agent's consultation, %v", tokens, err)
	}
	// A message in the same conversation, then the list.
	e.agent.turn(true, nil)
	if r := op.do("POST", fmt.Sprintf("/conversations/%v/messages", id), map[string]any{"text": "thanks"}); r.status != 202 {
		t.Fatalf("message: %d %v", r.status, r.body)
	}
	view = e.settled(op, id)
	if got := entryRoles(view); got != "person,tool,agent,person,agent" {
		t.Errorf("entries %s", got)
	}
	list := op.do("GET", "/conversations", nil)
	if len(list.list) != 1 || list.list[0].(map[string]any)["title"] != "SECRET-QUESTION what happened?" {
		t.Errorf("list %v", list.list)
	}
	// The audit log keeps that it happened, never what was said.
	rows, err := e.api.DB.Read().Query(`SELECT action, object, detail FROM audit_log WHERE object LIKE 'conversation:%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	for rows.Next() {
		var action, object, detail string
		if err := rows.Scan(&action, &object, &detail); err != nil {
			t.Fatal(err)
		}
		seen[action] = true
		if strings.Contains(detail, "SECRET") || strings.Contains(detail, "thanks") {
			t.Errorf("the audit entry %s carries the conversation: %s", action, detail)
		}
	}
	if !seen["conversation.started"] || !seen["conversation.message"] {
		t.Errorf("audited %v", seen)
	}
	e.expect(op.do("DELETE", fmt.Sprintf("/conversations/%v", id), nil), 204, "")
	e.expect(op.do("GET", fmt.Sprintf("/conversations/%v", id), nil), 404, "not_found")
}

// A conversation is its owner's alone: another person's, an administrator's too, finds nothing.
func TestConversationsArePrivate(t *testing.T) {
	e := newEnv(t, newPassword)
	e.agent.turn(true, nil)
	owner, viewer, admin := e.as("operator"), e.as("viewer"), e.as("admin")
	r := owner.do("POST", "/conversations", map[string]any{"text": "mine"})
	e.expect(r, 201, "")
	id := r.body["id"]
	e.settled(owner, id)
	for who, c := range map[string]*client{"viewer": viewer, "admin": admin} {
		path := fmt.Sprintf("/conversations/%v", id)
		e.expect(c.do("GET", path, nil), 404, "not_found")
		e.expect(c.do("POST", path+"/messages", map[string]any{"text": "mine now"}), 404, "not_found")
		if who == "viewer" { // an observer approves nothing, so the route says so before it looks
			e.expect(c.do("POST", path+"/proposals/2/approve", nil), 403, "forbidden")
			e.expect(c.do("POST", path+"/proposals/2/reject", nil), 403, "forbidden")
		} else {
			e.expect(c.do("POST", path+"/proposals/2/approve", nil), 404, "not_found")
			e.expect(c.do("POST", path+"/proposals/2/reject", nil), 404, "not_found")
		}
		e.expect(c.do("DELETE", path, nil), 404, "not_found")
		if l := c.do("GET", "/conversations", nil); len(l.list) != 0 {
			t.Errorf("%s sees %v", who, l.list)
		}
	}
	if got := entryRoles(owner.do("GET", fmt.Sprintf("/conversations/%v", id), nil)); got != "person,agent" {
		t.Errorf("the owner's conversation was touched: %s", got)
	}
}

// An observer approves nothing; a decision on an entry that is no proposal is a 404, and a
// conversation answers one message at a time.
func TestConversationDecisionsAndBusy(t *testing.T) {
	e := newEnv(t, newPassword)
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	e.agent.turn(true, func(int, agentapi.In) agentapi.Out {
		entered <- struct{}{}
		<-release
		return agentapi.Out{Say: &agentapi.Say{Text: "done"}}
	})
	viewer, op := e.as("viewer"), e.as("operator")
	e.expect(viewer.do("POST", "/conversations/1/proposals/2/approve", nil), 403, "forbidden")
	r := op.do("POST", "/conversations", map[string]any{"text": "slow one"})
	e.expect(r, 201, "")
	id := r.body["id"]
	<-entered
	path := fmt.Sprintf("/conversations/%v", id)
	e.expect(op.do("POST", path+"/messages", map[string]any{"text": "again"}), 409, "conversation_busy")
	if r := op.do("GET", path, nil); r.body["doing"] == nil || r.body["doing"].(map[string]any)["kind"] != "model" {
		t.Errorf("doing %v", r.body["doing"])
	}
	close(release)
	e.settled(op, id)
	e.expect(op.do("POST", path+"/proposals/1/approve", nil), 404, "not_found") // entry 1 is the question
	e.expect(op.do("POST", path+"/proposals/x/approve", nil), 404, "not_found")
}

// An API token has no conversations: a person's, not a script's.
func TestConversationsAreNotForTokens(t *testing.T) {
	e := newEnv(t, newPassword)
	e.agent.turn(true, nil)
	admin := e.as("admin")
	r := admin.do("POST", "/tokens", map[string]any{"name": "ci", "scope": "read-write"})
	tok := e.client()
	tok.token, _ = r.body["value_once"].(string)
	e.expect(tok.do("GET", "/conversations", nil), 403, "session_required")
	e.expect(tok.do("POST", "/conversations", map[string]any{"text": "hi"}), 403, "session_required")
	e.expect(tok.do("GET", "/agent", nil), 403, "session_required")
}

// The read tools an agent is offered change nothing, and one that writes, or is unknown, is
// refused whatever its name; what runs is the person's own reading.
func TestAgentToolsAreReadOnlyAndAsThePerson(t *testing.T) {
	e := newEnv(t, newPassword)
	tools := NewAgentTools(e.api, i18nWords{})
	person := agentloop.Person{ID: 1, Name: "ana", Role: agentapi.RoleObserver, Language: "en"}
	offered := tools.List(person)
	if len(offered) < 8 {
		t.Fatalf("%d tools offered", len(offered))
	}
	for _, tool := range offered {
		switch tool.Name {
		case "acknowledge_incident", "create_knowledge_draft", "start_maintenance", "end_maintenance":
			t.Errorf("%s writes and is offered", tool.Name)
		}
	}
	ctx := context.Background()
	for _, name := range []string{"acknowledge_incident", "start_maintenance", "nope"} {
		if _, _, _, err := tools.Run(ctx, person, name, json.RawMessage(`{"id":1,"object":"host:web1","minutes":5}`)); err == nil {
			t.Errorf("%s ran", name)
		}
	}
	inc := e.openIncident()
	result, summary, refs, err := tools.Run(ctx, person, "list_incidents", json.RawMessage(`{"state":"open"}`))
	if err != nil || !strings.Contains(result, "web1") || summary != "agent_summary_one" || len(refs) == 0 || refs[0].Ref != fmt.Sprintf("incident:%d", inc) {
		t.Errorf("list_incidents: %s %s %v %v", result, summary, refs, err)
	}
	if _, _, _, err := tools.Run(ctx, person, "get_incident", json.RawMessage(`{"id":424242}`)); err == nil {
		t.Error("an incident that does not exist was read")
	}
}

type i18nWords struct{}

func (i i18nWords) Message(_, code string, _ map[string]any) string { return code }
