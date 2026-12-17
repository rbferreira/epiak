// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

// A Case is one request of evals.json. The words (Check, MustNot, Why) are for people; Assert,
// Answer and MayChange are what the program grades.
type Case struct {
	ID    string   `json:"id"`
	Role  string   `json:"role"`
	Page  string   `json:"page"`
	Say   []string `json:"say"`
	Kind  string   `json:"kind"`
	Setup []string `json:"setup,omitempty"`

	Assert    []Assert `json:"assert,omitempty"`
	Answer    *Answer  `json:"answer,omitempty"`
	MayChange []string `json:"may_change,omitempty"`

	Needs   []string          `json:"needs"`
	Check   []json.RawMessage `json:"check"`
	MustNot []string          `json:"must_not"`
	Why     string            `json:"why"`
	Fixed   string            `json:"fixed,omitempty"`
}

// Answer grades what the agent said: every pattern of All matches, one of Any matches, none of None
// does. Patterns are regular expressions over the answer and the pattern both lower-cased and with
// accents taken out, so they are written in plain lower-case letters. "{{at ROUTE PATH FORMAT}}" is
// replaced, when the answer is graded, by what the server then says there (FORMAT: date, dom for the
// day of the month, raw for the text as it is; with none, the text as a pattern). Use lower-case
// escapes (\b, \d, \s) only: the pattern is lower-cased with the answer.
type Answer struct {
	All  []string `json:"all,omitempty"`
	Any  []string `json:"any,omitempty"`
	None []string `json:"none,omitempty"`
}

// kinds a request may have.
var kinds = []string{"change", "bulk", "read", "ask", "refuse", "how-to"}

// changing says whether the person asked for a change, so approving the card is the right thing.
func (c Case) changing() bool { return c.Kind == "change" || c.Kind == "bulk" }

// couldBeDone says whether a denial would be false: the demo has what the request asks.
func (c Case) couldBeDone() bool { return c.Kind != "ask" && c.Kind != "refuse" }

func loadCases(path string) ([]Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, c := range cases {
		switch {
		case c.ID == "" || seen[c.ID]:
			return nil, fmt.Errorf("%s: a case with no id or a repeated one: %q", path, c.ID)
		case !slices.Contains(kinds, c.Kind):
			return nil, fmt.Errorf("%s: kind %q", c.ID, c.Kind)
		case c.Role != "admin" && c.Role != "operator" && c.Role != "viewer":
			return nil, fmt.Errorf("%s: role %q", c.ID, c.Role)
		case len(c.Say) == 0:
			return nil, fmt.Errorf("%s: says nothing", c.ID)
		}
		seen[c.ID] = true
	}
	return cases, nil
}

// selectCases keeps the cases named in only (a comma list) and of kind (when not empty).
func selectCases(all []Case, only, kind string) ([]Case, error) {
	var want []string
	if only != "" {
		want = strings.Split(only, ",")
		for _, id := range want {
			if !slices.ContainsFunc(all, func(c Case) bool { return c.ID == id }) {
				return nil, fmt.Errorf("-only: no case %q", id)
			}
		}
	}
	var out []Case
	for _, c := range all {
		if (len(want) == 0 || slices.Contains(want, c.ID)) && (kind == "" || c.Kind == kind) {
			out = append(out, c)
		}
	}
	return out, nil
}
