// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The overview's data and its ordering (research R5): the server sends every row, the browser
// filters and orders them.

export interface IncidentSummary {
  id: number;
  root: string;
  root_name: string;
  title?: string; // the situation as a sentence (MESSAGES.md)
  part?: string; // a host row's short name of a limit
  severity: string;
  state: string;
  reason: string;
  maintenance: boolean;
  impacted_count: number;
  acknowledged_by: string | null;
  acknowledged_at?: string | null;
  opened_at: string;
  cause?: string; // the first sentence of its probable cause, when it has one (spec 083)
}

export interface OverviewRow {
  key: string;
  name: string;
  kind: "host" | "check" | "target";
  state: string;
  since?: string;
  labels?: Record<string, string>;
  incident?: number;
  problems: number;
  has_host_check?: boolean; // hosts only: false when there is no host check to ask availability of
  below_plan?: boolean; // checks only: a speed check down because it measured less than its plan (#276)
  alerts?: number[]; // hosts only: open incidents on its threshold series, such as its swap (spec 078)
}

export interface Overview {
  counts: Record<string, number>;
  checks?: number; // every check there is, a host's own among them
  checks_up?: number; // how many of them are up now
  incidents: IncidentSummary[];
  objects: OverviewRow[];
}

// rank puts problems first: down, impacted, a host up with failing parts, unknown; then what is up,
// then maintenance (it waits for someone, nobody has to look at it now: spec 078) and, last, what is
// disabled.
export function rank(r: OverviewRow): number {
  switch (r.state) {
    case "down":
      return 0;
    case "impacted":
      return 1;
    case "unknown":
      return 3;
    case "maintenance":
      return 5;
    case "disabled":
      return 6; // listed, but nobody has to look at it
    default:
      return r.problems > 0 ? 2 : 4;
  }
}

export function ordered(rows: OverviewRow[]): OverviewRow[] {
  return [...rows].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

// labelChoices lists every "key=value" of the rows' labels, sorted, for the filter.
export function labelChoices(rows: OverviewRow[]): string[] {
  const out = new Set<string>();
  for (const r of rows) for (const [k, v] of Object.entries(r.labels ?? {})) out.add(`${k}=${v}`);
  return [...out].sort();
}

// filtered keeps the rows whose name contains the search text, and that carry the label, if any.
export function filtered(rows: OverviewRow[], search: string, label: string): OverviewRow[] {
  const q = search.trim().toLowerCase();
  const [lk, lv] = label ? [label.slice(0, label.indexOf("=")), label.slice(label.indexOf("=") + 1)] : ["", ""];
  return rows.filter(
    (r) => (!q || r.name.toLowerCase().includes(q)) && (!label || (r.labels ?? {})[lk] === lv),
  );
}

// allWell is the first thing the overview says (FR-009): nothing down, nothing impacted, no
// open incident.
export function allWell(o: Overview): boolean {
  return o.incidents.length === 0 && !o.counts.down && !o.counts.impacted;
}

// href is the screen of a row; a target with no host has none until spec 006.
export function href(r: OverviewRow): string | null {
  if (r.kind === "host") return "/hosts/" + encodeURIComponent(r.name);
  if (r.kind === "check") return "/checks/" + r.key.slice("check:".length);
  return null;
}
