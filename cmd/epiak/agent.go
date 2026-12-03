// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"

	"github.com/rbferreira/epiak/internal/agentapi"
	"github.com/rbferreira/epiak/internal/plugin"
)

// pluginBrains says which agent plugin is on, if any (spec 109, ADR-0022): the plugin thinks, and
// everything it asks for is done, or refused, by Epiak. With no agent plugin on there is no
// conversation, no investigation and no route for either.
type pluginBrains struct{ plugins *plugin.Manager }

func (b pluginBrains) Agent(ctx context.Context) (agentapi.Brain, bool) {
	a, ok := b.plugins.Agent(ctx)
	if !ok {
		return nil, false
	}
	return a, true
}

// agentBrains is the agent of the plugin manager's active agent plugin.
func agentBrains(plugins *plugin.Manager) agentapi.Brains { return pluginBrains{plugins: plugins} }
