// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

// TypeUninstall asks the agent to remove itself (spec 059). It carries Request.UninstallID; the agent
// answers in Results.Uninstall. An agent that does not know the type ignores it (it logs it), and
// the server never sends it to an agent that did not announce FeatureUninstall.
const TypeUninstall = "uninstall"

// HeaderFeatures lists, comma separated, the optional features an agent understands. The agent
// sends it on the stream request; an agent without the header is never asked for a feature.
const HeaderFeatures = "Epiak-Agent-Features"

// FeatureUninstall is the feature of TypeUninstall.
const FeatureUninstall = "uninstall"

// Uninstall states in UninstallResult.State. The agent reports done once its removal is scheduled,
// which is the point after which the server revokes its certificate; failed keeps the agent.
const (
	UninstallDone   = "done"
	UninstallFailed = "failed"
)

// UninstallResult is the agent's answer to TypeUninstall.
type UninstallResult struct {
	UninstallID int64  `json:"uninstall_id"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty" i18n:"coded"` // "@code|…" from this version on
}
