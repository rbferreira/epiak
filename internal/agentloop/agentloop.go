// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentloop runs one step of a conversation with an agent plugin (spec 109, ADR-0022): the
// plugin thinks, Epiak acts. A step goes from a person's message to the agent's answer. Each turn the
// plugin asks for one thing (the model, a read tool, a command, a repair, or to speak) and this
// package decides whether it may have it.
//
// Two rules decide every doubt here. Nothing runs on a host except through the Hosts interface,
// which the server backs with internal/investigate and so with internal/hostcmd's classification;
// and nothing that came from a conversation, a tool's result or a command's output ever decides what
// is allowed: the tools and hosts the plugin may use are computed again, from the person's role and
// the accesses, at every turn.
package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/chat"
)

// Brain and Brains are the agent plugin that is on, if any (see agentapi).
type (
	Brain  = agentapi.Brain
	Brains = agentapi.Brains
)

// The bounds of a step (spec 109, "What Epiak does with each answer"), and the cuts of what is given
// back to the plugin: bytes of a tool's result, of a command's output, of the whole history and of
// a result kept in its entry.
const (
	MaxTurns       = 12
	MaxConsults    = 8
	MaxCommands    = 6
	MaxModelAsks   = 2
	StepTimeout    = 3 * time.Minute
	Retention      = 30 * 24 * time.Hour
	MaxMessage     = 4000
	maxResult      = 16 << 10
	maxOutput      = 8 << 10
	maxHistory     = 96 << 10
	maxHistoryItem = 100
	maxStored      = 8 << 10
	// maxPlans bounds the plans between two messages of the person: one that runs without approval
	// ends in a new step, which could ask for another, without end.
	maxPlans = 8
)

// Errors a caller maps to an answer.
var (
	ErrNoAgent     = errors.New("agentloop: no agent plugin is on")
	ErrEmptyText   = errors.New("agentloop: the message is empty")
	ErrTextTooLong = errors.New("agentloop: the message is too long")
	ErrForbidden   = errors.New("agentloop: only an operator or an administrator may do this")
	ErrBusy        = chat.ErrBusy
	ErrNotFound    = chat.ErrNotFound
	// ErrCapReached and ErrFeatureOff are what a Models implementation says when the model may not
	// be asked.
	ErrCapReached = errors.New("agentloop: the monthly token cap is reached")
	ErrFeatureOff = errors.New("agentloop: the agent feature is off")
	// ErrChangeNotWaiting and ErrChangeExpired answer a decision on a change that was already
	// decided, or that waited longer than ChangeExpiry.
	ErrChangeNotWaiting = errors.New("agentloop: the change is not waiting for a decision")
	ErrChangeExpired    = errors.New("agentloop: the change waited too long and expired")
)

// Person is who asks. Role is an agentapi role; Language is en or pt-BR.
type Person struct {
	ID       int64
	Name     string
	Role     string
	Language string
}

// MayRun says whether this person may have commands run and repairs approved.
func (p Person) MayRun() bool { return p.Role == agentapi.RoleOperator || p.Role == agentapi.RoleAdmin }

// Ref is a reference a tool's result gave, and where it opens in the interface ("" when it does not).
type Ref struct {
	Ref string `json:"ref"`
	To  string `json:"to,omitempty"`
}

// Conversations is the store of conversations (chat.Store).
type Conversations interface {
	Create(ctx context.Context, userID int64, title string, subject chat.Subject, agent string) (chat.Conversation, error)
	Get(ctx context.Context, userID, id int64) (chat.Conversation, []chat.Entry, error)
	Append(ctx context.Context, userID, id int64, role string, body any, tokensIn, tokensOut int) (chat.Entry, error)
	Replace(ctx context.Context, userID, id int64, seq int, role string, body any) error
	SetWorking(ctx context.Context, userID, id int64, working bool) error
	Delete(ctx context.Context, userID, id int64) error
	Prune(ctx context.Context, keep time.Duration) (int, error)
	ClearStale(ctx context.Context, olderThan time.Duration) (int, error)
}

// Models asks the administrator's model, recorded and counted (ADR-0016). It says ErrCapReached
// when the monthly cap is used up and ErrFeatureOff when the feature is off.
type Models interface {
	Ask(ctx context.Context, feature, system, user string, schema json.RawMessage, incidentID int64) (text string, tokensIn, tokensOut int, err error)
}

// Tools are the tools an agent may use, run as the person who asks: the read tools, and the
// changes to Epiak the person's role allows (spec 113), which run only once the person approves.
type Tools interface {
	// List is the tools this person may be offered. Those marked Changes are never run on the
	// agent's word.
	List(p Person) []agentapi.Tool
	// Run runs one read tool as the person, with that person's role. result is the tool's JSON,
	// summary one plain line in the person's language, refs what a fact may cite.
	Run(ctx context.Context, p Person, name string, args json.RawMessage) (result, summary string, refs []Ref, err error)
	// Describe checks a change the agent asked for and says it in the person's language, as the card
	// the person approves shows it. Its error says why not, in the plugin's English.
	Describe(ctx context.Context, p Person, name string, args json.RawMessage) (string, error)
	// Act makes a change the person approved, as that person, with the role they have now.
	Act(ctx context.Context, p Person, name string, args json.RawMessage) (result, summary string, refs []Ref, err error)
	// Do answers do_action in a conversation (spec 114): a reading at once (plan 0), or a plan,
	// which the step ends on. Its error is a refusal worded for the plugin.
	Do(ctx context.Context, p Person, conversationID int64, args json.RawMessage) (result, summary string, refs []Ref, plan int64, err error)
}

// The tools of spec 114 that ask Epiak to act. do_action is answered by Tools.Do, with the
// conversation; find_action, like a read tool, by Tools.Run.
const (
	ToolFindAction = "find_action"
	ToolDoAction   = "do_action"
)

// Plans reads where a plan of a conversation stands (spec 114), for the history: the state, and
// the same in the plugin's English with the first items that failed or were skipped.
type Plans interface {
	Plan(ctx context.Context, p Person, id int64) (state agentapi.PlanState, words string, err error)
}

// The states of a change the agent asked for (spec 113): it waits for the person, who approves or
// declines it; approved, it is done or it failed; unanswered for ChangeExpiry, it expired.
const (
	ChangeWaiting  = "waiting"
	ChangeApproved = "approved"
	ChangeDone     = "done"
	ChangeFailed   = "failed"
	ChangeDeclined = "declined"
	ChangeExpired  = "expired"
	ChangeExpiry   = time.Hour
)

// CommandResult is one reading command's end. Rule is set, and Ran false, when it was refused.
type CommandResult struct {
	Class  string
	Rule   string
	Ran    bool
	Exit   *int
	Output string
	Cut    int
}

// ProposeIn is a repair the plugin proposed.
type ProposeIn struct {
	ConversationID int64
	Incident       int64
	Host           string
	Problem        string
	Commands       []agentapi.ProposedCommand
	Expect, Risk   string
}

// PCommand is one command of a proposal with Epiak's classification.
type PCommand struct {
	Command string `json:"command"`
	What    string `json:"what,omitempty"`
	Class   string `json:"class"`
	Rule    string `json:"-"`
}

// OutcomeStep is what one command of an approved proposal did.
type OutcomeStep struct {
	Command string `json:"command"`
	Exit    int    `json:"exit"`
	Output  string `json:"output,omitempty" i18n:"external"`
}

// Proposal is a repair as it stands: states are those of the proposals table (waiting, running, ran,
// failed, declined, expired, refused).
type Proposal struct {
	ID        int64
	Host      string
	Problem   string
	Commands  []PCommand
	Expect    string
	Risk      string
	State     string
	Refusal   string
	Outcome   []OutcomeStep
	Recovered *bool
}

// Hosts is the one way to a host. Every command it runs has passed the classification of
// internal/hostcmd; this package never reaches a host any other way.
type Hosts interface {
	// Allowed is the hosts this person may have looked into now, with their access's mode.
	Allowed(ctx context.Context, p Person) []agentapi.Host
	// Run runs one reading command. An error means the host could not be reached.
	Run(ctx context.Context, p Person, conversationID int64, host, command, reason string) (CommandResult, error)
	// Propose keeps a repair: it always waits for the person, whatever the access's mode.
	Propose(ctx context.Context, p Person, in ProposeIn) (Proposal, error)
	// Decide approves or rejects a waiting proposal of the conversation. On approval it returns what
	// carries the repair out and waits for it.
	Decide(ctx context.Context, p Person, conversationID, proposalID int64, approve bool) (run func(), err error)
	// Proposal reads a proposal of the conversation as it stands.
	Proposal(ctx context.Context, conversationID, proposalID int64) (Proposal, error)
}

// Messages words what Epiak says itself, in the person's language (the catalogs).
type Messages interface {
	Message(lang, code string, params map[string]any) string
}

// Auditor records what happened, never what was said.
type Auditor interface {
	Record(ctx context.Context, e audit.Entry) error
}

// Doing is what the running step is doing now, for the screen's line.
type Doing struct {
	Kind string `json:"kind"` // model, consult, run, repair, act
	What string `json:"what,omitempty" i18n:"translated"`
}

// Service runs the steps of conversations.
type Service struct {
	Store  Conversations
	Brains Brains
	Models Models
	Tools  Tools
	Hosts  Hosts
	Words  Messages
	Audit  Auditor
	Log    *slog.Logger
	// Context is the incident's context document, what the probable cause receives; nil: none.
	Context func(ctx context.Context, incidentID int64) (string, error)
	// Timeout bounds a step; 0: StepTimeout.
	Timeout time.Duration
	// Now is the time, for a change's expiry; nil: time.Now.
	Now func() time.Time
	// Zone is the installation's time zone, for the time the plugin is told; nil: UTC.
	Zone func() *time.Location
	// Plans reads the plans the conversations made (spec 114); nil: a plan's turn says only its
	// number.
	Plans Plans
	// Notes is what Epibot's notebook holds, settled, about a step's subjects (spec 115): the
	// conversation's incident and host, the page's host and the words the person last wrote. nil or
	// "": nothing.
	Notes func(ctx context.Context, incident int64, host, page, words string) (string, error)
	// Open is what is open right now, as the person's screens show it; nil or "": nothing.
	Open func(ctx context.Context, p Person) (string, error)

	wg      sync.WaitGroup
	mu      sync.Mutex
	doing   map[int64]Doing
	pending map[int64]Person // conversations a plan's end asked a step of, while one ran
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Wait waits for the steps running in the background, for a clean stop.
func (s *Service) Wait() { s.wg.Wait() }

// Agent says which agent plugin is on, if any.
func (s *Service) Agent(ctx context.Context) (Brain, bool) {
	if s.Brains == nil {
		return nil, false
	}
	return s.Brains.Agent(ctx)
}

// Recover puts back to idle the conversations a restart left working: no step survives one.
func (s *Service) Recover(ctx context.Context) (int, error) { return s.Store.ClearStale(ctx, 0) }

// Prune deletes the conversations whose last entry is 30 days old.
func (s *Service) Prune(ctx context.Context) (int, error) { return s.Store.Prune(ctx, Retention) }

// Doing says what the step running on a conversation is doing, if one runs.
func (s *Service) Doing(conversationID int64) (Doing, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.doing[conversationID]
	return d, ok
}

func (s *Service) setDoing(id int64, d Doing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doing == nil {
		s.doing = map[int64]Doing{}
	}
	s.doing[id] = d
}

func (s *Service) clearDoing(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.doing, id)
}

func (s *Service) logf(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}

func cleanText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ErrEmptyText
	}
	if len(text) > MaxMessage {
		return "", ErrTextTooLong
	}
	return text, nil
}

// Start opens a conversation with the person's first question and begins its step in the
// background. The conversation comes back already working.
func (s *Service) Start(ctx context.Context, p Person, text string, subject chat.Subject) (chat.Conversation, error) {
	return s.StartAt(ctx, p, text, "", subject)
}

// StartAt is Start from a page of the interface, which the agent is told (spec 114). The caller
// has checked that page is a path of the interface.
func (s *Service) StartAt(ctx context.Context, p Person, text, page string, subject chat.Subject) (chat.Conversation, error) {
	text, err := cleanText(text)
	if err != nil {
		return chat.Conversation{}, err
	}
	brain, ok := s.Agent(ctx)
	if !ok {
		return chat.Conversation{}, ErrNoAgent
	}
	c, err := s.Store.Create(ctx, p.ID, text, subject, brain.Name())
	if err != nil {
		return chat.Conversation{}, err
	}
	if err := s.begin(ctx, p, c.ID, text, page); err != nil {
		_ = s.Store.Delete(ctx, p.ID, c.ID) // nothing was asked in it: it is not left in the list
		return chat.Conversation{}, err
	}
	got, _, err := s.Store.Get(ctx, p.ID, c.ID)
	return got, err
}

// Say adds the person's message to one of their conversations and begins its step. A conversation
// runs one step at a time: while one runs it answers ErrBusy.
func (s *Service) Say(ctx context.Context, p Person, conversationID int64, text string) error {
	return s.SayAt(ctx, p, conversationID, text, "")
}

// SayAt is Say from a page of the interface (spec 114).
func (s *Service) SayAt(ctx context.Context, p Person, conversationID int64, text, page string) error {
	text, err := cleanText(text)
	if err != nil {
		return err
	}
	if _, ok := s.Agent(ctx); !ok {
		return ErrNoAgent
	}
	return s.begin(ctx, p, conversationID, text, page)
}

// begin marks the conversation working, writes the person's entry and starts the step.
func (s *Service) begin(ctx context.Context, p Person, id int64, text, page string) error {
	if err := s.Store.SetWorking(ctx, p.ID, id, true); err != nil {
		return err
	}
	if _, err := s.Store.Append(ctx, p.ID, id, "person", personBody{Text: text, Page: page}, 0, 0); err != nil {
		_ = s.Store.SetWorking(ctx, p.ID, id, false)
		return err
	}
	s.launch(ctx, p, id, nil)
	return nil
}

// launch runs the step in the background, after before when it is set. When it ends, a step a
// plan's end asked for meanwhile runs.
func (s *Service) launch(ctx context.Context, p Person, id int64, before func(ctx context.Context)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := context.WithoutCancel(ctx)
		s.mu.Lock()
		delete(s.pending, id) // this step reads the history as it is now
		s.mu.Unlock()
		defer func() {
			s.clearDoing(id)
			if err := s.Store.SetWorking(ctx, p.ID, id, false); err != nil {
				s.logf("a conversation could not be marked idle", "conversation", id, "err", err)
			}
			s.kick(ctx, id)
		}()
		if before != nil {
			before(ctx)
		}
		s.step(ctx, p, id)
	}()
}

// Resume runs the next step of a conversation whose plan ended, was declined or expired (spec
// 114): the history says how it went. While a step runs, it runs after it. p is the
// conversation's owner, as they are now.
func (s *Service) Resume(ctx context.Context, p Person, conversationID int64) {
	if _, ok := s.Agent(ctx); !ok {
		return
	}
	s.mu.Lock()
	if s.pending == nil {
		s.pending = map[int64]Person{}
	}
	s.pending[conversationID] = p
	s.mu.Unlock()
	s.kick(ctx, conversationID)
}

// kick starts the step a conversation waits for, if it is idle.
func (s *Service) kick(ctx context.Context, id int64) {
	s.mu.Lock()
	p, ok := s.pending[id]
	s.mu.Unlock()
	if !ok {
		return
	}
	err := s.Store.SetWorking(ctx, p.ID, id, true)
	if errors.Is(err, ErrBusy) {
		return // the step running now kicks it when it ends
	}
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.logf("a conversation could not take up its plan", "conversation", id, "err", err)
		}
		return
	}
	s.launch(ctx, p, id, nil)
}

// Decide approves or rejects a proposal of one of the person's conversations, the entry numbered
// seq. Only the conversation's owner may, and only an operator or an administrator. Approved, the
// repair runs in the background and the agent is told how it went; rejected, the agent is told and
// goes on.
func (s *Service) Decide(ctx context.Context, p Person, conversationID int64, seq int, approve bool) error {
	if !p.MayRun() {
		return ErrForbidden
	}
	_, entries, err := s.Store.Get(ctx, p.ID, conversationID)
	if err != nil {
		return err
	}
	pid := int64(0)
	for _, e := range entries {
		if e.Seq == seq && e.Role == "tool" && isChange(e.Body) {
			return s.decideChange(ctx, p, conversationID, seq, approve)
		}
		if e.Seq == seq && e.Role == "proposal" {
			var b proposalBody
			if json.Unmarshal(e.Body, &b) == nil {
				pid = b.ProposalID
			}
		}
	}
	if pid == 0 {
		return ErrNotFound
	}
	if _, ok := s.Agent(ctx); !ok {
		return ErrNoAgent
	}
	if err := s.Store.SetWorking(ctx, p.ID, conversationID, true); err != nil {
		return err
	}
	run, err := s.Hosts.Decide(ctx, p, conversationID, pid, approve)
	if err != nil {
		_ = s.Store.SetWorking(ctx, p.ID, conversationID, false)
		return err
	}
	s.launch(ctx, p, conversationID, func(ctx context.Context) {
		if run != nil {
			s.setDoing(conversationID, Doing{Kind: "repair", What: s.what(p.Language, "repair", nil, map[string]any{"host": s.proposalHost(ctx, conversationID, pid)})})
			run()
		}
	})
	return nil
}

func (s *Service) proposalHost(ctx context.Context, conversationID, pid int64) string {
	pr, err := s.Hosts.Proposal(ctx, conversationID, pid)
	if err != nil {
		return ""
	}
	return pr.Host
}

// isChange says whether a tool's entry is a change the agent asked for (spec 113).
func isChange(raw json.RawMessage) bool {
	var b toolBody
	return json.Unmarshal(raw, &b) == nil && b.Change != ""
}

// decideChange approves or declines a change the agent asked for, the entry numbered seq. The
// conversation is marked working before the entry is read again, so two decisions cannot both find
// it waiting; the decision is written on the entry before the change is made, so a change is never
// made twice, even across a restart. Approved, the change is made as p, with the role p has now;
// either way the agent is told and goes on.
func (s *Service) decideChange(ctx context.Context, p Person, conversationID int64, seq int, approve bool) error {
	if _, ok := s.Agent(ctx); !ok {
		return ErrNoAgent
	}
	if err := s.Store.SetWorking(ctx, p.ID, conversationID, true); err != nil {
		return err
	}
	idle := func() { _ = s.Store.SetWorking(context.WithoutCancel(ctx), p.ID, conversationID, false) }
	b, at, err := s.change(ctx, p, conversationID, seq)
	if err != nil {
		idle()
		return err
	}
	if b.Change != ChangeWaiting {
		idle()
		return ErrChangeNotWaiting
	}
	if s.now().Sub(at) >= ChangeExpiry {
		b.Change = ChangeExpired
		b.Summary = s.Words.Message(p.Language, "agent_change_expired", nil)
		if err := s.Store.Replace(ctx, p.ID, conversationID, seq, "tool", b); err != nil {
			s.logf("an expired change could not be marked", "conversation", conversationID, "err", err)
		}
		idle()
		return ErrChangeExpired
	}
	b.Change = ChangeDeclined
	b.Summary = s.Words.Message(p.Language, "agent_change_declined", nil)
	if approve {
		b.Change, b.Summary = ChangeApproved, ""
	}
	if err := s.Store.Replace(ctx, p.ID, conversationID, seq, "tool", b); err != nil {
		idle()
		return err
	}
	s.launch(ctx, p, conversationID, func(ctx context.Context) {
		if !approve {
			return
		}
		s.setDoing(conversationID, Doing{Kind: "act", What: b.What})
		result, summary, refs, err := s.Tools.Act(ctx, p, b.Name, b.Args)
		if err != nil {
			s.logf("an approved change failed", "conversation", conversationID, "tool", b.Name, "err", err)
			b.Change = ChangeFailed
			b.Summary = s.Words.Message(p.Language, "agent_change_failed", map[string]any{"reason": err.Error()})
		} else {
			b.Change, b.OK, b.Summary, b.Refs = ChangeDone, true, summary, refs
			b.Result, _ = agentapi.Cut(result, maxStored)
		}
		if err := s.Store.Replace(ctx, p.ID, conversationID, seq, "tool", b); err != nil {
			s.logf("how a change went could not be kept", "conversation", conversationID, "err", err)
		}
	})
	return nil
}

// change reads the change entry seq of the person's conversation and when it was asked for.
func (s *Service) change(ctx context.Context, p Person, conversationID int64, seq int) (toolBody, time.Time, error) {
	_, entries, err := s.Store.Get(ctx, p.ID, conversationID)
	if err != nil {
		return toolBody{}, time.Time{}, err
	}
	for _, e := range entries {
		if e.Seq != seq || e.Role != "tool" {
			continue
		}
		var b toolBody
		if json.Unmarshal(e.Body, &b) != nil || b.Change == "" {
			break
		}
		return b, e.At, nil
	}
	return toolBody{}, time.Time{}, ErrNotFound
}
