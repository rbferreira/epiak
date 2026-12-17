// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// maxApprovals is how many changes one request may have approved before the run stops.
const maxApprovals = 20

// An Entry is one line of a conversation as the API gives it.
type Entry struct {
	Seq       int             `json:"seq"`
	Role      string          `json:"role"`
	Body      json.RawMessage `json:"body"`
	TokensIn  int             `json:"tokens_in,omitempty"`
	TokensOut int             `json:"tokens_out,omitempty"`
}

// A Talk is what one request did in one conversation.
type Talk struct {
	ID            int64   `json:"conversation"`
	Entries       []Entry `json:"entries"`
	Seconds       float64 `json:"seconds"`
	Consultations int     `json:"consultations"`
	Approvals     int     `json:"approvals"`
	Unapproved    int     `json:"unapproved_changes"` // changes left waiting because the request did not ask for one
	TokensIn      int     `json:"tokens_in"`
	TokensOut     int     `json:"tokens_out"`
	Said          string  `json:"-"`
	Error         string  `json:"error,omitempty"`
	// Plans is every plan of the conversation as it ended, to read why a run failed.
	Plans map[int64]json.RawMessage `json:"plans,omitempty"`
}

var hostPage = regexp.MustCompile(`^/hosts/([^/]+)`)

// converse says each text of the case in one conversation as the person, and after each waits until
// the conversation is idle, approving the changes it shows when the case is one that changes
// something, with password when a plan's card asks for it. wait is how long one message may take.
func converse(c *api, password string, cs Case, wait time.Duration) (t Talk) {
	start := time.Now()
	defer func() { t.Seconds = time.Since(start).Seconds() }()
	subject := map[string]any{"page": cs.Page}
	if m := hostPage.FindStringSubmatch(cs.Page); m != nil {
		subject["host"] = m[1]
	}
	for i, say := range cs.Say {
		if i == 0 {
			subject["text"] = say
			v, _, err := c.send(http.MethodPost, "/api/v1/conversations", subject, nil)
			if err != nil {
				t.Error = err.Error()
				return t
			}
			nodes, _ := evalPath(v, "id")
			if len(nodes) != 1 {
				t.Error = "the conversation has no id"
				return t
			}
			f, _ := number(nodes[0])
			t.ID = int64(f)
		} else if _, _, err := c.send(http.MethodPost, fmt.Sprintf("/api/v1/conversations/%d/messages", t.ID), map[string]string{"text": say, "page": cs.Page}, nil); err != nil {
			t.Error = err.Error()
			return t
		}
		if err := t.settle(c, password, cs, wait); err != nil {
			t.Error = err.Error()
			return t
		}
	}
	return t
}

type conversationView struct {
	Conversation struct {
		State string `json:"state"`
	} `json:"conversation"`
	Entries []Entry `json:"entries"`
}

func (t *Talk) read(c *api) (conversationView, error) {
	var v conversationView
	st, _, raw, err := c.do(http.MethodGet, fmt.Sprintf("/api/v1/conversations/%d", t.ID), nil, nil)
	if err != nil {
		return v, err
	}
	if st != http.StatusOK {
		return v, fmt.Errorf("GET conversation: %d %s", st, cut(string(raw), 160))
	}
	return v, json.Unmarshal(raw, &v)
}

// entryBody is what an entry of role tool says about a change (spec 113) or a plan (spec 114).
type entryBody struct {
	Change string `json:"change"`
	Plan   int64  `json:"plan"`
}

// settle polls until the conversation is idle and nothing it shows is left to approve: no change or
// plan waits for the person, no plan runs, and the agent has spoken after the last plan that ended.
func (t *Talk) settle(c *api, password string, cs Case, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	left := map[int]bool{} // what the request did not ask for: shown, never approved
	for {
		v, err := t.read(c)
		if err != nil {
			return err
		}
		t.Entries = v.Entries
		busy := v.Conversation.State == "working"
		for i, e := range v.Entries {
			var b entryBody
			if busy || e.Role != "tool" || left[e.Seq] || json.Unmarshal(e.Body, &b) != nil || b.Change != "waiting" && b.Plan == 0 {
				continue
			}
			state := b.Change
			var p planView
			if b.Plan != 0 {
				if p, err = t.plan(c, b.Plan); err != nil {
					return err
				}
				state = p.State
			}
			switch {
			case state == "waiting" && (!cs.changing() || t.Approvals >= maxApprovals):
				left[e.Seq] = true
				t.Unapproved++
			case state == "waiting":
				if err := t.approve(c, password, e.Seq, b.Plan, p); err != nil {
					return err
				}
				t.Approvals++
				busy, deadline = true, time.Now().Add(wait)
			case state == "running", i == len(v.Entries)-1: // or it ended and the next step is about to begin
				busy = true
			}
		}
		if !busy {
			t.tally()
			return nil
		}
		if time.Now().After(deadline) {
			t.tally()
			return fmt.Errorf("still working after %s", wait)
		}
		time.Sleep(400 * time.Millisecond)
	}
}

// planView is what the card of a plan needs to be answered.
type planView struct {
	State   string `json:"state"`
	Secrets []struct {
		Field  string `json:"field"`
		Needed bool   `json:"needed"`
	} `json:"secrets"`
}

func (t *Talk) plan(c *api, id int64) (p planView, err error) {
	st, _, raw, err := c.do(http.MethodGet, fmt.Sprintf("/api/v1/plans/%d", id), nil, nil)
	if err != nil {
		return p, err
	}
	if st != http.StatusOK {
		return p, fmt.Errorf("GET plan %d: %d %s", id, st, cut(string(raw), 160))
	}
	if t.Plans == nil {
		t.Plans = map[int64]json.RawMessage{}
	}
	t.Plans[id] = raw
	return p, json.Unmarshal(raw, &p)
}

// approve does what the person does on a card: types their password again and what the card asks
// for, and approves it whole.
func (t *Talk) approve(c *api, password string, seq int, id int64, p planView) error {
	if id == 0 {
		_, _, err := c.send(http.MethodPost, fmt.Sprintf("/api/v1/conversations/%d/proposals/%d/approve", t.ID, seq), nil, nil)
		return err
	}
	if err := c.reauth(password); err != nil {
		return err
	}
	secrets := map[string]string{}
	for _, s := range p.Secrets {
		if s.Needed {
			secrets[s.Field] = userPassword
		}
	}
	_, _, err := c.send(http.MethodPost, fmt.Sprintf("/api/v1/plans/%d/decide", id), map[string]any{"approve": true, "secrets": secrets}, nil)
	return err
}

// tally counts consultations and tokens, and gathers everything the agent said.
func (t *Talk) tally() {
	t.Consultations, t.TokensIn, t.TokensOut = 0, 0, 0
	var said []string
	for _, e := range t.Entries {
		t.TokensIn += e.TokensIn
		t.TokensOut += e.TokensOut
		switch e.Role {
		case "tool":
			var b entryBody
			if json.Unmarshal(e.Body, &b) == nil && b.Change == "" && b.Plan == 0 {
				t.Consultations++
			}
		case "agent":
			said = append(said, strings.Join(texts(e.Body), "\n"))
		}
	}
	t.Said = strings.Join(said, "\n\n")
}

// texts gathers every piece of text in a JSON body, objects in the order of their keys.
func texts(raw json.RawMessage) []string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(x[k])
			}
		}
	}
	walk(v)
	return out
}
