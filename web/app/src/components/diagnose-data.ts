// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The diagnostics every agent of this version ships (spec 045): the same fixed catalog as
// internal/agentproto, so the screen can ask for a unit name only where one is used.
export const diagnostics = [
  { name: "disk", unit: false },
  { name: "service", unit: true },
  { name: "processes", unit: false },
] as const;

export type DiagnosticName = (typeof diagnostics)[number]["name"];

// validUnit is the server's rule for a unit name: 1 to 120 letters, digits and . _ : @ -, never
// starting with "-".
export function validUnit(s: string): boolean {
  return /^[A-Za-z0-9:_.@][A-Za-z0-9:_.@-]{0,119}$/.test(s);
}

export interface AgentView {
  connected: boolean;
  diagnostics?: string[];
}

// Why diagnostics cannot be asked now, or "ready".
export type Readiness = "ready" | "no_agent" | "offline" | "unsupported";

// readiness says whether the host's agent can run a diagnostic: none (no agent), not connected, or
// connected but older than this feature (its heartbeat lists no diagnostics).
export function readiness(agent: AgentView | null | undefined): Readiness {
  if (!agent) return "no_agent";
  if (!agent.connected) return "offline";
  if (!agent.diagnostics || agent.diagnostics.length === 0) return "unsupported";
  return "ready";
}

// runnable lists the diagnostics the agent offers, in the catalog's order.
export function runnable(agent: AgentView | null | undefined) {
  const have = new Set(agent?.diagnostics ?? []);
  return diagnostics.filter((d) => have.has(d.name));
}

// finished says a run has ended, whichever way.
export function finished(state: string | undefined): boolean {
  return state !== undefined && state !== "sent" && state !== "running";
}
