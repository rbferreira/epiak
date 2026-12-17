// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What Agent.Validate refuses.
var (
	ErrBadName       = errors.New("agentapi: an agent name is 1 to 40 letters, digits, spaces, - or _, starting with a letter")
	ErrBadLang       = errors.New("agentapi: suggestions come in en or pt-BR only")
	ErrBadSuggestion = errors.New("agentapi: a suggestion is 1 to 80 characters on one line")
)

// Agent is the agent block of a plugin's describe: the name the person sees and, in each
// language, the questions offered as buttons when a conversation is empty (spec 109).
type Agent struct {
	Name        string              `json:"name"`
	Suggestions map[string][]string `json:"suggestions"`
	// Studies says it knows the place study (spec 115); a module from before that says nothing.
	Studies bool `json:"studies,omitempty"`
}

// Validate says whether the block a plugin's describe gives is acceptable: the name and each
// suggestion hold to their limits, and the languages are the ones Epiak speaks.
func (a Agent) Validate() error {
	if !validName(a.Name) {
		return ErrBadName
	}
	for lang, list := range a.Suggestions {
		if lang != LangEN && lang != LangPTBR {
			return ErrBadLang
		}
		if len(list) > MaxSuggestions {
			return ErrTooMany
		}
		for _, s := range list {
			if !validSuggestion(s) {
				return ErrBadSuggestion
			}
		}
	}
	return nil
}

// validName reads a name of 1 to MaxAgentName characters of letters, digits, spaces, - and _,
// starting with a letter.
func validName(s string) bool {
	r := []rune(s)
	if len(r) == 0 || len(r) > MaxAgentName || !unicode.IsLetter(r[0]) {
		return false
	}
	for _, c := range r {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != ' ' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// validSuggestion reads one suggested question: 1 to MaxSuggestionLen characters, not only white
// space, on one line.
func validSuggestion(s string) bool {
	if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > MaxSuggestionLen {
		return false
	}
	return !strings.ContainsAny(s, "\n\r")
}
