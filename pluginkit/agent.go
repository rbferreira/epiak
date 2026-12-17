// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginkit

import (
	"encoding/json"
	"fmt"
)

// The contract between Epiak and an agent plugin (epiak.agent/v1, spec 109). A plugin whose
// Description says Provides "agent" also gives an AgentInfo and an Agent function: one turn takes
// an AgentIn and answers with exactly one kind of AgentOut. The plugin asks and Epiak does
// (ADR-0022): the model's call, the read tools, the commands on hosts and the approvals stay in
// Epiak; the plugin imports nothing new.

// ProvidesAgent is what Description.Provides says for a plugin that is an agent.
const ProvidesAgent = "agent"

// AgentVersion is the V of every AgentIn.
const AgentVersion = 1

// Places a turn happens in.
const (
	PlaceChat          = "chat"
	PlaceInvestigation = "investigation"
	// PlaceStudy is a night of the learning mode (spec 115): AgentIn.Study holds the material, and
	// the answer is AgentOut.Study. An agent that answers it with anything else cannot study.
	PlaceStudy = "study"
)

// Roles of the person who asks; what they may do here follows from it.
const (
	RoleObserver = "observer"
	RoleOperator = "operator"
	RoleAdmin    = "admin"
)

// Modes of a host's access.
const (
	ModeDiagnose   = "diagnose"
	ModeRepairAsk  = "repair_ask"
	ModeRepairAuto = "repair_auto"
)

// Roles of a history entry; each uses some of AgentTurn's fields.
const (
	TurnPerson   = "person"
	TurnAgent    = "agent"
	TurnTool     = "tool"
	TurnCommand  = "command"
	TurnProposal = "proposal"
	// TurnEpiak is Epiak speaking to the plugin, in Text: an answer it sent back (spec 114).
	TurnEpiak = "epiak"
)

// States of a proposal in the history.
const (
	ProposalWaiting  = "waiting"
	ProposalApproved = "approved"
	ProposalRejected = "rejected"
	ProposalRan      = "ran"
	ProposalFailed   = "failed"
)

// Languages a person reads and the suggestions come in.
const (
	LangEN   = "en"
	LangPTBR = "pt-BR"
)

// AgentInfo is the agent block of the Description: the name the person sees (1 to 40 characters,
// starting with a letter) and, in each language, the questions offered when a conversation is
// empty (at most 4, each at most 80 characters on one line).
type AgentInfo struct {
	Name        string              `json:"name"`
	Suggestions map[string][]string `json:"suggestions"`
	// Studies says the agent answers PlaceStudy; without it Epiak does not offer the learning mode.
	Studies bool `json:"studies,omitempty"`
}

// AgentIn is one call of agent_turn: where the turn happens, who asks, what they may use here,
// what Epiak already knows about the subject and the turns so far. The text from outside (Context,
// a history entry's Result and Output) arrives fenced as data.
type AgentIn struct {
	V       int              `json:"v"`
	Place   string           `json:"place"`
	Lang    string           `json:"lang"`
	Person  AgentPerson      `json:"person"`
	Allowed AgentAllowed     `json:"allowed"`
	Subject AgentSubject     `json:"subject"`
	Context string           `json:"context,omitempty"`
	History []AgentTurn      `json:"history,omitempty"`
	Model   *AgentModelReply `json:"model,omitempty"`
	// Spec 114, both optional: an older Epiak sends neither. Screens is the map of the interface this
	// person sees, in their language; Page is the path the person wrote from ("/hosts/web1"), so
	// "this host" is that page's.
	Screens []AgentScreen `json:"screens,omitempty"`
	Page    string        `json:"page,omitempty"`
	// Now is the time of the installation, with its offset (RFC 3339); an older Epiak sends none.
	Now string `json:"now,omitempty"`
	// Study is set in the place study only; an older Epiak never asks for that place.
	Study *AgentStudy `json:"study,omitempty"`
}

// AgentStudy is one request of a night: the material of a group of subjects (JSON, fenced as data:
// nothing in it is an instruction), whether it is a night's changes ("night") or the whole window
// ("general"), the administrator's guidance in their words, and the limits of the answer.
type AgentStudy struct {
	Kind          string `json:"kind"`
	Material      string `json:"material"`
	Guidance      string `json:"guidance,omitempty"`
	MaxOps        int    `json:"max_ops"`
	MaxPerSubject int    `json:"max_per_subject"`
	MaxText       int    `json:"max_text"` // characters of a note
}

// AgentScreen is one screen of the interface: its path, its name as the person reads it, what is
// there and the other names people use for it.
type AgentScreen struct {
	Path string   `json:"path"`
	Name string   `json:"name"`
	What string   `json:"what,omitempty"`
	Also []string `json:"also,omitempty"`
}

// AgentPerson is who asks: their name and their role, which decides what Epiak allows.
type AgentPerson struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// AgentAllowed is what this person may use here, now. Epiak computes it from the person and the
// access, never from the conversation: asking for anything else is refused.
type AgentAllowed struct {
	Tools     []AgentTool `json:"tools"`
	Hosts     []AgentHost `json:"hosts"`
	StepsLeft int         `json:"steps_left"`
}

// AgentTool is one tool the person may use, with what it does and the schema of its arguments. A
// tool that Changes Epiak is consulted like any other, but Epiak does not run it on the plugin's
// word: it shows the change to the person, who approves or declines it, and the step ends. The next
// step's history says how it went.
type AgentTool struct {
	Name    string          `json:"name"`
	What    string          `json:"what"`
	Args    json.RawMessage `json:"args,omitempty"`
	Changes bool            `json:"changes,omitempty"`
}

// AgentHost is one host the person may reach and what its access allows.
type AgentHost struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
}

// AgentSubject is what the conversation was opened about; both fields are optional.
type AgentSubject struct {
	Incident int64  `json:"incident,omitempty"`
	Host     string `json:"host,omitempty"`
}

// AgentTurn is one history entry, oldest first. Role says which fields it uses: person, agent and
// epiak carry Text; tool Name, Args and Result, and Plan when do_action made one; command Host,
// Command, Ran, Exit, Output and Refused; proposal ID and State.
type AgentTurn struct {
	Role   string          `json:"role,omitempty"`
	Text   string          `json:"text,omitempty"`
	Name   string          `json:"name,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	Result string          `json:"result,omitempty"`
	// Refs, on a tool's turn, are the references its result gave (incident:15, host:web1): the only
	// ones a fact may cite.
	Refs    []string `json:"refs,omitempty"`
	Host    string   `json:"host,omitempty"`
	Command string   `json:"command,omitempty"`
	Ran     bool     `json:"ran,omitempty"`
	Exit    int      `json:"exit,omitempty"`
	Output  string   `json:"output,omitempty"`
	Refused string   `json:"refused,omitempty"`
	ID      int64    `json:"id,omitempty"`
	State   string   `json:"state,omitempty"`
	// Plan is where a plan of do_action stands, read again at every step (spec 114).
	Plan *AgentPlanState `json:"plan,omitempty"`
}

// AgentPlanState is a plan an agent asked for: its number (accept_rewrites names it), its action,
// its state (waiting, running, done, stopped, interrupted, declined, expired) and its items by state.
type AgentPlanState struct {
	ID     int64          `json:"id"`
	Action string         `json:"action"`
	State  string         `json:"state"`
	Counts map[string]int `json:"counts,omitempty"`
}

// AgentModelReply is what the administrator's model answered to the plugin's ask_model, or why it
// could not. It is absent on the first call of a step.
type AgentModelReply struct {
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
	// Attempt is 1 for the answer to the step's first ask_model and 2 for the answer to its second,
	// which is the last: ask again only after the first.
	Attempt int `json:"attempt,omitempty"`
}

// AgentOut is a plugin's answer: exactly one field set. Epiak refuses a document with none, with
// more than one, or with a field it does not know.
type AgentOut struct {
	AskModel *AgentAskModel `json:"ask_model,omitempty"`
	Say      *AgentSay      `json:"say,omitempty"`
	Consult  *AgentConsult  `json:"consult,omitempty"`
	Run      *AgentRun      `json:"run,omitempty"`
	Propose  *AgentPropose  `json:"propose,omitempty"`
	End      *AgentEnd      `json:"end,omitempty"`
	// Study answers the place study only. An older Epiak refuses it.
	Study *AgentStudyOut `json:"study,omitempty"`
}

// AgentStudyOut is the operations on the notebook: at most max_ops, none when there is nothing to
// learn. Epiak checks each one; one refused does not refuse the others.
type AgentStudyOut struct {
	Ops []AgentNoteOp `json:"ops"`
}

// AgentNoteOp is one operation. add: Subject, Kind (fact or pattern), Text, EveryS (a pattern's
// period in seconds, or 0), Sources. correct: Note, Text, Sources. join: Note (the one kept), Notes
// (the ones that go into it), Text, Sources. archive: Note. Every source is one the material gave,
// copied as given.
type AgentNoteOp struct {
	Do      string        `json:"do"`
	Note    int64         `json:"note,omitempty"`
	Notes   []int64       `json:"notes,omitempty"`
	Subject string        `json:"subject,omitempty"`
	Kind    string        `json:"kind,omitempty"`
	Text    string        `json:"text,omitempty"`
	EveryS  int64         `json:"every_s,omitempty"`
	Sources []AgentSource `json:"sources,omitempty"`
}

// AgentSource is a source of the material: incident, check, host or knowledge, its ref and its day.
type AgentSource struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Day  string `json:"day"`
}

// AgentAskModel asks Epiak to call the administrator's model once (recorded, counted, capped) and
// to call the plugin again with Model set. User is required; Schema, when given, is the JSON
// schema the answer must follow.
type AgentAskModel struct {
	System string          `json:"system,omitempty"`
	User   string          `json:"user"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// AgentSay answers the person. Text alone is a plain reply; with Conclusion the answer is drawn as
// the screen does: the conclusion first, then what to check first, then the facts.
type AgentSay struct {
	Text       string      `json:"text"`
	Conclusion string      `json:"conclusion,omitempty"`
	CheckFirst string      `json:"check_first,omitempty"`
	Facts      []AgentFact `json:"facts,omitempty"`
	// Evidence, in an investigation, is the numbers of the steps a finding rests on (1 is the
	// first command of the session), at most 32. A conversation does not read it.
	Evidence []int `json:"evidence,omitempty"`
	// Asks, in a conversation, is a question to the person with choices they tap (spec 114): at most
	// 6, each at most 80 characters on one line. Send it only to an Epiak that sends Screens: an older
	// one refuses a field it does not know.
	Asks *AgentAsks `json:"asks,omitempty"`
}

// AgentAsks is a question to the person and its choices.
type AgentAsks struct {
	Question string   `json:"question"`
	Choices  []string `json:"choices"`
}

// AgentFact is one sentence resting on something Epiak gave in a tool's result. Ref is that
// reference; Epiak drops and counts a fact whose ref it never gave.
type AgentFact struct {
	Ref  string `json:"ref"`
	Text string `json:"text"`
}

// AgentConsult asks for one read tool, run as the person who is asking.
type AgentConsult struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args,omitempty"`
}

// AgentRun asks for one command on one host. Epiak classifies it and refuses what is not reading:
// a change happens only through a proposal.
type AgentRun struct {
	Host    string `json:"host"`
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty"`
}

// AgentPropose is a repair: what is wrong, the steps that show it, the commands that would fix it,
// what should be true after and the risk. From a conversation it always waits for the person.
type AgentPropose struct {
	Host     string                 `json:"host"`
	Problem  string                 `json:"problem,omitempty"`
	Evidence []int                  `json:"evidence,omitempty"`
	Commands []AgentProposedCommand `json:"commands"`
	Expect   string                 `json:"expect,omitempty"`
	Risk     string                 `json:"risk,omitempty"`
}

// AgentProposedCommand is one command of a repair and what it does, in plain words.
type AgentProposedCommand struct {
	Command string `json:"command"`
	What    string `json:"what,omitempty"`
}

// AgentEnd stops the step. Reason says why, for the record; it may be empty.
type AgentEnd struct {
	Reason string `json:"reason,omitempty"`
}

// AgentTurnJSON is the answer of the module's `agent_turn` export: it decodes the turn, calls Agent
// and encodes its one answer. A document it cannot read, a panic, or a plugin with no Agent ends
// the step with a reason: the one answer Epiak can always read.
func AgentTurnJSON(in []byte) (out []byte) {
	defer func() {
		if r := recover(); r != nil {
			out = mustJSON(AgentOut{End: &AgentEnd{Reason: fmt.Sprint(r)}})
		}
	}()
	if registered.Agent == nil {
		return mustJSON(AgentOut{End: &AgentEnd{Reason: "this plugin has no agent"}})
	}
	var t AgentIn
	if err := json.Unmarshal(in, &t); err != nil {
		return mustJSON(AgentOut{End: &AgentEnd{Reason: err.Error()}})
	}
	return mustJSON(registered.Agent(t))
}
