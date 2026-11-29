// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the "Remove the agent" dialog offers for a host's agent (spec 059). A connected agent that
// announces the uninstall feature is asked to remove itself; an offline one, or one too old to be
// asked, gets the manual command and "Revoke only".

export type RemoveMode = "uninstall" | "offline" | "too_old";

export interface AgentState {
  connected: boolean;
  can_uninstall: boolean;
}

export function removeMode(agent: AgentState): RemoveMode {
  if (!agent.connected) return "offline";
  if (!agent.can_uninstall) return "too_old";
  return "uninstall";
}

// MANUAL_UNINSTALL is the documented one-line uninstall, run on the host as root (docs/guide/agent.md).
// It keeps /etc/epiak/actions.d/.
export const MANUAL_UNINSTALL =
  "systemctl disable --now epiak-agent; rm -rf /usr/local/bin/epiak-agent /usr/local/bin/epiak-agent.prev /etc/epiak/agent.yaml /var/lib/epiak-agent /etc/systemd/system/epiak-agent.service; systemctl daemon-reload";
