// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"encoding/json"

	"github.com/rbferreira/epiak/internal/agentapi"
)

// The bodies of a conversation's entries, as they are kept and as the screen reads them (contracts
// /rest.md). Words from the agent, the model or a host are tagged external; Epiak's own sentences
// are translated when they are written, in the language of the person who asked.

type personBody struct {
	Text string `json:"text" i18n:"external"`
	Page string `json:"page,omitempty"` // the page of the interface the person wrote from (spec 114)
}

type factBody struct {
	Ref  string `json:"ref"`
	Text string `json:"text" i18n:"external"`
	To   string `json:"to,omitempty"`
}

type agentBody struct {
	Text       string     `json:"text,omitempty" i18n:"external"`
	Conclusion string     `json:"conclusion,omitempty"`
	CheckFirst string     `json:"check_first,omitempty"`
	Facts      []factBody `json:"facts,omitempty"`
	Dropped    int        `json:"dropped"`
	// Asks is a question to the person with its choices, which the screen offers as buttons.
	Asks *agentapi.Asks `json:"asks,omitempty"`
}

// toolBody keeps what a consultation gave: Args and Result are for the next steps' history and the
// screen never reads them; Refs are what a fact of an answer may cite. A change to Epiak the agent
// asked for (spec 113) is a tool's entry too: Change is its state, What the change in Epiak's
// words as the person approves it, and the decision is written over the same entry. A plan an
// agent asked for (spec 114) is a tool's entry with its number in Plan: the card reads the rest
// from GET /plans/{id}.
type toolBody struct {
	Name    string          `json:"name"`
	What    string          `json:"what" i18n:"translated"`
	OK      bool            `json:"ok"`
	Summary string          `json:"summary,omitempty" i18n:"translated"`
	Args    json.RawMessage `json:"args,omitempty"`
	Result  string          `json:"result,omitempty" i18n:"external"`
	Refs    []Ref           `json:"refs,omitempty"`
	Change  string          `json:"change,omitempty"`
	Plan    int64           `json:"plan,omitempty"`
}

// commandBody keeps one command asked for, run or refused. Rule is the rule that refused it.
type commandBody struct {
	Host    string `json:"host"`
	Command string `json:"command"`
	Reason  string `json:"reason,omitempty" i18n:"external"`
	Class   string `json:"class,omitempty"`
	Rule    string `json:"rule,omitempty"`
	Ran     bool   `json:"ran"`
	Exit    *int   `json:"exit,omitempty"`
	Output  string `json:"output,omitempty" i18n:"external"`
	Cut     int    `json:"cut,omitempty"`
	Refused string `json:"refused,omitempty" i18n:"translated"`
}

// proposalBody keeps a proposal when it was made. What happens to it afterwards (state, outcome,
// whether the check recovered) is read live from the proposal when the conversation is read.
type proposalBody struct {
	ProposalID int64         `json:"proposal_id"`
	Host       string        `json:"host"`
	Problem    string        `json:"problem" i18n:"external"`
	Commands   []PCommand    `json:"commands"`
	Expect     string        `json:"expect,omitempty" i18n:"external"`
	Risk       string        `json:"risk,omitempty" i18n:"external"`
	State      string        `json:"state"`
	Refused    string        `json:"refused,omitempty" i18n:"translated"`
	Outcome    []OutcomeStep `json:"outcome,omitempty"`
	Recovered  *bool         `json:"recovered,omitempty"`
}

type noteBody struct {
	Code string `json:"code" i18n:"code"`
	Text string `json:"text" i18n:"translated"`
}
