// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Incidents screen's views and lists: what the link carries, what each view shows, the filter
// and the order, apart from the screen so they can be tested.
import { rangePresets, type Range, type RangePreset } from "../components/RangePicker";
import { bySeverity } from "../components/Status";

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

// The list's views are the counters on top (spec 105, DESIGN.md §4 "Pages"): what is open, what is
// open and nobody took, what was resolved in the period, and both. The timeline of events
// (?view=timeline) is the page's other shape.
export const listViews = ["open", "nobody", "resolved", "all"] as const;
export type ListView = (typeof listViews)[number];
export type IncidentsView = ListView | "timeline";

const DEFAULT: Range = { preset: "7d" };

// readIncidentsState reads the URL: ?period=30d or ?from=&to=, ?q=, ?severity=, ?view= (Open
// unless named; the old ?state=all, which listed both, is All).
export function readIncidentsState(q: URLSearchParams): IncidentsState {
  const period = q.get("period");
  const from = q.get("from") ? new Date(q.get("from") as string) : null;
  const to = q.get("to") ? new Date(q.get("to") as string) : null;
  let range: Range = DEFAULT;
  if (from && !Number.isNaN(from.getTime()) && (!to || (!Number.isNaN(to.getTime()) && to > from))) range = { from, to };
  else if (rangePresets.some((p) => p.id === period)) range = { preset: period as RangePreset };
  const sev = q.get("severity");
  const view = q.get("view");
  return {
    range,
    search: q.get("q") ?? "",
    severity: severities.includes(sev as Severity) ? (sev as Severity) : "",
    // "list" was the page before it had views: open and resolved together, which is All now.
    view: view === "timeline" || listViews.includes(view as ListView) ? (view as IncidentsView) : view === "list" || q.get("state") === "all" ? "all" : "open",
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
  if (s.view !== "open") q.set("view", s.view);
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

interface Openable {
  id: number;
  root_name: string;
  reason: string;
  severity: string;
  opened_at: string;
  acknowledged_by: string | null;
}

// viewCounts is the number on each view's counter: the open incidents, those nobody took, those
// resolved in the period, and both. The counters count everything; the search and the severity
// narrow only the list under them.
export function viewCounts(open: Pick<Openable, "acknowledged_by">[], resolved: unknown[]): Record<ListView, number> {
  return {
    open: open.length,
    nobody: open.filter((i) => !i.acknowledged_by).length,
    resolved: resolved.length,
    all: open.length + resolved.length,
  };
}

// inView picks what a view shows from the open and the resolved incidents, the search and the
// severity applied to both: the open ones most severe first then oldest first, the resolved ones
// latest first. A list the view does not show is null.
export function inView<O extends Openable, R extends Resolvable>(
  view: ListView,
  open: O[],
  resolved: R[],
  search: string,
  severity: string,
): { open: O[] | null; resolved: R[] | null } {
  const opened = (rows: O[]) => rows.filter((r) => matchesFilter(r, search, severity)).sort(bySeverity);
  return {
    open: view === "resolved" ? null : opened(view === "nobody" ? open.filter((i) => !i.acknowledged_by) : open),
    resolved: view === "resolved" || view === "all" ? resolvedList(resolved, search, severity) : null,
  };
}

// matchesFilter is the list's filter for one incident, so the timeline view honors the same search
// and severity.
export function matchesFilter(r: { root_name: string; reason: string; severity: string }, search: string, severity: string): boolean {
  const q = search.trim().toLowerCase();
  return (!severity || r.severity === severity) && (!q || r.root_name.toLowerCase().includes(q) || r.reason.toLowerCase().includes(q));
}

// resolvedDetail is the supporting sentence under a resolved incident's title: drops the detail
// when it only repeats the title, and strips a repeated subject prefix shared with the title
// ("A checagem https de proxy1 voltou a passar" -> "voltou a passar").
export function resolvedDetail(i: { title?: string; root_name: string; closing?: string; reason?: string }): string | null {
  const title = (i.title || i.root_name).trim();
  const detail = (i.closing || i.reason || "").trim();
  if (!detail || detail.toLowerCase() === title.toLowerCase()) return null;
  if (i.closing) {
    const tw = title.split(/\s+/);
    const dw = detail.split(/\s+/);
    let shared = 0;
    while (shared < tw.length && shared < dw.length && tw[shared]?.toLowerCase() === dw[shared]?.toLowerCase()) {
      shared++;
    }
    const prefix = dw.slice(0, shared).join(" ");
    if (shared >= 2 || (shared === 1 && i.root_name && prefix.toLowerCase() === i.root_name.trim().toLowerCase())) {
      const rest = dw.slice(shared).join(" ").replace(/^[:·–—-]\s*/, "").trim();
      return rest || null;
    }
  }
  return detail;
}
