// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The agents screen's views (spec 079): the agents that need someone (silent, behind, or whose
// last update failed) apart from those that are current.

export interface AgentRow {
  host: string;
  version: string;
  behind: boolean;
  connected: boolean;
  last_seen_at: string | null;
}

export interface UpdateRow {
  host: string;
  state: string;
}

export const agentViews = ["attention", "current", "all"] as const;
export type AgentView = (typeof agentViews)[number];

export const finished = (u: UpdateRow) => u.state === "done" || u.state === "failed";

// Why an agent needs someone, in the order the row says it.
export type Reason = "silent" | "behind" | "failed";

export function reasons(a: AgentRow, last?: UpdateRow): Reason[] {
  const out: Reason[] = [];
  if (!a.connected) out.push("silent");
  if (a.behind) out.push("behind");
  if (last?.state === "failed") out.push("failed");
  return out;
}

export const inView = (a: AgentRow, last: UpdateRow | undefined, v: AgentView) => v === "all" || (v === "attention") === reasons(a, last).length > 0;

export function viewCounts(as: readonly AgentRow[], last: (host: string) => UpdateRow | undefined): Record<AgentView, number> {
  const attention = as.filter((a) => reasons(a, last(a.host)).length > 0).length;
  return { attention, current: as.length - attention, all: as.length };
}

// sorted puts what needs someone first, the silent before the behind, then by name.
export function sorted<A extends AgentRow>(as: readonly A[], last: (host: string) => UpdateRow | undefined): A[] {
  const weight = (a: A) => {
    const r = reasons(a, last(a.host));
    return r.includes("silent") ? 0 : r.length > 0 ? 1 : 2;
  };
  return [...as].sort((a, b) => weight(a) - weight(b) || a.host.localeCompare(b.host));
}
