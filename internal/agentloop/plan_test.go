// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/chat"
)

// fakePlans says where the plans stand, as a test sets them.
type fakePlans struct {
	mu     sync.Mutex
	states map[int64]agentapi.PlanState
}

func (f *fakePlans) Plan(_ context.Context, _ Person, id int64) (agentapi.PlanState, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.states[id]
	if !ok {
		return agentapi.PlanState{}, "", errors.New("no plan")
	}
	return s, "plan " + s.State + ": 3 done, 1 failed: web2 (refused 403 forbidden)", nil
}

func (f *fakePlans) set(id int64, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.states == nil {
		f.states = map[int64]agentapi.PlanState{}
	}
	f.states[id] = agentapi.PlanState{ID: id, Action: "PATCH /hosts/{name}", State: state, Counts: map[string]int{"done": 3, "failed": 1}}
}

func doAction(args string) agentapi.Out {
	return agentapi.Out{Consult: &agentapi.Consult{Tool: ToolDoAction, Args: json.RawMessage(args)}}
}

// A plan ends the step on its card and the conversation waits idle; when the plan ends, the next
// step runs and its history says how it went (spec 114).
func TestAPlanEndsTheStepAndItsEndRunsTheNext(t *testing.T) {
	f := newFixture(t, func(n int, in agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return doAction(`{"action":"PATCH /hosts/{name}","items":[{"name":"web1"}],"args":{"labels":{"env":"prod"}}}`), nil
		}
		return say("3 labelled, web2 was refused"), nil
	})
	f.tools.list = append(f.tools.list, agentapi.Tool{Name: ToolDoAction, What: "do"})
	f.tools.do = func(conv int64, _ json.RawMessage) (string, int64, error) {
		return "plan 7 waits for the person", 7, nil
	}
	plans := &fakePlans{}
	plans.set(7, "waiting")
	f.svc.Plans = plans
	c := f.start(person(ana), "put env=prod on the web hosts")
	es := f.entries(person(ana), c.ID) // idle behind the waiting plan
	if got := roles(es); got != "person,tool" {
		t.Fatalf("entries %s", got)
	}
	var tool toolBody
	_ = json.Unmarshal(es[1].Body, &tool)
	if tool.Plan != 7 || !tool.OK || tool.Result != "" || !strings.Contains(tool.What, "host") {
		t.Errorf("the plan's entry %+v", tool)
	}
	if n := len(f.brain.seen()); n != 1 {
		t.Errorf("the brain was called %d times before the plan ended", n)
	}

	plans.set(7, "done")
	f.svc.Resume(context.Background(), person(ana), c.ID)
	f.svc.Wait()
	es = f.entries(person(ana), c.ID)
	if got := roles(es); got != "person,tool,agent" {
		t.Fatalf("entries after the plan %s", got)
	}
	ins := f.brain.seen()
	h := ins[len(ins)-1].History
	lastTool := h[len(h)-1]
	if lastTool.Plan == nil || lastTool.Plan.State != "done" || lastTool.Plan.Counts["failed"] != 1 || !strings.Contains(lastTool.Result, "web2") {
		t.Errorf("the history after the plan: %+v", lastTool)
	}
	if len(ins) != 2 { // the end of a plan counts as looking: the answer is not sent back
		t.Errorf("%d turns", len(ins))
	}
}

// Plans that need no approval end in a step that could ask for another: between two messages of the
// person there are at most maxPlans, and the plugin is told to stop and say so.
func TestPlansBetweenTwoMessagesAreBounded(t *testing.T) {
	f := newFixture(t, func(n int, in agentapi.In) (agentapi.Out, error) {
		if h := in.History; strings.Contains(h[len(h)-1].Result, "plans were made since") {
			return say("I stop here"), nil
		}
		return doAction(`{"action":"POST /me/charts"}`), nil
	})
	f.tools.list = append(f.tools.list, agentapi.Tool{Name: ToolDoAction, What: "do"})
	plans := &fakePlans{}
	f.svc.Plans = plans
	made := int64(0)
	f.tools.do = func(conv int64, _ json.RawMessage) (string, int64, error) {
		made++
		plans.set(made, "done")
		return "made", made, nil
	}
	c := f.start(person(ana), "save it")
	for range 3 * maxPlans { // each plan ends at once
		f.svc.Resume(context.Background(), person(ana), c.ID)
		f.svc.Wait()
		es := f.entries(person(ana), c.ID)
		if es[len(es)-1].Role == "agent" {
			break
		}
	}
	if es := f.entries(person(ana), c.ID); made != maxPlans || es[len(es)-1].Role != "agent" {
		t.Fatalf("%d plans, entries %s", made, roles(es))
	}
	if err := f.svc.Say(context.Background(), person(ana), c.ID, "go on"); err != nil { // the person spoke: again from zero
		t.Fatal(err)
	}
	f.svc.Wait()
	if made != maxPlans+1 {
		t.Errorf("%d plans after the person wrote again", made)
	}
}

// A plan that ends while a step runs gets its step after that one; a plan Epiak refused is told to
// the plugin, which goes on.
func TestAPlanEndingDuringAStepWaitsForIt(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	f := newFixture(t, func(n int, in agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return doAction(`{"action":"nope"}`), nil
		}
		if n == 2 {
			entered <- struct{}{}
			<-release
		}
		return say("ok"), nil
	})
	f.tools.list = append(f.tools.list, agentapi.Tool{Name: ToolDoAction, What: "do"})
	c, err := f.svc.Start(context.Background(), person(ana), "do it", chat.Subject{})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	f.svc.Resume(context.Background(), person(ana), c.ID) // the conversation is working
	close(release)
	f.svc.Wait()
	es := f.entries(person(ana), c.ID)
	if got := roles(es); got != "person,tool,agent,agent" {
		t.Fatalf("entries %s", got)
	}
	var tool toolBody
	_ = json.Unmarshal(es[1].Body, &tool)
	if tool.OK || tool.Summary != "agent_change_refused" || tool.Plan != 0 {
		t.Errorf("the refusal %+v", tool)
	}
	h := f.brain.seen()[1].History
	if !strings.Contains(h[len(h)-1].Result, "there is no such action") {
		t.Errorf("the plugin was not told why: %+v", h[len(h)-1])
	}
}

// An answer with nothing looked up since the person spoke is sent back once, with what to do; the
// same answer again is taken (a greeting).
func TestAnAnswerWithoutLookingIsSentBackOnce(t *testing.T) {
	f := newFixture(t, func(int, agentapi.In) (agentapi.Out, error) { return say("Hi! Ask me anything."), nil })
	c := f.start(person(ana), "hi")
	if got := roles(f.entries(person(ana), c.ID)); got != "person,agent" {
		t.Fatalf("entries %s", got)
	}
	ins := f.brain.seen()
	if len(ins) != 2 {
		t.Fatalf("%d turns, want the answer sent back once", len(ins))
	}
	h := ins[1].History
	if last := h[len(h)-1]; last.Role != agentapi.TurnEpiak || last.Text != LookFirst {
		t.Errorf("the second turn's history ends with %+v", last)
	}
	if strings.Contains(string(f.entries(person(ana), c.ID)[1].Body), "sent your answer back") {
		t.Error("what Epiak said to the plugin is kept in the conversation")
	}
}

// The plugin of today knows none of spec 114's fields: it still holds a conversation.
func TestThePluginOfTodayStillHoldsAConversation(t *testing.T) {
	type oldTurn struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}
	type oldIn struct { // the contract as it was, read the way a plugin reads it
		V       int       `json:"v"`
		Place   string    `json:"place"`
		Lang    string    `json:"lang"`
		History []oldTurn `json:"history"`
	}
	var seen []oldIn
	f := newFixture(t, func(n int, in agentapi.In) (agentapi.Out, error) {
		raw, err := in.Marshal()
		if err != nil {
			return agentapi.Out{}, err
		}
		var old oldIn
		if err := json.Unmarshal(raw, &old); err != nil {
			return agentapi.Out{}, err
		}
		seen = append(seen, old)
		if n == 1 {
			return consult("list_incidents"), nil
		}
		return say("one incident is open"), nil
	})
	c := f.start(person(ana), "what is open?")
	if got := roles(f.entries(person(ana), c.ID)); got != "person,tool,agent" {
		t.Fatalf("entries %s", got)
	}
	if len(seen) != 2 || seen[0].V != agentapi.Version || seen[0].History[0].Text != "what is open?" {
		t.Errorf("the old plugin read %+v", seen)
	}
}

// The person's page and the map of the screens their role sees reach the plugin.
func TestThePageAndTheScreensReachThePlugin(t *testing.T) {
	f := newFixture(t, func(n int, in agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return consult("get_host"), nil
		}
		return say("ok"), nil
	})
	c, err := f.svc.StartAt(context.Background(), person(bruno), "put this host in maintenance", "/hosts/web1", chat.Subject{})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	f.entries(person(bruno), c.ID)
	in := f.brain.seen()[0]
	if in.Page != "/hosts/web1" || len(in.Screens) == 0 {
		t.Fatalf("page %q, %d screens", in.Page, len(in.Screens))
	}
	for _, s := range in.Screens {
		if strings.HasPrefix(s.Path, "/settings/users") {
			t.Errorf("an observer is shown %s", s.Path)
		}
	}
	admin := screensFor(person(carla), agentapi.LangPTBR)
	if len(admin) <= len(in.Screens) || admin[0].Name != "Visão geral" {
		t.Errorf("an administrator's map in Portuguese: %d screens, first %+v", len(admin), admin[0])
	}
}

// Before the plugin is asked anything, Epiak looks the person's words up among its actions and puts
// what it finds in the history; nothing of it is kept, and it is not the agent having looked.
func TestEpiakLooksAheadForTheAgent(t *testing.T) {
	f := newFixture(t, func(int, agentapi.In) (agentapi.Out, error) { return say("Hi."), nil })
	f.tools.list = append(f.tools.list, agentapi.Tool{Name: ToolFindAction, What: "find"})
	f.tools.result = `{"actions":[{"action":"PATCH /hosts/{name}"}],"screens":[]}`
	zone := time.FixedZone("-03", -3*3600)
	f.svc.Zone = func() *time.Location { return zone }
	c := f.start(person(ana), "label the web hosts")
	if got := roles(f.entries(person(ana), c.ID)); got != "person,agent" {
		t.Errorf("entries %s: what Epiak looked up is not the conversation's", got)
	}
	ins := f.brain.seen()
	h := ins[0].History
	last := h[len(h)-1]
	if last.Name != ToolFindAction || !strings.Contains(string(last.Args), "label the web hosts") || !strings.Contains(last.Result, "PATCH /hosts/{name}") {
		t.Errorf("the first turn's history ends in %+v", last)
	}
	if len(ins) != 2 || ins[1].History[len(ins[1].History)-1].Text != LookFirst { // the answer is still sent back
		t.Errorf("%d turns", len(ins))
	}
	if now, err := time.Parse(time.RFC3339, ins[0].Now); err != nil || now.Format("-07:00") != "-03:00" || time.Since(now) > time.Minute {
		t.Errorf("the time told: %q", ins[0].Now)
	}

	// Nothing found: nothing said.
	f.tools.result = `{"actions":[],"screens":[]}`
	if err := f.svc.Say(context.Background(), person(ana), c.ID, "thanks"); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	in := f.brain.seen()[2]
	if h := in.History; h[len(h)-1].Role != agentapi.TurnPerson {
		t.Errorf("the history ends in %+v", h[len(h)-1])
	}
}

// An answer that says what it will do, or asks in words for the yes the card asks for, is sent back
// once: nothing was asked of Epiak, so nothing would happen.
func TestAnEmptyPromiseIsSentBack(t *testing.T) {
	for _, c := range []struct {
		say  agentapi.Say
		back bool
	}{
		{agentapi.Say{Text: "Vou criar a janela de manutenção."}, true},
		{agentapi.Say{Text: "Sure.", Conclusion: "I'll change it to 30 s."}, true},
		{agentapi.Say{Text: "60 s hoje.", Asks: &agentapi.Asks{Question: "Mudar para 30 s?", Choices: []string{"Sim, alterar", "Não"}}}, true},
		{agentapi.Say{Text: "Qual?", Asks: &agentapi.Asks{Question: "Qual host?", Choices: []string{"web1", "web2"}}}, false},
		{agentapi.Say{Text: "web1 está no ar desde ontem; o disco vou-e-volta."}, true}, // a wrong guess costs one question
		{agentapi.Say{Text: "web1 is up and its disk is at 40%."}, false},
	} {
		f := newFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
			if n == 1 {
				return consult("get_host"), nil
			}
			return agentapi.Out{Say: &c.say}, nil
		})
		conv := f.start(person(ana), "x")
		if got := roles(f.entries(person(ana), conv.ID)); got != "person,tool,agent" {
			t.Fatalf("%+v: entries %s", c.say, got)
		}
		ins := f.brain.seen()
		h := ins[len(ins)-1].History
		if back := h[len(h)-1].Text == DoItNow; back != c.back || back && len(ins) != 3 {
			t.Errorf("%+v: sent back %v in %d turns, want %v", c.say, back, len(ins), c.back)
		}
	}
}

// A step that used up its consultations is asked for an answer with what it has, once.
func TestAStepThatLookedTooMuchStillAnswers(t *testing.T) {
	stubborn := false
	f := newFixture(t, func(_ int, in agentapi.In) (agentapi.Out, error) {
		if h := in.History; !stubborn && h[len(h)-1].Text == AnswerNow {
			return say("I found the check, not the date."), nil
		}
		return consult("get_host"), nil
	})
	c := f.start(person(ana), "when does it expire?")
	if es := f.entries(person(ana), c.ID); es[len(es)-1].Role != "agent" || len(es) != MaxConsults+2 {
		t.Fatalf("entries %s", roles(es))
	}
	stubborn = true
	c = f.start(person(ana), "again")
	if es := f.entries(person(ana), c.ID); es[len(es)-1].Role != "note" {
		t.Fatalf("entries %s", roles(es))
	}
}
