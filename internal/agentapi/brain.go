// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentapi

import "context"

// Brain is the agent plugin that is on, as the server sees it: its name, its suggestions in a
// language, and one turn. It asks; Epiak acts. It lives here, beside the contract, so the loop of a
// conversation and the thinker of an investigation share one type.
type Brain interface {
	Name() string
	Suggestions(lang string) []string
	Turn(ctx context.Context, in In) (Out, error)
}

// Brains says which agent plugin is on, if any: at most one is.
type Brains interface {
	Agent(ctx context.Context) (Brain, bool)
}
