// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the overview's Alerts panel says beyond the alerts themselves (spec 083): a calm state that
// is true and useful, and the one contextual action of an alert's row. Kept apart from the screen
// so it is tested without a browser.
import type { Forecast } from "./forecast-data";
import type { IncidentSummary, OverviewRow } from "./overview-data";
import { noted, titleOf } from "./timeline-data";

// An incident that ended, as the incident list sends it.
export interface ResolvedIncident {
  id: number;
  root_name: string;
  resolved_at: string | null;
  resolution?: string | null;
  title?: string;
  closing?: string;
}

// lastEnded is the incident that ended most recently, in the sentence that says how it ended. What
// only informs (noted) or went into another incident ended nothing: it is there, by its title, only
// when there is nothing else.
export function lastEnded(list: ResolvedIncident[]): { id: number; says: string; at: string } | null {
  const ended = list.flatMap((i) => (i.resolved_at ? [{ ...i, resolved_at: i.resolved_at }] : [])).sort((a, b) => Date.parse(b.resolved_at) - Date.parse(a.resolved_at));
  const real = ended.find((i) => !noted(i) && i.resolution !== "merged");
  const last = real ?? ended[0];
  return last ? { id: last.id, says: (real && last.closing) || titleOf(last), at: last.resolved_at } : null;
}

// nearestForecast is the one that crosses its limit first, if any forecast exists.
export function nearestForecast(list: Forecast[]): Forecast | null {
  let best: Forecast | null = null;
  for (const f of list) {
    if (!best || Date.parse(f.crosses_at) < Date.parse(best.crosses_at)) best = f;
  }
  return best;
}

// watched counts what Epiak looks after: the hosts, and every check there is, a host's own and the
// standalone ones (the overview's rows have the hosts; its `checks` has all the checks).
export function watched(rows: OverviewRow[], checks: number | undefined): { hosts: number; checks: number } {
  const standalone = rows.filter((r) => r.kind === "check").length;
  return { hosts: rows.filter((r) => r.kind === "host").length, checks: Math.max(checks ?? 0, standalone) };
}

// checkCounter is the "checks ok" counter: how many of every check there is are up. The server says
// both numbers (`checks`, `checks_up`); an older one that does not gives only the standalone rows.
export function checkCounter(data: { checks?: number; checks_up?: number; objects: OverviewRow[] }): { up: number; all: number } {
  if (data.checks !== undefined && data.checks_up !== undefined) return { up: data.checks_up, all: data.checks };
  const rows = data.objects.filter((r) => r.kind === "check");
  return { up: rows.filter((r) => r.state === "up").length, all: rows.length };
}

// An alert's one contextual action, besides taking it or opening it: where to look first.
export type AlertAction =
  | { kind: "check"; to: string } // the check that failed
  | { kind: "host"; to: string } // the host that stopped answering
  | { kind: "chart"; to: string }; // the host whose metric went past its limit

// alertAction picks the action that fits the incident's kind from its root: a check opens the
// check, a host or its agent the host, and a threshold's series (the metric that breached) the
// host it belongs to, which opens on the charts. An incident whose object has no screen has none.
export function alertAction(i: Pick<IncidentSummary, "id" | "root">, rows: Pick<OverviewRow, "name" | "kind" | "alerts">[]): AlertAction | null {
  const root = i.root;
  if (root.startsWith("check:")) return { kind: "check", to: "/checks/" + root.slice("check:".length) };
  if (root.startsWith("host:")) return { kind: "host", to: "/hosts/" + encodeURIComponent(root.slice("host:".length)) };
  if (root.startsWith("agent:")) return { kind: "host", to: "/hosts/" + encodeURIComponent(root.slice("agent:".length)) };
  if (root.startsWith("threshold:")) {
    const host = rows.find((r) => r.kind === "host" && r.alerts?.includes(i.id));
    if (host) return { kind: "chart", to: "/hosts/" + encodeURIComponent(host.name) };
  }
  return null;
}

// How many alerts the calm facts still fit under: with more, the list fills the panel by itself.
export const CALM_UNDER = 2;

const splitOrder = ["critical", "high", "medium", "low", "info"] as const;

// severitySplit counts open incidents per severity in severity order, for the alerts panel header
// summary badge (spec 105, US2).
export function severitySplit(
  incidents: readonly Pick<IncidentSummary, "severity">[],
): { top: string; counts: { severity: string; count: number }[] } | null {
  if (incidents.length === 0) return null;
  const map = new Map<string, number>();
  for (const i of incidents) map.set(i.severity, (map.get(i.severity) ?? 0) + 1);
  const counts: { severity: string; count: number }[] = [];
  for (const sev of splitOrder) {
    const n = map.get(sev) ?? 0;
    if (n > 0) counts.push({ severity: sev, count: n });
  }
  const top = counts[0]?.severity ?? incidents[0]?.severity;
  return top && counts.length > 0 ? { top, counts } : null;
}
