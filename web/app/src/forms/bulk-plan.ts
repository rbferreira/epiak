// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the server says a bulk change would do (spec 017). The browser does not work it out: it
// shows the server's plan, which is the plan the change then carries out.

export type BulkAction = "disable" | "enable" | "remove";

export interface BulkTakes {
  checks?: string[];
  dependents?: string[];
  incidents?: { id: number; name: string }[];
  agent?: boolean;
  windows?: number;
  knowledge?: number;
}

export interface BulkItem {
  object: string;
  kind: string;
  name: string;
  status: "apply" | "skip";
  reason?: string;
  takes: BulkTakes;
}

export interface BulkPlan {
  action: BulkAction;
  dry_run: boolean;
  applied: boolean;
  items: BulkItem[];
  apply: number;
  skip: number;
}

type T = (key: string, opts?: Record<string, unknown>) => string;

// split separates what will be done from what is skipped, in the server's order.
export function split(plan: BulkPlan): { apply: BulkItem[]; skip: BulkItem[] } {
  return { apply: plan.items.filter((i) => i.status === "apply"), skip: plan.items.filter((i) => i.status === "skip") };
}

// lines are what an action takes with one object, one sentence each, nothing when it takes nothing
// beyond the object itself. Disabling or enabling a host is the host's own switch (spec 020): the
// same one its page has, and its checks keep their own setting.
export function lines(action: BulkAction, takes: BulkTakes, t: T, kind?: string): string[] {
  const out: string[] = [];
  if (kind === "host" && action === "disable") out.push(t("bulk.takes.host_off"));
  if (kind === "host" && action === "enable") out.push(t("bulk.takes.host_on"));
  const checks = takes.checks ?? [];
  if (checks.length > 0 && action === "remove") out.push(t("bulk.takes.checks_removed", { count: checks.length, names: checks.join(", ") }));
  const dependents = takes.dependents ?? [];
  if (dependents.length > 0) out.push(t("bulk.takes.dependents", { count: dependents.length, names: dependents.join(", ") }));
  for (const i of takes.incidents ?? []) out.push(t("bulk.takes.incident", { id: i.id, name: i.name }));
  if (takes.agent) out.push(t("bulk.takes.agent"));
  if (takes.windows) out.push(t("bulk.takes.windows", { count: takes.windows }));
  if (takes.knowledge) out.push(t("bulk.takes.knowledge", { count: takes.knowledge }));
  return out;
}
