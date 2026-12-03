// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The AI's sessions on a host (spec 104): what the incident page's panel shows and when its
// buttons are offered. Epiak's classification decides what runs; the page only says it.

export type CommandClass = "read" | "safe_repair" | "needs_person" | "never";

export interface Step {
  id: number;
  phase: "diagnosis" | "repair";
  command: string;
  reason: string;
  class: CommandClass;
  rule: string;
  ran: boolean;
  refusal?: string;
  exit?: number;
  output?: string;
  cut: number;
  duration_ms: number;
  at: string;
}

export interface Finding {
  problem: string;
  evidence?: number[] | null;
  fix: string;
}

export interface ProposalCommand {
  command: string;
  what: string;
  class: CommandClass;
  rule: string;
  alone?: boolean;
}

export type ProposalState = "waiting" | "running" | "ran" | "failed" | "declined" | "expired" | "refused";

export interface Proposal {
  commands: ProposalCommand[];
  expect: string;
  risk: string;
  state: ProposalState;
  refusal?: string;
  automatic: boolean;
  decided_by?: string;
  decided_at?: string;
  decline_reason?: string;
  created_at: string;
  expires_at: string;
}

export interface Session {
  id: number;
  incident_id: number;
  host: string;
  mode: "diagnose" | "repair_ask" | "repair_auto";
  trigger: string;
  state: "running" | "done" | "failed";
  end_reason?: string;
  finding: Finding | null;
  model?: string;
  tokens_in: number;
  tokens_out: number;
  rating?: "up" | "down";
  started_at: string;
  ended_at?: string;
  steps: Step[];
  proposal: Proposal | null;
  outputs: boolean;
}

export interface Investigations {
  sessions: Session[];
  available: boolean;
  mode: string;
}

// running says whether a session is under way, so the page asks again every few seconds.
export function running(list: Investigations | undefined): boolean {
  return !!list?.sessions.some((s) => s.state === "running" || s.proposal?.state === "running");
}

// canStart: an operator, an open incident, a host with a ready access, nothing under way.
export function canStart(list: Investigations | undefined, operator: boolean, resolved: boolean): boolean {
  return !!list && operator && !resolved && list.available && !running(list);
}

// outcome is a step's end as a message key and its values.
export function outcome(step: Step): { key: string; values: Record<string, string | number> } {
  if (!step.ran) return { key: "investigate.refused", values: { rule: step.refusal ?? step.rule } };
  if (step.exit === undefined || step.exit === null) return { key: "investigate.no_end", values: {} };
  return { key: step.exit === 0 ? "investigate.ran_ok" : "investigate.ran_exit", values: { exit: step.exit } };
}

// folded says whether an output is long enough to start folded.
export function folded(output: string | undefined): boolean {
  if (!output) return false;
  return output.length > 600 || output.split("\n").length > 8;
}

// canDecide: a proposal waits for a person until it expires.
export function canDecide(p: Proposal | null, operator: boolean, now: Date): boolean {
  return !!p && operator && p.state === "waiting" && new Date(p.expires_at).getTime() > now.getTime();
}

// proposalState is what the page says of a proposal, the expiry included.
export function proposalState(p: Proposal, now: Date): ProposalState {
  if (p.state === "waiting" && new Date(p.expires_at).getTime() <= now.getTime()) return "expired";
  return p.state;
}

// endKey names how a session ended.
export function endKey(s: Session): string {
  if (s.state === "running") return "investigate.end.running";
  return "investigate.end." + (s.end_reason || s.state);
}

// evidence pairs the finding's step numbers with their commands, the ones that ran.
export function evidence(s: Session): { n: number; command: string }[] {
  const out: { n: number; command: string }[] = [];
  for (const n of s.finding?.evidence ?? []) {
    const st = s.steps.filter((x) => x.phase === "diagnosis")[n - 1];
    if (st?.ran) out.push({ n, command: st.command });
  }
  return out;
}

// classTone is the colour a class gets: only what needs someone is coloured (DESIGN.md).
export function classTone(c: CommandClass): "calm" | "warn" | "crit" {
  if (c === "never") return "crit";
  if (c === "needs_person") return "warn";
  return "calm";
}
