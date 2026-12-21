// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/chat"
	"github.com/rbferreira/epiak/internal/investigate"
)

// Codes of the notes that end a step without an answer.
const (
	NoteBoundSteps       = "bound_steps"
	NoteBoundTime        = "bound_time"
	NotePluginUnreadable = "plugin_unreadable"
	NoteModelFailed      = "model_failed"
	NoteCapReached       = "cap_reached"
	NoteFeatureOff       = "feature_off"
	NoteEnded            = "ended"
)

// stepper is one step: from a person's message (or a decision) to the agent's answer.
type stepper struct {
	s        *Service
	p        Person
	id       int64
	brain    Brain
	conv     chat.Conversation
	refs     map[string]string // every reference a tool of this conversation gave, with where it opens
	history  []agentapi.Turn
	incident string // the incident's context document
	page     string // the page the person last wrote from

	turns, consults, commands, asks int
	plans                           int // made since the person last spoke, in this step and before it
	tokIn, tokOut                   int
	gone                            bool // the conversation was deleted while the step ran
	sentBack                        bool // an answer given without looking was sent back once
	promised                        bool // and one that only said what it would do, once
	last                            bool // it was told to answer with what it has, once
	found                           int  // where in the history Epiak put what it found by itself, or -1
}

// LookFirst is what Epiak says to an answer given with nothing looked up since the person spoke
// (spec 114, FR-008): it is sent back once.
const LookFirst = "Epiak sent your answer back: nothing was looked up since the person spoke. Look first: find_action, search_guide or a reading. If this is a greeting or a question to the person, repeat it."

// DoItNow is what Epiak says to an answer that announces a change, or asks in words whether to make
// it, and asked for none: it is sent back once.
const DoItNow = "Epiak sent your answer back: it says what you will do, or asks whether to do it, and nothing was asked of Epiak, so nothing will happen. If the person asked for this, consult do_action now: the card it shows is where they say yes or no. If it was only advice, repeat it."

// willDo finds an answer that announces instead of doing, in the two languages Epiak speaks. A wrong
// guess costs one more question to the model.
var willDo = regexp.MustCompile(`(?i)\b(vou|irei|vamos|posso|quer que eu|i'll|i will|i am going to|i'm going to|let me|shall i|should i|do you want me to|would you like me to)\b`)

// announces says whether an answer speaks of something to do while no plan was made since the person
// spoke.
func (st *stepper) announces(say *agentapi.Say) bool {
	if st.plans > 0 {
		return false
	}
	text := say.Text + "\n" + say.Conclusion
	if say.Asks != nil {
		text += "\n" + say.Asks.Question
		for _, c := range say.Asks.Choices {
			if yes.MatchString(c) {
				return true
			}
		}
	}
	return willDo.MatchString(text)
}

// yes is a choice that only confirms.
var yes = regexp.MustCompile(`(?i)^(sim|yes|ok|pode|confirm\w*)\b`)

// AnswerNow is what Epiak says when a step has used up what it may look at: the person gets what was
// found so far, not only a note that the agent stopped.
const AnswerNow = "Epiak: you have used up the consultations of this step. Answer the person now with \"say\", from what you have: what you found, and what you could not find. Anything else ends the step without an answer."

// lastWord asks for that answer, once: false when it was already asked for.
func (st *stepper) lastWord() bool {
	if st.last {
		return false
	}
	st.last, st.sentBack, st.promised = true, true, true
	st.history = append(st.history, agentapi.Turn{Role: agentapi.TurnEpiak, Text: AnswerNow})
	return true
}

// lookAhead puts in the history what find_action finds for the person's own words, before the plugin
// is asked anything: it knows from the start that the action is there, and is spared the question. It
// is the plugin's tool and is offered or it is not. What was found this way is not kept in the
// conversation, and does not count as the agent having looked.
func (st *stepper) lookAhead(ctx context.Context) {
	n := len(st.history)
	if n == 0 || st.history[n-1].Role != agentapi.TurnPerson || !slices.ContainsFunc(st.s.Tools.List(st.p), func(t agentapi.Tool) bool { return t.Name == ToolFindAction }) {
		return
	}
	args, _ := json.Marshal(map[string]string{"words": st.history[n-1].Text})
	result, _, _, err := st.s.Tools.Run(ctx, st.p, ToolFindAction, args)
	var got struct {
		Actions []json.RawMessage `json:"actions"`
	}
	if err != nil || json.Unmarshal([]byte(result), &got) != nil || len(got.Actions) == 0 {
		return
	}
	result, _ = agentapi.Cut("Epiak looked this up by itself from the person's words; it may not be what they want.\n"+result, maxResult)
	st.found = n
	st.history = append(st.history, agentapi.Turn{Role: agentapi.TurnTool, Name: ToolFindAction, Args: args, Result: result})
}

// step runs one step to its end: an answer, a proposal that waits, or a note saying why not.
func (s *Service) step(ctx context.Context, p Person, id int64) {
	d := s.Timeout
	if d <= 0 {
		d = StepTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	st := &stepper{s: s, p: p, id: id, refs: map[string]string{}, found: -1}
	if code := st.run(ctx); code != "" {
		st.note(context.WithoutCancel(ctx), code)
	}
}

// lang is the person's language, one of the two the catalogs have.
func (st *stepper) lang() string {
	if st.p.Language == agentapi.LangPTBR {
		return agentapi.LangPTBR
	}
	return agentapi.LangEN
}

func (st *stepper) say(code string, params map[string]any) string {
	return st.s.Words.Message(st.lang(), code, params)
}

// run is the loop. It returns the code of the note that ends the step, or "" when the step ended
// with an answer or a proposal.
func (st *stepper) run(ctx context.Context) string {
	brain, ok := st.s.Agent(ctx)
	if !ok {
		return NoteFeatureOff
	}
	st.brain = brain
	conv, entries, err := st.s.Store.Get(ctx, st.p.ID, st.id)
	if err != nil {
		if ctx.Err() != nil && !errors.Is(err, chat.ErrNotFound) {
			return NoteBoundTime // the step's time ran out before it began: the person is told, not left waiting
		}
		st.s.logf("a conversation could not be read for its step", "conversation", st.id, "err", err)
		return ""
	}
	st.conv = conv
	st.load(ctx, entries)
	if conv.Subject.Incident != 0 && st.s.Context != nil {
		if doc, err := st.s.Context(ctx, conv.Subject.Incident); err == nil {
			st.incident = doc
		} else {
			st.s.logf("the incident's context could not be built", "incident", conv.Subject.Incident, "err", err)
		}
	}
	st.notes(ctx)
	st.open(ctx)
	st.lookAhead(ctx)
	var model *agentapi.ModelReply
	for {
		if st.gone {
			return ""
		}
		if ctx.Err() != nil {
			return NoteBoundTime
		}
		if st.turns >= MaxTurns && !st.lastWord() {
			return NoteBoundSteps
		}
		allowed := st.allowed(ctx)
		st.s.setDoing(st.id, Doing{Kind: "model"})
		out, err := st.brain.Turn(ctx, st.in(allowed, model))
		if err == nil {
			out, err = reparse(out)
		}
		if err != nil {
			if ctx.Err() != nil {
				return NoteBoundTime
			}
			st.s.logf("the agent plugin's answer was not usable", "conversation", st.id, "err", err)
			return NotePluginUnreadable
		}
		model = nil
		if out.AskModel != nil {
			// A question to the model is not one of the step's actions: it is how the plugin decides
			// the next one, at most MaxModelAsks times before it acts.
			reply, code := st.askModel(ctx, out.AskModel)
			if code != "" {
				return code
			}
			model = reply
			continue
		}
		st.turns++
		st.asks = 0
		switch {
		case out.Consult != nil:
			if st.consults >= MaxConsults {
				if st.lastWord() {
					continue
				}
				return NoteBoundSteps
			}
			st.consults++
			if waiting := st.consult(ctx, allowed, out.Consult); waiting {
				return ""
			}
		case out.Run != nil:
			if st.commands >= MaxCommands {
				if st.lastWord() {
					continue
				}
				return NoteBoundSteps
			}
			st.commands++
			st.run1(ctx, allowed, out.Run)
		case out.Propose != nil:
			if waiting := st.propose(ctx, allowed, out.Propose); waiting {
				return ""
			}
		case out.Say != nil:
			if !st.sentBack && !st.looked() {
				st.sentBack = true
				st.history = append(st.history, agentapi.Turn{Role: agentapi.TurnEpiak, Text: LookFirst})
				continue
			}
			if !st.promised && st.announces(out.Say) {
				st.promised = true
				st.history = append(st.history, agentapi.Turn{Role: agentapi.TurnEpiak, Text: DoItNow})
				continue
			}
			st.answer(ctx, out.Say)
			return ""
		case out.End != nil:
			st.s.logf("the agent ended a step", "conversation", st.id)
			return NoteEnded
		case out.Study != nil: // a night's answer has no place in a conversation
			return NotePluginUnreadable
		}
	}
}

// looked says whether anything was consulted, run or proposed since the person last spoke: a plan
// that ended counts, as it is a tool's turn.
func (st *stepper) looked() bool {
	for i := len(st.history) - 1; i >= 0; i-- {
		if i == st.found {
			continue
		}
		switch st.history[i].Role {
		case agentapi.TurnPerson:
			return false
		case agentapi.TurnTool, agentapi.TurnCommand, agentapi.TurnProposal:
			return true
		}
	}
	return true // the person's words were cut from the history: nothing to hold the answer to
}

func reparse(out agentapi.Out) (agentapi.Out, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return agentapi.Out{}, err
	}
	return agentapi.ParseOut(raw)
}

// allowed is what this person may use now, computed from the person's role and the accesses and
// from nothing the conversation holds (FR-007).
func (st *stepper) allowed(ctx context.Context) agentapi.Allowed {
	a := agentapi.Allowed{Tools: st.s.Tools.List(st.p), Hosts: []agentapi.Host{}, StepsLeft: max(1, MaxTurns-st.turns)}
	if a.Tools == nil {
		a.Tools = []agentapi.Tool{}
	}
	if st.p.MayRun() {
		if hosts := st.s.Hosts.Allowed(ctx, st.p); hosts != nil {
			a.Hosts = hosts
		}
	}
	return a
}

func (st *stepper) in(allowed agentapi.Allowed, model *agentapi.ModelReply) agentapi.In {
	in := agentapi.In{V: agentapi.Version, Place: agentapi.PlaceChat, Lang: st.lang(),
		Person:  agentapi.Person{Name: st.p.Name, Role: st.p.Role},
		Allowed: allowed,
		Subject: agentapi.Subject{Incident: st.conv.Subject.Incident, Host: st.conv.Subject.Host},
		Context: st.incident, History: slices.Clone(st.history), Model: model,
		Screens: screensFor(st.p, st.lang()), Page: st.page, Now: st.s.zoned().Format(time.RFC3339)}
	return in
}

// zoned is the time now in the installation's zone.
func (s *Service) zoned() time.Time {
	if s.Zone != nil {
		if z := s.Zone(); z != nil {
			return s.now().In(z)
		}
	}
	return s.now().UTC()
}

// screensFor is the map of the interface this person sees, in their language (spec 114).
func screensFor(p Person, lang string) []agentapi.Screen {
	role := "viewer"
	switch p.Role {
	case agentapi.RoleAdmin:
		role = "admin"
	case agentapi.RoleOperator:
		role = "operator"
	}
	var out []agentapi.Screen
	for _, s := range actions.Screens() {
		if !s.Sees(role) {
			continue
		}
		sc := agentapi.Screen{Path: s.Path, Name: s.EN, What: s.AboutEN, Also: s.Also}
		if lang == agentapi.LangPTBR {
			sc.Name, sc.What = s.PT, s.AboutPT
		}
		out = append(out, sc)
	}
	return out
}

// flush hands over the tokens spent since the last entry, to be written with the next one.
func (st *stepper) flush() (int, int) {
	in, out := st.tokIn, st.tokOut
	st.tokIn, st.tokOut = 0, 0
	return in, out
}

func (st *stepper) append(ctx context.Context, role string, body any) {
	in, out := st.flush()
	if _, err := st.s.Store.Append(ctx, st.p.ID, st.id, role, body, in, out); err != nil {
		if errors.Is(err, chat.ErrNotFound) {
			st.gone = true // deleted while the step ran: nothing more is consulted or run for it
			return
		}
		st.s.logf("an entry of a conversation could not be kept", "conversation", st.id, "role", role, "err", err)
	}
}

func (st *stepper) note(ctx context.Context, code string) {
	st.append(ctx, "note", noteBody{Code: code, Text: st.say("agent_note_"+code, nil)})
}

// askModel calls the administrator's model for the plugin: at most MaxModelAsks times in a row, the
// second being the retry of an answer the plugin could not use. An action in between starts the
// count again.
func (st *stepper) askModel(ctx context.Context, a *agentapi.AskModel) (*agentapi.ModelReply, string) {
	if st.asks >= MaxModelAsks {
		return nil, NotePluginUnreadable
	}
	st.asks++
	text, tin, tout, err := st.s.Models.Ask(WithTrigger(ctx, st.p.Name), ai.Agent, a.System, a.User, a.Schema, st.conv.Subject.Incident)
	st.tokIn += tin
	st.tokOut += tout
	switch {
	case err == nil:
		return &agentapi.ModelReply{Text: text, Attempt: st.asks}, ""
	case ctx.Err() != nil:
		return nil, NoteBoundTime
	case errors.Is(err, ErrCapReached):
		return nil, NoteCapReached
	case errors.Is(err, ErrFeatureOff):
		return nil, NoteFeatureOff
	}
	st.s.logf("the model could not be asked for the agent", "conversation", st.id, "err", err)
	return nil, NoteModelFailed
}

// consult runs one read tool as the person, if the tool is among those allowed now. A tool that
// changes Epiak is not run: it is shown to the person, and the step ends (true) waiting for them.
func (st *stepper) consult(ctx context.Context, allowed agentapi.Allowed, c *agentapi.Consult) bool {
	what := st.s.what(st.p.Language, c.Tool, c.Args, nil)
	body := toolBody{Name: c.Tool, What: what, Args: c.Args}
	turn := agentapi.Turn{Role: agentapi.TurnTool, Name: c.Tool, Args: c.Args}
	i := slices.IndexFunc(allowed.Tools, func(t agentapi.Tool) bool { return t.Name == c.Tool })
	if i < 0 {
		body.Summary = st.say("agent_tool_not_allowed", nil)
		turn.Result = "refused: this tool is not among those allowed to this person here."
		st.keep(ctx, body, turn)
		return false
	}
	if allowed.Tools[i].Changes {
		return st.ask(ctx, body, turn)
	}
	if c.Tool == ToolDoAction {
		return st.doAction(ctx, body, turn)
	}
	st.s.setDoing(st.id, Doing{Kind: "consult", What: what})
	result, summary, refs, err := st.s.Tools.Run(ctx, st.p, c.Tool, c.Args)
	if err != nil {
		body.Summary = st.say("agent_tool_failed", nil)
		turn.Result, _ = agentapi.Cut("error: "+err.Error(), maxResult)
		st.keep(ctx, body, turn)
		return false
	}
	body.OK, body.Summary = true, summary
	body.Refs = refs
	for _, r := range refs {
		st.refs[r.Ref] = r.To
		turn.Refs = append(turn.Refs, r.Ref)
	}
	turn.Result, _ = agentapi.Cut(result, maxResult)
	body.Result, _ = agentapi.Cut(result, maxStored)
	st.keep(ctx, body, turn)
	return false
}

// doAction asks Epiak to do something (spec 114). A reading is answered at once and the step goes
// on; anything else is a plan, kept and shown on a card, or run at once when it needs nobody's
// approval, and the step ends on it (true): when the plan ends, the next step says how it went. A
// refusal is told to the plugin, in its words, and the step goes on.
func (st *stepper) doAction(ctx context.Context, body toolBody, turn agentapi.Turn) bool {
	var asked struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(body.Args, &asked) == nil {
		if s := actions.Sentence(asked.Action, st.lang()); s != "" {
			body.What = s
		}
	}
	st.s.setDoing(st.id, Doing{Kind: "consult", What: body.What})
	if st.plans >= maxPlans {
		body.Summary = st.say("agent_change_refused", nil)
		turn.Result = fmt.Sprintf("refused, so nothing was done: %d plans were made since the person last wrote. Say where things stand and let them answer.", st.plans)
		st.keep(ctx, body, turn)
		return false
	}
	result, summary, refs, plan, err := st.s.Tools.Do(ctx, st.p, st.id, body.Args)
	if err != nil {
		body.Summary = st.say("agent_change_refused", nil)
		turn.Result, _ = agentapi.Cut("refused, so nothing was done: "+err.Error(), maxResult)
		body.Result = turn.Result // the next step knows why too
		st.keep(ctx, body, turn)
		return false
	}
	body.OK, body.Summary, body.Refs = true, summary, refs
	for _, r := range refs {
		st.refs[r.Ref] = r.To
		turn.Refs = append(turn.Refs, r.Ref)
	}
	if plan == 0 {
		turn.Result, _ = agentapi.Cut(result, maxResult)
		body.Result, _ = agentapi.Cut(result, maxStored)
		st.keep(ctx, body, turn)
		return false
	}
	body.Plan = plan // where it stands is read from the plan itself, each time
	st.append(ctx, "tool", body)
	return true
}

// ask shows the person a change to Epiak the agent asked for, in Epiak's words, and ends the step
// (true): nothing changes until the person approves it (spec 113). A change Epiak cannot show (an
// argument that is wrong, a host that is not there) is refused and the plugin, told why, goes on.
func (st *stepper) ask(ctx context.Context, body toolBody, turn agentapi.Turn) bool {
	if !st.p.MayRun() { // never offered to an observer; refused again should a list ever say otherwise
		body.Summary = st.say("agent_tool_not_allowed", nil)
		turn.Result = "refused: this person is an observer and may not change Epiak."
		st.keep(ctx, body, turn)
		return false
	}
	sentence, err := st.s.Tools.Describe(ctx, st.p, body.Name, body.Args)
	if err != nil {
		body.Summary = st.say("agent_change_refused", nil)
		turn.Result, _ = agentapi.Cut("refused, so it was not shown to the person: "+err.Error(), maxResult)
		st.keep(ctx, body, turn)
		return false
	}
	body.What, body.Change = sentence, ChangeWaiting
	st.append(ctx, "tool", body)
	return true
}

// keep writes a tool's entry and adds its turn to what the plugin sees.
func (st *stepper) keep(ctx context.Context, body toolBody, turn agentapi.Turn) {
	st.append(ctx, "tool", body)
	st.history = append(st.history, turn)
}

// run1 runs one command the plugin asked for, or refuses it with a sentence the person reads and a
// reason the plugin reads. Only the Hosts interface reaches a host.
func (st *stepper) run1(ctx context.Context, allowed agentapi.Allowed, r *agentapi.Run) {
	body := commandBody{Host: r.Host, Command: r.Command, Reason: r.Reason}
	turn := agentapi.Turn{Role: agentapi.TurnCommand, Host: r.Host, Command: r.Command}
	refuse := func(sentence, forBrain string) {
		body.Refused, turn.Refused = sentence, forBrain
		st.keepCommand(ctx, body, turn)
	}
	switch {
	case !st.p.MayRun():
		refuse(st.say("agent_refused_observer", nil), "this person is an observer: no command runs for them.")
		return
	case !slices.ContainsFunc(allowed.Hosts, func(h agentapi.Host) bool { return h.Name == r.Host }):
		refuse(st.say("agent_refused_no_access", map[string]any{"host": r.Host}), "Epiak has no ready access to this host for this person: nothing can run there.")
		return
	}
	st.s.setDoing(st.id, Doing{Kind: "run", What: st.s.what(st.p.Language, "run", nil, map[string]any{"host": r.Host})})
	res, err := st.s.Hosts.Run(ctx, st.p, st.id, r.Host, r.Command, r.Reason)
	if err != nil {
		st.s.logf("a command could not be run for the agent", "conversation", st.id, "host", r.Host, "err", err)
		refuse(st.say("agent_refused_not_ready", map[string]any{"host": r.Host}), "Epiak could not reach the host: its access is not ready or the connection failed.")
		return
	}
	body.Class, body.Rule = res.Class, res.Rule
	if !res.Ran {
		refuse(st.refusal(res.Rule, res.Class), investigate.RefusalForModel(res.Rule))
		return
	}
	body.Ran, body.Exit, body.Cut = true, res.Exit, res.Cut
	body.Output, _ = agentapi.Cut(res.Output, maxStored)
	turn.Ran, turn.Exit = true, -1
	if res.Exit != nil {
		turn.Exit = *res.Exit
	}
	turn.Output, _ = agentapi.Cut(res.Output, maxOutput)
	st.keepCommand(ctx, body, turn)
}

func (st *stepper) keepCommand(ctx context.Context, body commandBody, turn agentapi.Turn) {
	st.append(ctx, "command", body)
	st.history = append(st.history, turn)
}

// refusal is the plain sentence for a command or a proposal Epiak's rules refused.
func (st *stepper) refusal(rule, class string) string {
	switch {
	case rule == "not_reading" || class == "safe_repair" || class == "needs_person":
		return st.say("agent_refused_not_reading", nil)
	case rule == "no_sudo":
		return st.say("agent_refused_no_sudo", nil)
	case rule == "unreadable":
		return st.say("agent_refused_unreadable", nil)
	}
	return st.say("agent_refused_never", nil)
}

// propose keeps a repair. A proposal that waits ends the step (true): the person decides. One that
// was refused is told to the plugin, which goes on (false).
func (st *stepper) propose(ctx context.Context, allowed agentapi.Allowed, pr *agentapi.Propose) bool {
	body := proposalBody{Host: pr.Host, Problem: pr.Problem, Expect: pr.Expect, Risk: pr.Risk, State: "refused"}
	for _, c := range pr.Commands {
		body.Commands = append(body.Commands, PCommand{Command: c.Command, What: c.What})
	}
	turn := agentapi.Turn{Role: agentapi.TurnProposal, State: agentapi.ProposalFailed}
	refused := func(sentence, forBrain string) bool {
		body.Refused, turn.Refused = sentence, forBrain
		st.append(ctx, "proposal", body)
		st.history = append(st.history, turn)
		return false
	}
	switch {
	case !st.p.MayRun():
		return refused(st.say("agent_refused_observer", nil), "this person is an observer: a repair cannot be proposed to them.")
	case !slices.ContainsFunc(allowed.Hosts, func(h agentapi.Host) bool { return h.Name == pr.Host }):
		return refused(st.say("agent_refused_no_access", map[string]any{"host": pr.Host}), "Epiak has no ready access to this host for this person.")
	}
	st.s.setDoing(st.id, Doing{Kind: "model"})
	made, err := st.s.Hosts.Propose(ctx, st.p, ProposeIn{ConversationID: st.id, Incident: st.conv.Subject.Incident, Host: pr.Host,
		Problem: pr.Problem, Commands: pr.Commands, Expect: pr.Expect, Risk: pr.Risk})
	if err != nil {
		st.s.logf("a proposal could not be kept", "conversation", st.id, "err", err)
		return refused(st.say("agent_refused_not_ready", map[string]any{"host": pr.Host}), "Epiak could not keep the proposal: the access is not ready.")
	}
	body.ProposalID, body.Commands, body.State = made.ID, made.Commands, "waiting"
	if made.State == "refused" {
		body.State = "refused"
		return refused(st.refusal(made.Refusal, ""), investigate.RefusalForModel(made.Refusal))
	}
	st.append(ctx, "proposal", body)
	return true
}

// answer writes the agent's answer. A fact whose reference no tool of this conversation gave is
// dropped and counted; the others get the place they open.
func (st *stepper) answer(ctx context.Context, say *agentapi.Say) {
	b := agentBody{Text: say.Text, Conclusion: say.Conclusion, CheckFirst: say.CheckFirst, Asks: say.Asks}
	for _, f := range say.Facts {
		to, ok := st.refs[f.Ref]
		if !ok {
			b.Dropped++
			continue
		}
		b.Facts = append(b.Facts, factBody{Ref: f.Ref, Text: f.Text, To: to})
	}
	st.append(ctx, "agent", b)
}

// what is a plain phrase for what a tool, a command or a repair is about, in the language: "the
// incidents of git1" in "Consulting the incidents of git1…". A tool without a phrase of its own gets
// its name.
func (s *Service) what(lang, tool string, args json.RawMessage, extra map[string]any) string {
	params := map[string]any{}
	var in map[string]any
	if len(args) > 0 && json.Unmarshal(args, &in) == nil {
		for k, v := range in {
			switch x := v.(type) {
			case string:
				params[k], _ = agentapi.Cut(strings.Join(strings.Fields(x), " "), 80)
			case float64, bool:
				params[k] = fmt.Sprint(x)
			}
		}
	}
	for k, v := range extra {
		params[k] = v
	}
	key := "agent_what_" + tool
	if text := s.Words.Message(lang, key, params); text != key {
		return text
	}
	return s.Words.Message(lang, "agent_what_generic", map[string]any{"tool": strings.ReplaceAll(tool, "_", " ")})
}
