// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Incidents screen's list of resolved incidents: what the link carries, the filter and the
// order, apart from the screen so they can be tested.
import { rangePresets, type Range, type RangePreset } from "../components/RangePicker";

// The server is asked for at most this many resolved incidents; a period with more is cut.
export const RESOLVED_CAP = 1000;

export const severities = ["critical", "high", "medium", "low", "info"] as const;
export type Severity = (typeof severities)[number];

export interface IncidentsState {
  range: Range;
  search: string;
  severity: Severity | "";
  view: IncidentsView;
}

// The screen shows the resolved incidents as a list or as a timeline of events (?view=timeline).
export type IncidentsView = "list" | "timeline";

const DEFAULT: Range = { preset: "7d" };

// readIncidentsState reads the URL: ?period=30d or ?from=&to=, ?q=, ?severity=.
export function readIncidentsState(q: URLSearchParams): IncidentsState {
  const period = q.get("period");
  const from = q.get("from") ? new Date(q.get("from") as string) : null;
  const to = q.get("to") ? new Date(q.get("to") as string) : null;
  let range: Range = DEFAULT;
  if (from && !Number.isNaN(from.getTime()) && (!to || (!Number.isNaN(to.getTime()) && to > from))) range = { from, to };
  else if (rangePresets.some((p) => p.id === period)) range = { preset: period as RangePreset };
  const sev = q.get("severity");
  return {
    range,
    search: q.get("q") ?? "",
    severity: severities.includes(sev as Severity) ? (sev as Severity) : "",
    view: q.get("view") === "timeline" ? "timeline" : "list",
  };
}

export function writeIncidentsState(s: IncidentsState): URLSearchParams {
  const q = new URLSearchParams();
  if ("preset" in s.range) {
    if (s.range.preset !== "7d") q.set("period", s.range.preset);
  } else {
    q.set("from", s.range.from.toISOString());
    if (s.range.to) q.set("to", s.range.to.toISOString());
  }
  if (s.search) q.set("q", s.search);
  if (s.severity) q.set("severity", s.severity);
  if (s.view === "timeline") q.set("view", "timeline");
  return q;
}

interface Resolvable {
  id: number;
  root_name: string;
  reason: string;
  severity: string;
  resolved_at: string | null;
}

// resolvedList keeps the incidents whose name or reason holds the search text and whose severity is
// the chosen one, the latest resolved first (an incident with no resolution time last).
export function resolvedList<T extends Resolvable>(rows: T[], search: string, severity: string): T[] {
  const at = (r: T) => (r.resolved_at ? Date.parse(r.resolved_at) : -Infinity);
  return rows
    .filter((r) => matchesFilter(r, search, severity))
    .sort((a, b) => (at(a) === at(b) ? b.id - a.id : at(b) - at(a)));
}

// matchesFilter is the list's filter for one incident, so the timeline view honors the same search
// and severity.
export function matchesFilter(r: { root_name: string; reason: string; severity: string }, search: string, severity: string): boolean {
  const q = search.trim().toLowerCase();
  return (!severity || r.severity === severity) && (!q || r.root_name.toLowerCase().includes(q) || r.reason.toLowerCase().includes(q));
}
