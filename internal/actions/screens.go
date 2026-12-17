// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

// screens.json is the map of the interface: each screen by the name the person reads, with what it
// holds. A test keeps its words as the interface's catalogues have them.
//
//go:embed screens.json
var screensJSON []byte

// Screen is one screen of the interface.
type Screen struct {
	Path     string   `json:"path"`
	NameKey  string   `json:"name"` // the key of the interface's catalogues
	EN       string   `json:"en"`
	PT       string   `json:"pt"`
	AboutKey string   `json:"about,omitempty"` // none when the interface has no such sentence
	AboutEN  string   `json:"about_en"`
	AboutPT  string   `json:"about_pt"`
	Role     string   `json:"role,omitempty"` // the least role that sees it; none: everyone
	Also     []string `json:"also,omitempty"` // other names people use for it
}

// Screens is the map, in the interface's order.
var Screens = sync.OnceValue(func() []Screen {
	var out []Screen
	if err := json.Unmarshal(screensJSON, &out); err != nil {
		return nil // the test of this package fails first
	}
	return out
})

// Sees says whether a role ("viewer", "operator", "admin") sees a screen.
func (s Screen) Sees(role string) bool {
	switch s.Role {
	case "":
		return true
	case "operator":
		return role == "operator" || role == "admin"
	}
	return role == s.Role
}

// FindScreens returns the screens whose names, in either language, share a word with a question:
// the most words first, then in the interface's order; at most limit, only those may allows.
func FindScreens(question string, may func(Screen) bool, limit int) []Screen {
	words := map[string]bool{}
	for _, t := range tokenize(question) {
		words[t] = true
	}
	type scored struct {
		s Screen
		n int
	}
	var found []scored
	for _, s := range Screens() {
		if !may(s) {
			continue
		}
		seen := map[string]bool{}
		for _, t := range tokenize(strings.Join(append([]string{s.EN, s.PT}, s.Also...), " ")) {
			if words[t] {
				seen[t] = true
			}
		}
		if len(seen) > 0 {
			found = append(found, scored{s, len(seen)})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return b.n - a.n })
	out := make([]Screen, 0, min(limit, len(found)))
	for _, f := range found[:min(limit, len(found))] {
		out = append(out, f.s)
	}
	return out
}
