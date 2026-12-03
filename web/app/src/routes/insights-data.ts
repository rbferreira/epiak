// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The data of the Insights screen (spec 008): the API's report, the screen's state in its link,
// and the small conversions the screen shows. Nothing here computes a figure: the server does.

export interface Figure {
  value: number | null;
  previous: number | null;
}

export interface Duration {
  mean_s: number | null;
  median_s: number | null;
  p90_s: number | null;
  count: number;
  previous_mean_s: number | null;
}

export interface ObjectRow {
  object: string;
  name: string;
  incidents: number;
  down_s: number;
  recover_mean_s: number | null;
  between_mean_s: number | null;
  fix_did_not_hold: number | null;
  last_opened_at: string;
  open_now: boolean;
  removed: boolean;
}

export interface LabelRow {
  value: string | null;
  incidents: number;
  down_s: number;
  recover_mean_s: number | null;
  between_mean_s: number | null;
  fix_did_not_hold: number | null;
  open_now: number;
}

export interface Report {
  range: { from: string; to: string; previous_from: string | null; clamped_from: string | null; granularity: "hour" | "day"; tz: string; filtered: boolean };
  overview: {
    opened: Figure;
    resolved: Figure;
    open_now: number;
    series: { bucket: string; opened: number; resolved: number; previous_opened: number | null }[];
    by_hour: number[];
    by_weekday: number[];
    by_weekday_hour: number[][];
    by_severity: { severity: string; count: number }[];
    top_objects: { object: string; name: string; count: number }[];
    top_labels: { label: string; count: number }[];
    noise: Record<"impacts_joined" | "unstable_changes" | "unstable_incidents" | "short_failures" | "micro_outage_incidents" | "maintenance_silenced" | "messages_sent", Figure>;
  };
  reliability: {
    recover: Duration;
    take: Duration;
    take_by_severity: { severity: string; take: Duration; taken_share: Figure }[];
    between_failures: Duration;
    fix_did_not_hold: Figure & { failed: number; resolved: number };
    taken_share: Figure & { taken: number; notified: number };
    per_day: Figure;
    trend: { bucket: string; recover_mean_s: number | null; take_mean_s: number | null }[];
  };
  by_object: ObjectRow[];
  label_keys: string[];
  by_label?: { key: string; carrying_share: number | null; rows: LabelRow[]; series: { bucket: string; counts: Record<string, number> }[] };
  probable_cause?: { rules: HitRate; model: HitRate }; // spec 010
  promql?: HitRate; // spec 072: queries written from a question, rated in Explore
}

// HitRate is how often the probable cause was rated right (spec 010, FR-021).
export interface HitRate {
  rated: number;
  right: number;
  unrated: number;
}

// hitShare is the right share of the rated causes, null when none was rated.
export const hitShare = (h: HitRate): number | null => (h.rated > 0 ? h.right / h.rated : null);

export const tabs = ["overview", "reliability", "objects", "labels"] as const;
export type Tab = (typeof tabs)[number];

export const periods = ["1d", "7d", "30d", "90d", "365d"] as const;
export type Period = (typeof periods)[number];
const periodS: Record<Period, number> = { "1d": 86_400, "7d": 7 * 86_400, "30d": 30 * 86_400, "90d": 90 * 86_400, "365d": 365 * 86_400 };

// State is everything the link carries (FR-014): the period, the tab, the filter, the label key.
export interface State {
  period: Period | null; // null: from and to
  from: Date | null;
  to: Date | null;
  tab: Tab;
  search: string;
  label: string;
  key: string;
}

export function readState(q: URLSearchParams): State {
  const p = q.get("period");
  const from = q.get("from") ? new Date(q.get("from") as string) : null;
  const to = q.get("to") ? new Date(q.get("to") as string) : null;
  const custom = from && to && !Number.isNaN(from.getTime()) && !Number.isNaN(to.getTime()) && to > from;
  const tab = q.get("tab");
  return {
    period: custom ? null : periods.includes(p as Period) ? (p as Period) : "30d",
    from: custom ? from : null,
    to: custom ? to : null,
    tab: tabs.includes(tab as Tab) ? (tab as Tab) : "overview",
    search: q.get("q") ?? "",
    label: q.get("label") ?? "",
    key: q.get("key") ?? "",
  };
}

export function writeState(s: State): URLSearchParams {
  const q = new URLSearchParams();
  if (s.period) {
    if (s.period !== "30d") q.set("period", s.period);
  } else if (s.from && s.to) {
    q.set("from", s.from.toISOString());
    q.set("to", s.to.toISOString());
  }
  if (s.tab !== "overview") q.set("tab", s.tab);
  if (s.search) q.set("q", s.search);
  if (s.label) q.set("label", s.label);
  if (s.key) q.set("key", s.key);
  return q;
}

// bounds is the period's start and end; a preset ends now, rounded up to the next minute so that
// a screen left open asks the same question for a minute, and an incident opened seconds ago is
// already in the period that "open now" counts it in.
export function bounds(s: State, now: number): [Date, Date] {
  if (!s.period && s.from && s.to) return [s.from, s.to];
  const to = (Math.floor(now / 60_000) + 1) * 60_000;
  return [new Date(to - periodS[s.period ?? "30d"] * 1000), new Date(to)];
}

// request is the API path for a state; tz is "utc" or the browser's zone (research R4).
export function request(s: State, now: number, tz: string): string {
  const [from, to] = bounds(s, now);
  const q = new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), tz });
  if (s.search) q.set("search", s.search);
  if (s.label) q.set("label", s.label);
  if (s.key) q.set("label_key", s.key);
  return "/insights?" + q;
}

// change compares a value with its previous one: the direction and the size, in percent; null
// when there is nothing to compare with.
export function change(value: number | null, previous: number | null): { dir: "up" | "down" | "same"; pct: number | null } | null {
  if (value === null || previous === null) return null;
  if (value === previous) return { dir: "same", pct: 0 };
  return { dir: value > previous ? "up" : "down", pct: previous === 0 ? null : Math.round((Math.abs(value - previous) / previous) * 100) };
}

// dur writes seconds the way a person reads them: 45 s, 12 min, 3 h 5 min, 2 d 4 h.
export function dur(s: number | null): string {
  if (s === null) return "—";
  if (s < 60) return `${Math.round(s)} s`;
  const m = Math.round(s / 60);
  const d = Math.floor(m / 1440);
  const h = Math.floor((m % 1440) / 60);
  const min = m % 60;
  if (d > 0) return h > 0 ? `${d} d ${h} h` : `${d} d`;
  if (h > 0) return min > 0 ? `${h} h ${min} min` : `${h} h`;
  return `${min} min`;
}

export const share = (v: number | null, lang: string) => (v === null ? "—" : new Intl.NumberFormat(lang, { style: "percent", maximumFractionDigits: 0 }).format(v));

const cell = (v: string | number | null) => {
  const s = v === null ? "" : String(v);
  return /[",\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
};

const lines = (head: string[], rows: (string | number | null)[][]) => [head, ...rows].map((r) => r.map(cell).join(",")).join("\n") + "\n";

// objectsCsv and labelsCsv write the tables with the API's numbers unchanged: seconds and ratios.
export function objectsCsv(rows: ObjectRow[]): string {
  return lines(
    ["object", "name", "incidents", "down_s", "recover_mean_s", "between_mean_s", "fix_did_not_hold", "last_opened_at", "open_now", "removed"],
    rows.map((r) => [r.object, r.name, r.incidents, r.down_s, r.recover_mean_s, r.between_mean_s, r.fix_did_not_hold, r.last_opened_at, String(r.open_now), String(r.removed)]),
  );
}

export function labelsCsv(key: string, rows: LabelRow[]): string {
  return lines(
    [key, "incidents", "down_s", "recover_mean_s", "between_mean_s", "fix_did_not_hold", "open_now"],
    rows.map((r) => [r.value, r.incidents, r.down_s, r.recover_mean_s, r.between_mean_s, r.fix_did_not_hold, r.open_now]),
  );
}

export type ObjectKind = "host" | "check" | "agent" | "container" | "port" | "threshold" | "epiak" | "other";

// objectDisplay normalises an object entry from /insights so every row in "Objects with most
// incidents" shows the object's short name and its kind beside it, never a full incident sentence
// (DESIGN.md §4 Charts, "Ranked list").
// bare drops the punctuation a sentence left on a name ("docker1." at its end).
const bare = (name: string) => name.replace(/[.,;:)]+$/, "");

export function objectDisplay(object: string, name: string): { label: string; kind: ObjectKind } {
  const colon = object.indexOf(":");
  const prefix = colon > 0 ? object.slice(0, colon) : "";
  const id = colon > 0 ? object.slice(colon + 1) : object;
  const trimmed = name.trim();

  if (prefix === "host") return { label: id || trimmed, kind: "host" };
  if (prefix === "agent") return { label: id || trimmed, kind: "agent" };
  if (prefix === "container") return { label: id || trimmed, kind: "container" };
  if (prefix === "port") return { label: id || trimmed, kind: "port" };
  if (prefix === "check") {
    return { label: trimmed || id.split("/")[0] || object, kind: "check" };
  }
  if (prefix === "epiak") {
    return { label: id.replace(/^channel\//, "") || trimmed || object, kind: "epiak" };
  }

  // Threshold incidents often arrive with a translated incident title as `name`
  // (e.g. "O contêiner report-builder no host docker1 foi encerrado por falta de memória").
  const containerPt = /^(?:o\s+)?cont[eê]iner\s+(\S+)\s+(?:no|em)\s+host\s+(\S+)/i.exec(trimmed);
  if (containerPt?.[1] && containerPt[2]) {
    return { label: `${bare(containerPt[2])}/${bare(containerPt[1])}`, kind: "container" };
  }
  const containerEn = /^(?:the\s+)?container\s+(\S+)\s+on\s+(?:the\s+)?host\s+(\S+)/i.exec(trimmed);
  if (containerEn?.[1] && containerEn[2]) {
    return { label: `${bare(containerEn[2])}/${bare(containerEn[1])}`, kind: "container" };
  }
  const serviceEn = /^the\s+(\S+)\s+service\b.*?\bon\s+(?:the\s+)?host\s+(\S+)/i.exec(trimmed);
  if (serviceEn?.[1] && serviceEn[2]) {
    return { label: `${bare(serviceEn[2])}/${bare(serviceEn[1])}`, kind: "threshold" };
  }
  const servicePt = /^o\s+servi[cç]o\s+(\S+)\b.*?\bno\s+host\s+(\S+)/i.exec(trimmed);
  if (servicePt?.[1] && servicePt[2]) {
    return { label: `${bare(servicePt[2])}/${bare(servicePt[1])}`, kind: "threshold" };
  }
  if (trimmed.startsWith("@")) {
    const parts = trimmed.slice(1).split("|").filter(Boolean);
    if (parts.length >= 3) return { label: `${parts[1]}/${parts[2]}`, kind: "threshold" };
    if (parts[1]) return { label: parts[1], kind: "threshold" };
  }
  const onHost = /\b(?:on\s+(?:the\s+)?host|no\s+host)\s+([^\s.,:;]+)/i.exec(trimmed);
  if (prefix === "threshold" && onHost?.[1]) {
    return { label: onHost[1], kind: "threshold" };
  }

  return {
    label: trimmed || id || object,
    kind: prefix === "threshold" ? "threshold" : "other",
  };
}

// objectLink is the page of an object, or null for objects without one (removed, Epiak's own).
export function objectLink(key: string, removed: boolean): string | null {
  if (removed) return null;
  const [kind, id = ""] = key.split(":", 2) as [string, string?];
  const base = id.split("/")[0] ?? "";
  if (kind === "host" || kind === "agent") return `/hosts/${encodeURIComponent(base)}`;
  if (kind === "check") return `/checks/${base}`;
  if (kind === "container") {
    const slash = id.indexOf("/");
    if (slash > 0 && slash < id.length - 1) {
      return `/hosts/${encodeURIComponent(id.slice(0, slash))}/containers/${encodeURIComponent(id.slice(slash + 1))}`;
    }
  }
  return null;
}

export type SortKey = "name" | "incidents" | "down_s" | "recover_mean_s" | "between_mean_s" | "fix_did_not_hold";

// sorted orders rows by a column; nulls always last, ties by name.
export function sorted<T extends { incidents: number }>(rows: T[], key: SortKey, desc: boolean, name: (r: T) => string): T[] {
  const val = (r: T): number | string | null => (key === "name" ? name(r) : ((r as unknown as Record<string, number | null>)[key] ?? null));
  return [...rows].sort((a, b) => {
    const x = val(a);
    const y = val(b);
    if (x === null && y === null) return name(a).localeCompare(name(b));
    if (x === null) return 1;
    if (y === null) return -1;
    const c = typeof x === "string" ? x.localeCompare(y as string) : (x as number) - (y as number);
    return (desc ? -c : c) || name(a).localeCompare(name(b));
  });
}
