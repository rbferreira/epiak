// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"

	"github.com/rbferreira/epiak/internal/agentapi"
)

// notes adds to the step's context what the notebook holds about it. They go in Context rather than
// in a field of their own: every plugin reads Context, an older one too, where a new field would be
// dropped unread; and Marshal fences Context as data, which is what a note is.
func (st *stepper) notes(ctx context.Context) {
	if st.s.Notes == nil {
		return
	}
	words := ""
	for i := len(st.history) - 1; i >= 0; i-- {
		if st.history[i].Role == agentapi.TurnPerson {
			words = st.history[i].Text
			break
		}
	}
	block, err := st.s.Notes(ctx, st.conv.Subject.Incident, st.conv.Subject.Host, st.page, words)
	if err != nil {
		st.s.logf("the notebook could not be read for a step", "conversation", st.id, "err", err)
		return
	}
	if block == "" {
		return
	}
	if st.incident != "" {
		st.incident += "\n\n"
	}
	st.incident += block
}
