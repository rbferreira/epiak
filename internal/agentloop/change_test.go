// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/chat"
)

// Spec 113: a change to Epiak the agent asks for waits for the person, and is made once, as the
// person who approves it.

const onDemandArgs = `{"host":"web1","on":true}`

func changeFixture(t *testing.T, fn func(n int, in agentapi.In) (agentapi.Out, error)) *fixture {
	t.Helper()
	f := newFixture(t, fn)
	f.tools.list = append(f.tools.list, agentapi.Tool{Name: "set_on_demand", What: "On demand", Changes: true})
	return f
}

func askOnDemand() agentapi.Out {
	return agentapi.Out{Consult: &agentapi.Consult{Tool: "set_on_demand", Args: json.RawMessage(onDemandArgs)}}
}

func toolOf(t *testing.T, e chat.Entry) toolBody {
	t.Helper()
	var b toolBody
	if e.Role != "tool" || json.Unmarshal(e.Body, &b) != nil {
		t.Fatalf("entry %d is a %s, want a tool: %s", e.Seq, e.Role, e.Body)
	}
	return b
}

// lastTurn is the last history turn the plugin was given.
func lastTurn(t *testing.T, f *fixture) agentapi.Turn {
	t.Helper()
	ins := f.brain.seen()
	h := ins[len(ins)-1].History
	if len(h) == 0 {
		t.Fatal("no history")
	}
	return h[len(h)-1]
}

func TestAChangeWaitsAndIsMadeOnceAsTheApprover(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("web1 is On demand now"), nil
	})
	c := f.start(person(carla), "mark web1 on demand")
	es := f.entries(person(carla), c.ID)
	if roles(es) != "person,tool" || len(f.brain.seen()) != 1 {
		t.Fatalf("entries %s, brain turns %d: a change ends the step", roles(es), len(f.brain.seen()))
	}
	b := toolOf(t, es[1])
	if b.Change != ChangeWaiting || b.What != "describe set_on_demand "+onDemandArgs || b.OK {
		t.Errorf("the waiting change: %+v", b)
	}
	if got := f.tools.actions(); len(got) != 0 {
		t.Fatalf("made before the person approved it: %v", got)
	}
	ctx := context.Background()
	v, err := f.svc.View(ctx, person(carla), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(v.Entries[1].Body); !strings.Contains(body, `"change":"waiting"`) || strings.Contains(body, "args") {
		t.Errorf("the screen reads %s", body)
	}
	// Someone else never decides it: an operator who does not own it finds nothing.
	if err := f.svc.Decide(ctx, person(ana), c.ID, 2, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("another person: %v", err)
	}
	if err := f.svc.Decide(ctx, person(carla), c.ID, 2, true); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	if got := f.tools.actions(); len(got) != 1 || got[0] != "set_on_demand by carla (admin)" {
		t.Fatalf("made %v", got)
	}
	es = f.entries(person(carla), c.ID)
	if roles(es) != "person,tool,agent" {
		t.Fatalf("entries %s", roles(es))
	}
	b = toolOf(t, es[1])
	if b.Change != ChangeDone || !b.OK || b.Summary != "agent_change_done" || len(b.Refs) != 1 {
		t.Errorf("the change after it was made: %+v", b)
	}
	turn := lastTurn(t, f)
	if turn.Role != agentapi.TurnTool || turn.Name != "set_on_demand" || !strings.Contains(turn.Result, "approved this change and Epiak made it") ||
		!strings.Contains(turn.Result, "stopped_normal") || len(turn.Refs) != 1 {
		t.Errorf("the plugin was told %+v", turn)
	}
	// A second decision changes nothing.
	if err := f.svc.Decide(ctx, person(carla), c.ID, 2, true); !errors.Is(err, ErrChangeNotWaiting) {
		t.Errorf("a second decision: %v", err)
	}
	f.svc.Wait()
	if got := f.tools.actions(); len(got) != 1 {
		t.Errorf("made twice: %v", got)
	}
	f.entries(person(carla), c.ID) // and the conversation is idle again
}

func TestADeclinedChangeIsNotMadeAndTheAgentIsTold(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("understood"), nil
	})
	c := f.start(person(carla), "mark web1 on demand")
	if err := f.svc.Decide(context.Background(), person(carla), c.ID, 2, false); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	if got := f.tools.actions(); len(got) != 0 {
		t.Errorf("a declined change was made: %v", got)
	}
	es := f.entries(person(carla), c.ID)
	if b := toolOf(t, es[1]); b.Change != ChangeDeclined || b.Summary != "agent_change_declined" {
		t.Errorf("declined: %+v", b)
	}
	if turn := lastTurn(t, f); !strings.Contains(turn.Result, "declined this change") {
		t.Errorf("the plugin was told %q", turn.Result)
	}
}

// An hour without an answer and the card can no longer be approved; the screen already says so.
func TestAChangeExpiresAfterAnHour(t *testing.T) {
	f := changeFixture(t, func(int, agentapi.In) (agentapi.Out, error) { return askOnDemand(), nil })
	c := f.start(person(carla), "mark web1 on demand")
	f.svc.Now = func() time.Time { return time.Now().Add(ChangeExpiry + time.Minute) }
	ctx := context.Background()
	v, err := f.svc.View(ctx, person(carla), c.ID)
	if err != nil || !strings.Contains(string(v.Entries[1].Body), `"change":"expired"`) {
		t.Errorf("the screen reads %s (%v)", v.Entries[1].Body, err)
	}
	if err := f.svc.Decide(ctx, person(carla), c.ID, 2, true); !errors.Is(err, ErrChangeExpired) {
		t.Errorf("approving an expired change: %v", err)
	}
	f.svc.Wait()
	if got := f.tools.actions(); len(got) != 0 {
		t.Errorf("an expired change was made: %v", got)
	}
	es := f.entries(person(carla), c.ID) // idle, not left working
	if b := toolOf(t, es[1]); b.Change != ChangeExpired {
		t.Errorf("expired: %+v", b)
	}
	if err := f.svc.Decide(ctx, person(carla), c.ID, 2, true); !errors.Is(err, ErrChangeNotWaiting) {
		t.Errorf("approving it again: %v", err)
	}
}

// A change Epiak cannot show is refused at once, and the plugin, told why, goes on in the same step.
func TestAChangeEpiakCannotShowIsRefusedAndTheAgentGoesOn(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("web1 is not a host here"), nil
	})
	f.tools.describeErr = errors.New("there is no host with that name")
	c := f.start(person(carla), "mark web1 on demand")
	es := f.entries(person(carla), c.ID)
	if roles(es) != "person,tool,agent" {
		t.Fatalf("entries %s", roles(es))
	}
	if b := toolOf(t, es[1]); b.Change != "" || b.OK || b.Summary != "agent_change_refused" {
		t.Errorf("refused: %+v", b)
	}
	if turn := lastTurn(t, f); !strings.Contains(turn.Result, "there is no host with that name") {
		t.Errorf("the plugin was told %q", turn.Result)
	}
	if err := f.svc.Decide(context.Background(), person(carla), c.ID, 2, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("deciding a refused change: %v", err)
	}
	if got := f.tools.actions(); len(got) != 0 {
		t.Errorf("made: %v", got)
	}
}

// Approved but refused by the route (the role changed, the host went): the card says why, and the
// agent is told.
func TestAChangeThatFailsSaysWhy(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("it did not work"), nil
	})
	f.tools.actErr = errors.New("forbidden")
	c := f.start(person(carla), "mark web1 on demand")
	if err := f.svc.Decide(context.Background(), person(carla), c.ID, 2, true); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	es := f.entries(person(carla), c.ID)
	if b := toolOf(t, es[1]); b.Change != ChangeFailed || b.OK || b.Summary != `agent_change_failed{"reason":"forbidden"}` {
		t.Errorf("failed: %+v", b)
	}
	if turn := lastTurn(t, f); !strings.Contains(turn.Result, "could not make it") {
		t.Errorf("the plugin was told %q", turn.Result)
	}
}

// An observer is never shown a change to approve, even should a list offer one, and decides none.
func TestAnObserverIsShownNoChange(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("an observer cannot"), nil
	})
	c := f.start(person(bruno), "mark web1 on demand")
	es := f.entries(person(bruno), c.ID)
	if roles(es) != "person,tool,agent" {
		t.Fatalf("entries %s", roles(es))
	}
	if b := toolOf(t, es[1]); b.Change != "" || b.Summary != "agent_tool_not_allowed" {
		t.Errorf("an observer's change: %+v", b)
	}
	if err := f.svc.Decide(context.Background(), person(bruno), c.ID, 2, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("an observer: %v", err)
	}
	if got := f.tools.actions(); len(got) != 0 {
		t.Errorf("made: %v", got)
	}
}

// A restart between the decision and the outcome leaves the entry approved in an idle conversation:
// the screen says it cannot tell whether it was made, the plugin is told to have it checked, and it
// is never made again from that card.
func TestAChangeCutShortByARestartSaysSo(t *testing.T) {
	f := changeFixture(t, func(n int, _ agentapi.In) (agentapi.Out, error) {
		if n == 1 {
			return askOnDemand(), nil
		}
		return say("please check"), nil
	})
	c := f.start(person(carla), "mark web1 on demand")
	ctx := context.Background()
	b := toolOf(t, f.entries(person(carla), c.ID)[1])
	b.Change = ChangeApproved
	if err := f.store.Replace(ctx, carla, c.ID, 2, "tool", b); err != nil {
		t.Fatal(err)
	}
	v, err := f.svc.View(ctx, person(carla), c.ID)
	if body := string(v.Entries[1].Body); err != nil || !strings.Contains(body, `"change":"failed"`) || !strings.Contains(body, "agent_change_interrupted") {
		t.Errorf("the screen reads %s (%v)", body, err)
	}
	if err := f.svc.Decide(ctx, person(carla), c.ID, 2, true); !errors.Is(err, ErrChangeNotWaiting) {
		t.Errorf("approving it again: %v", err)
	}
	if err := f.svc.Say(ctx, person(carla), c.ID, "did it work?"); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	ins := f.brain.seen()
	h := ins[len(ins)-1].History
	if len(h) < 2 || !strings.Contains(h[1].Result, "stopped before it could tell") {
		t.Errorf("the plugin was told %+v", h)
	}
	if got := f.tools.actions(); len(got) != 0 {
		t.Errorf("made: %v", got)
	}
}
