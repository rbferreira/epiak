// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"errors"
	"strings"
	"testing"
)

// TestValidateAcceptsAnAgentBlock: the name and the questions a plugin may offer.
func TestValidateAcceptsAnAgentBlock(t *testing.T) {
	for label, c := range map[string]struct {
		name        string
		suggestions map[string][]string
	}{
		"both languages": {name: "Epibot",
			suggestions: map[string][]string{LangEN: {"Check the web1 alert", "What happened to pve1 this week?"}, LangPTBR: {"Veja o alerta de web1", "O que houve com pve1 esta semana?"}}},
		"no suggestions": {name: "Epibot",
			suggestions: nil},
		"an empty list": {name: "Epibot",
			suggestions: map[string][]string{LangEN: {}}},
		"one letter": {name: "E",
			suggestions: nil},
		"digits, spaces, dash and underscore": {name: "Epi bot-2_x",
			suggestions: nil},
		"forty characters": {name: "E" + strings.Repeat("a", MaxAgentName-1),
			suggestions: nil},
		"an accented name": {name: "É" + strings.Repeat("a", MaxAgentName-1),
			suggestions: nil},
		"four suggestions": {name: "Epibot",
			suggestions: map[string][]string{LangEN: {"one", "two", "three", "four"}}},
		"eighty characters": {name: "Epibot",
			suggestions: map[string][]string{LangEN: {strings.Repeat("a", MaxSuggestionLen)}}},
		"eighty accented characters are eighty characters": {name: "Epibot",
			suggestions: map[string][]string{LangPTBR: {strings.Repeat("ç", MaxSuggestionLen)}}},
	} {
		a := Agent{Name: c.name, Suggestions: c.suggestions}
		if err := a.Validate(); err != nil {
			t.Errorf("%s: %v", label, err)
		}
	}
}

// TestValidateRefusesAnAgentBlock: every refusal, with the error a caller tests.
func TestValidateRefusesAnAgentBlock(t *testing.T) {
	for name, c := range map[string]struct {
		a    Agent
		want error
	}{
		"no name": {a: Agent{},
			want: ErrBadName},
		"a name of white space": {a: Agent{Name: "   "},
			want: ErrBadName},
		"starting with a digit": {a: Agent{Name: "2bot"},
			want: ErrBadName},
		"starting with a space": {a: Agent{Name: " Epibot"},
			want: ErrBadName},
		"starting with a dash": {a: Agent{Name: "-Epibot"},
			want: ErrBadName},
		"a dot in the name": {a: Agent{Name: "Epi.bot"},
			want: ErrBadName},
		"a newline in the name": {a: Agent{Name: "Epi\nbot"},
			want: ErrBadName},
		"forty-one characters": {a: Agent{Name: "E" + strings.Repeat("a", MaxAgentName)},
			want: ErrBadName},
		"a language Epiak does not speak": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{"fr": {"Bonjour"}}},
			want: ErrBadLang},
		"the wrong case of pt-BR": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{"pt-br": {"Olá"}}},
			want: ErrBadLang},
		"five suggestions": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {"one", "two", "three", "four", "five"}}},
			want: ErrTooMany},
		"five in the other language": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {"one"}, LangPTBR: {"um", "dois", "três", "quatro", "cinco"}}},
			want: ErrTooMany},
		"an empty suggestion": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {""}}},
			want: ErrBadSuggestion},
		"a suggestion of white space": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {"   "}}},
			want: ErrBadSuggestion},
		"a suggestion on two lines": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {"Check web1\nand pve1"}}},
			want: ErrBadSuggestion},
		"a suggestion with a carriage return": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangPTBR: {"Veja web1\r e pve1"}}},
			want: ErrBadSuggestion},
		"eighty-one characters": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangEN: {strings.Repeat("a", MaxSuggestionLen+1)}}},
			want: ErrBadSuggestion},
		"eighty-one accented characters": {a: Agent{Name: "Epibot", Suggestions: map[string][]string{LangPTBR: {strings.Repeat("ç", MaxSuggestionLen+1)}}},
			want: ErrBadSuggestion},
	} {
		if err := c.a.Validate(); !errors.Is(err, c.want) {
			t.Errorf("%s: err %v, want %v", name, err, c.want)
		}
	}
}
