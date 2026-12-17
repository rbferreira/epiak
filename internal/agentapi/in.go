// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/untrusted"
)

// Marshal writes the In a plugin receives, fencing as data the text that came from outside
// (Context, a history entry's Result and Output, and a study's material) so a plugin can tell what
// a host reported from what Epiak asked (FR-007). Nothing else is fenced or cut. An empty text stays
// empty and is left out of the document.
func (in In) Marshal() ([]byte, error) {
	if in.Context != "" {
		in.Context = untrusted.Fence(in.Context)
	}
	if in.Study != nil {
		s := *in.Study // a copy, as for the history
		s.Material = untrusted.Fence(s.Material)
		in.Study = &s
	}
	if len(in.History) > 0 {
		// A copy, so fencing does not reach back into the caller's history.
		history := make([]Turn, len(in.History))
		copy(history, in.History)
		in.History = history
		for i := range in.History {
			if in.History[i].Result != "" {
				in.History[i].Result = untrusted.Fence(in.History[i].Result)
			}
			if in.History[i].Output != "" {
				in.History[i].Output = untrusted.Fence(in.History[i].Output)
			}
		}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("agentapi: marshal in: %w", err)
	}
	return b, nil
}

// Cut returns s cut to at most max bytes, at a UTF-8 boundary so no rune is split, and how many
// bytes were dropped.
func Cut(s string, max int) (string, int) {
	if max < 0 {
		max = 0
	}
	if len(s) <= max {
		return s, 0
	}
	n := max
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], len(s) - n
}
