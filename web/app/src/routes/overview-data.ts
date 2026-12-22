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
  restart_kind?: string; // state "restarting" only: how the machine left (reboot, poweroff...), spec 116
}

export interface Overview {
  counts: Record<string, number>;
  checks?: number; // every check there is, a host's own among them
  checks_up?: number; // how many of them are up now
  incidents: IncidentSummary[];
  objects: OverviewRow[];
}

// SEEN_STAYS_MS is how long an info incident someone has seen stays among the active alerts, counted
// from its acknowledged_at (spec 117, FR-003): it does not vanish under the finger.
export const SEEN_STAYS_MS = 60_000;

type Seeable = Pick<IncidentSummary, "severity" | "acknowledged_by" | "acknowledged_at">;

// leavesAt is the moment (ms) a seen info incident leaves the active alerts, or null for any other
// incident. One seen with no time counts as seen long ago.
export function leavesAt(i: Seeable): number | null {
  if (i.severity !== "info" || !i.acknowledged_by) return null;
  return i.acknowledged_at ? Date.parse(i.acknowledged_at) + SEEN_STAYS_MS : 0;
}

// activeAlerts is what the overview's alerts, their counts and the panel list at the time now (ms):
// the open incidents less the info ones seen SEEN_STAYS_MS ago or more.
export function activeAlerts<T extends Seeable>(incidents: T[], now: number): T[] {
  return incidents.filter((i) => {
    const at = leavesAt(i);
    return at === null || now < at;
  });
}

// nextLeave is the earliest moment after now when an info incident of the list leaves the active
// alerts, or null when none is waiting to.
export function nextLeave(incidents: Seeable[], now: number): number | null {
  let next: number | null = null;
  for (const i of incidents) {
    const at = leavesAt(i);
    if (at !== null && at > now && (next === null || at < next)) next = at;
  }
  return next;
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
    case "restarting": // spec 116: nobody has to act, as in maintenance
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
export function allWell(o: Overview, now: number = Date.now()): boolean {
  return activeAlerts(o.incidents, now).length === 0 && !o.counts.down && !o.counts.impacted;
}

// href is the screen of a row; a target with no host has none until spec 006.
export function href(r: OverviewRow): string | null {
  if (r.kind === "host") return "/hosts/" + encodeURIComponent(r.name);
  if (r.kind === "check") return "/checks/" + r.key.slice("check:".length);
  return null;
}
