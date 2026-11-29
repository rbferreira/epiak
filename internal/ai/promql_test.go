// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"errors"
	"strings"
	"testing"
)

// TestParseQueryAcceptsOnlyPromQL is SC-002: an answer that is not one JSON object with a parsing
// "promql" string is refused, and nothing else is offered.
func TestParseQueryAcceptsOnlyPromQL(t *testing.T) {
	for _, tc := range []struct {
		name, answer, want string
	}{
		{"object", `{"promql": "up == 0"}`, "up == 0"},
		{"fenced", "```json\n{\"promql\": \"up == 0\"}\n```", "up == 0"},
		{"padded", `{"promql": "  node_load1 > 8  "}`, "node_load1 > 8"},
		{"plain text", "up == 0", ""},
		{"empty field", `{"promql": ""}`, ""},
		{"other field", `{"query": "up"}`, ""},
		{"broken", `{"promql": "sum(("}`, ""},
		{"trailing operator", `{"promql": "up == 0 and"}`, ""},
		{"nothing", "ok", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseQuery(tc.answer)
			if tc.want == "" {
				var re *RefusedError
				if !errors.As(err, &re) || got != "" {
					t.Fatalf("refused answer read as %q, %v", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestPromQLUserNamesOnly: the user message of a question carries the question and the names, and
// the catalog has no place for a value (FR-004, FR-005).
func TestPromQLUserNamesOnly(t *testing.T) {
	u := PromQLUser("how full is the disk?", Catalog{Metrics: []string{"node_filesystem_avail_bytes"}, Labels: []string{"host"}})
	for _, want := range []string{"how full is the disk?", "- node_filesystem_avail_bytes", "- host"} {
		if !strings.Contains(u, want) {
			t.Errorf("the message lacks %q:\n%s", want, u)
		}
	}
	if empty := PromQLUser("q", Catalog{}); !strings.Contains(empty, "(none yet)") {
		t.Errorf("an empty catalog must say so:\n%s", empty)
	}
}
