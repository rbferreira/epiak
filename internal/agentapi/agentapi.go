// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentapi holds the contract between Epiak and an agent plugin (epiak.agent/v1, spec
// 109): what Epiak gives one turn, the one answer a plugin may give back, and the limits of both.
// It imports the standard library and internal/untrusted only, so the server and a plugin's
// harness read the same types. What an answer means is judged elsewhere: this package reads a
// command or a tool name, it never runs one.
package agentapi

import "encoding/json"

// Version is the v of every In.
const Version = 1

// Places a turn happens in.
const (
	PlaceChat          = "chat"
	PlaceInvestigation = "investigation"
	// PlaceStudy is a night of the learning mode (spec 115): In.Study holds the material and the only
	// answer that counts is Out.Study. An agent that answers anything else cannot study.
	PlaceStudy = "study"
)

// Roles of the person who asks; what they may do here follows from it.
const (
	RoleObserver = "observer"
	RoleOperator = "operator"
	RoleAdmin    = "admin"
)

// Modes of a host's access (spec 104).
const (
	ModeDiagnose   = "diagnose"
	ModeRepairAsk  = "repair_ask"
	ModeRepairAuto = "repair_auto"
)

// Roles of a history entry; each uses some of Turn's fields.
const (
	TurnPerson   = "person"
	TurnAgent    = "agent"
	TurnTool     = "tool"
	TurnCommand  = "command"
	TurnProposal = "proposal"
	// TurnEpiak is Epiak speaking to the plugin in its Text (spec 114): an answer sent back to be
	// looked up first. A plugin that does not know it may skip it.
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

// Languages a person reads and a plugin's suggestions come in.
const (
	LangEN   = "en"
	LangPTBR = "pt-BR"
)

// Limits of an answer and of an agent's block (spec 109).
const (
	MaxOutBytes           = 256 << 10
	MaxSuggestions        = 4
	MaxSuggestionLen      = 80
	MaxAgentName          = 40
	MaxFacts              = 12
	MaxEvidence           = 32
	MaxCommandsInProposal = 8
	MaxChoices            = 6
	MaxChoiceLen          = 80
	MaxPage               = 300
	MaxStudyOps           = 40 // operations of one study answer
	MaxNoteIDs            = 10 // notes a join takes in
	MaxOpSources          = 32
)

// Text limits, in bytes once the surrounding white space is trimmed.
const (
	MaxSayText     = 4000
	MaxConclusion  = 600
	MaxCheckFirst  = 240
	MaxFactText    = 300
	MaxReason      = 300
	MaxCommandLen  = 2000
	MaxConsultArgs = 8 << 10
	MaxModelPrompt = 200 << 10
	// MaxNoteText is a study operation's text in bytes: the notebook holds it to 300 characters, one
	// at a time, which in Portuguese may take more bytes than that.
	MaxNoteText = 1200
	MaxNoteWord = 300 // a subject, a kind, a source's kind, ref or day
)

// In is one call of agent_turn: where the turn happens, who asks, what they may use here, what
// Epiak already knows about the subject and the turns so far. Marshal writes it with the text
// from outside fenced as data.
type In struct {
	V       int         `json:"v"`
	Place   string      `json:"place"`
	Lang    string      `json:"lang"`
	Person  Person      `json:"person"`
	Allowed Allowed     `json:"allowed"`
	Subject Subject     `json:"subject"`
	Context string      `json:"context,omitempty"`
	History []Turn      `json:"history,omitempty"`
	Model   *ModelReply `json:"model,omitempty"`
	// Spec 114, both optional: the map of the interface this person sees, in their language, and
	// the address of the page they wrote from ("/hosts/web1"), when the interface said it.
	Screens []Screen `json:"screens,omitempty"`
	Page    string   `json:"page,omitempty"`
	// Now is the time of the installation, with its offset (RFC 3339): "for two hours" and "today's"
	// mean nothing without it.
	Now string `json:"now,omitempty"`
	// Study is set in the place study only (spec 115). An older plugin does not read it.
	Study *Study `json:"study,omitempty"`
}

// Study is one request of a night: the material of a group of subjects, which Marshal fences as
// data; whether it is a night's changes (night) or the whole window (general); the administrator's
// guidance, in their words; and the limits the notebook holds each operation to.
type Study struct {
	Kind          string `json:"kind"`
	Material      string `json:"material" i18n:"external"`
	Guidance      string `json:"guidance,omitempty" i18n:"external"`
	MaxOps        int    `json:"max_ops"`
	MaxPerSubject int    `json:"max_per_subject"`
	MaxText       int    `json:"max_text"` // characters
}

// Screen is one screen of the interface, by the name the person reads, with what it holds and the
// other names people use for it.
type Screen struct {
	Path string   `json:"path"`
	Name string   `json:"name"`
	What string   `json:"what,omitempty"`
	Also []string `json:"also,omitempty"`
}

// PlanState is where a plan an agent asked for stands (spec 114): on the tool's turn that made it.
// Counts are its items by state (waiting, done, failed, skipped, left, unknown).
type PlanState struct {
	ID     int64          `json:"id"`
	Action string         `json:"action"`
	State  string         `json:"state"`
	Counts map[string]int `json:"counts,omitempty"`
}

// Person is who asks: their name and their role, which decides what Epiak allows.
type Person struct {
	Name string `json:"name"`
	Role string `json:"role"`
}

// Allowed is what this person may use here, now. Epiak computes it from the person and the
// access, never from the conversation (FR-007).
type Allowed struct {
	Tools     []Tool `json:"tools"`
	Hosts     []Host `json:"hosts"`
	StepsLeft int    `json:"steps_left"`
}

// Tool is one tool the person may use, with what it does and the schema of its arguments. A tool
// that Changes Epiak (spec 113) is never run on the plugin's word: consulting it shows the change to
// the person, who approves or declines it, and the step ends.
type Tool struct {
	Name    string          `json:"name"`
	What    string          `json:"what"`
	Args    json.RawMessage `json:"args,omitempty"`
	Changes bool            `json:"changes,omitempty"`
}

// Host is one host the person may reach and what its access allows (spec 104).
type Host struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
}

// Subject is what the conversation was opened about; both fields are optional.
type Subject struct {
	Incident int64  `json:"incident,omitempty"`
	Host     string `json:"host,omitempty"`
}

// Turn is one history entry, oldest first. Role says which fields it uses: person and agent
// carry Text; tool Name, Args and Result; command Host, Command, Ran, Exit, Output and Refused;
// proposal ID and State. Result and Output are what a host reported, so Marshal fences them.
type Turn struct {
	Role   string          `json:"role,omitempty"`
	Text   string          `json:"text,omitempty" i18n:"external"`
	Name   string          `json:"name,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	Result string          `json:"result,omitempty"`
	// Refs, on a tool's turn, are the references its result gave (incident:15, host:web1): the only
	// ones a fact may cite. Epiak derives them from the result's shape, never from a sentence in it.
	Refs    []string `json:"refs,omitempty"`
	Host    string   `json:"host,omitempty"`
	Command string   `json:"command,omitempty"`
	Ran     bool     `json:"ran,omitempty"`
	Exit    int      `json:"exit,omitempty"`
	Output  string   `json:"output,omitempty" i18n:"external"`
	Refused string   `json:"refused,omitempty"`
	ID      int64    `json:"id,omitempty"`
	State   string   `json:"state,omitempty"`
	// Plan, on a tool's turn, is the plan it made, as it stands now (spec 114); its Result says the
	// same in words, with the first items that failed or were skipped.
	Plan *PlanState `json:"plan,omitempty"`
}

// ModelReply is what the administrator's model answered to the plugin's ask_model, or why it
// could not (ADR-0016). It is absent on the first call of a step. Attempt is 1 for the answer to
// the step's first ask_model and 2 for the answer to its second, which is the last: a plugin that
// could not read the first asks again once, and after the second it must answer without the model.
type ModelReply struct {
	Text    string `json:"text" i18n:"external"`
	Error   string `json:"error,omitempty" i18n:"external"`
	Attempt int    `json:"attempt,omitempty"`
}

// Out is a plugin's answer: exactly one field set. ParseOut refuses a document with none, with
// more than one, or with a field Epiak does not know.
type Out struct {
	AskModel *AskModel `json:"ask_model,omitempty"`
	Say      *Say      `json:"say,omitempty"`
	Consult  *Consult  `json:"consult,omitempty"`
	Run      *Run      `json:"run,omitempty"`
	Propose  *Propose  `json:"propose,omitempty"`
	End      *End      `json:"end,omitempty"`
	Study    *StudyOut `json:"study,omitempty"`
}

// StudyOut is the answer of the place study: the operations on the notebook, none when there is
// nothing to learn, and no prose.
type StudyOut struct {
	Ops []NoteOp `json:"ops"`
}

// NoteOp is one operation, with the fields of notebook.Op: add, join, correct or archive.
type NoteOp struct {
	Do      string       `json:"do"`
	Note    int64        `json:"note,omitempty"`
	Notes   []int64      `json:"notes,omitempty"`
	Subject string       `json:"subject,omitempty"`
	Kind    string       `json:"kind,omitempty"`
	Text    string       `json:"text,omitempty" i18n:"external"`
	EveryS  int64        `json:"every_s,omitempty"`
	Sources []NoteSource `json:"sources,omitempty"`
}

// NoteSource is a source the material gave, copied as it was given.
type NoteSource struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	Day  string `json:"day"`
}

// AskModel asks Epiak to call the administrator's model once (recorded, counted, capped) and to
// call the plugin again with model set. User is required; Schema, when given, is the JSON schema
// the answer must follow.
type AskModel struct {
	System string          `json:"system,omitempty"`
	User   string          `json:"user"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// Say answers the person. Text alone is a plain reply; with Conclusion the answer is drawn as
// the screen does: the conclusion first, then what to check first, then the facts.
type Say struct {
	Text       string `json:"text" i18n:"external"`
	Conclusion string `json:"conclusion,omitempty"`
	CheckFirst string `json:"check_first,omitempty"`
	Facts      []Fact `json:"facts,omitempty"`
	// Evidence, in an investigation, is the numbers of the steps a finding rests on (1 is the
	// first command of the session). A conversation does not read it.
	Evidence []int `json:"evidence,omitempty"`
	// Asks, optional (spec 114), is a question to the person with the choices the screen offers.
	Asks *Asks `json:"asks,omitempty"`
}

// Asks is a question to the person and its choices: one to MaxChoices, each one line.
type Asks struct {
	Question string   `json:"question" i18n:"external"`
	Choices  []string `json:"choices" i18n:"external"`
}

// Fact is one sentence resting on something Epiak gave in a tool's result. Ref is that
// reference; Epiak drops and counts a fact whose ref it never gave (spec 090).
type Fact struct {
	Ref  string `json:"ref"`
	Text string `json:"text" i18n:"external"`
}

// Consult asks for one read tool, run as the person who is asking.
type Consult struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Run asks for one command on one host. Epiak classifies it and refuses what is not reading: a
// change happens only through a proposal.
type Run struct {
	Host    string `json:"host"`
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty" i18n:"external"`
}

// Propose is a repair: what is wrong, the steps that show it, the commands that would fix it,
// what should be true after and the risk. From a conversation it always waits for the person.
type Propose struct {
	Host     string            `json:"host"`
	Problem  string            `json:"problem,omitempty"`
	Evidence []int             `json:"evidence,omitempty"`
	Commands []ProposedCommand `json:"commands"`
	Expect   string            `json:"expect,omitempty"`
	Risk     string            `json:"risk,omitempty"`
}

// ProposedCommand is one command of a repair and what it does, in plain words.
type ProposedCommand struct {
	Command string `json:"command"`
	What    string `json:"what,omitempty"`
}

// End stops the step. Reason says why, for the record; it may be empty.
type End struct {
	Reason string `json:"reason,omitempty" i18n:"external"`
}
