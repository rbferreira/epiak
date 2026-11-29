// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The "All metrics" view of a host (spec 031): every metric name the host has, so nothing that was
// collected is hidden behind the few that have a chart. The names and the counts come from the
// series API, one request for the host; the current values and the sparklines from one instant
// and one range query over the whole host, so the view costs three requests however many metrics
// there are (ADR-0010).
import i18next from "i18next";

// How far back a metric must have been seen to be listed, and the sparkline's span and step.
export const seenWithinS = 86400;
export const sparkSpanS = 3600;
export const sparkStepS = 120;
// The most series asked of the API; a host with more shows the names it found and a note.
export const seriesLimit = 5000;
// A metric with at most this many series shows its values and a sparkline in its row.
export const fewSeries = 4;

// hostMatcher is the label matcher for the host's name, quoted for PromQL.
export function hostMatcher(host: string): string {
  return `host="${host.replaceAll("\\", "\\\\").replaceAll('"', '\\"')}"`;
}

export type Labels = Record<string, string>;

export interface MetricRow {
  name: string;
  series: number;
  labels: Labels[]; // each series' labels, without the name and the host
}

export interface Family {
  family: string;
  rows: MetricRow[];
  series: number;
}

// familyOf is the group a metric name belongs to: node_exporter and windows_exporter names by their
// first two words (node_disk, windows_logical), the rest by the first (epiak, pve, coolify).
export function familyOf(name: string): string {
  const parts = name.split("_");
  if ((parts[0] === "node" || parts[0] === "windows") && parts.length > 2) return parts.slice(0, 2).join("_");
  return parts[0] ?? name;
}

// groupMetrics counts a host's series per metric name and groups the names by family; both are in
// name order.
export function groupMetrics(series: Labels[]): Family[] {
  const byName = new Map<string, MetricRow>();
  for (const s of series) {
    const name = s.__name__;
    if (!name) continue;
    let row = byName.get(name);
    if (!row) {
      row = { name, series: 0, labels: [] };
      byName.set(name, row);
    }
    row.series++;
    const rest: Labels = {};
    for (const [k, v] of Object.entries(s)) if (k !== "__name__" && k !== "host") rest[k] = v;
    row.labels.push(rest);
  }
  const byFamily = new Map<string, Family>();
  for (const row of byName.values()) {
    const key = familyOf(row.name);
    let f = byFamily.get(key);
    if (!f) {
      f = { family: key, rows: [], series: 0 };
      byFamily.set(key, f);
    }
    f.rows.push(row);
    f.series += row.series;
  }
  const out = [...byFamily.values()];
  for (const f of out) f.rows.sort((a, b) => a.name.localeCompare(b.name));
  return out.sort((a, b) => a.family.localeCompare(b.family));
}

// filterFamilies keeps the metrics whose name contains the text, and the families left with some.
export function filterFamilies(families: Family[], text: string): Family[] {
  const q = text.trim().toLowerCase();
  if (!q) return families;
  return families
    .map((f) => {
      const rows = f.rows.filter((r) => r.name.toLowerCase().includes(q));
      return { family: f.family, rows, series: rows.reduce((n, r) => n + r.series, 0) };
    })
    .filter((f) => f.rows.length > 0);
}

// exploreHref opens the metric of the host in Explore with the query ready.
export function exploreHref(host: string, name: string): string {
  return "/explore?" + new URLSearchParams({ query: `${name}{${hostMatcher(host)}}` });
}

// A metric that only grows (a counter) is drawn by how fast it grows: a flat rise says nothing.
export function isCounter(name: string): boolean {
  return /_total$/.test(name);
}

// perStep turns a counter's samples into what it grew per step; a reset or a gap is a break.
export function perStep(values: (number | null)[]): (number | null)[] {
  return values.map((v, i) => {
    const before = i > 0 ? values[i - 1] : null;
    if (v === null || before === null || before === undefined || v < before) return null;
    return v - before;
  });
}

// sparkPath is the SVG path of a line through the values in a w by h box, with the gaps left as
// breaks; "" when there is nothing to draw. A flat line sits in the middle.
export function sparkPath(values: (number | null)[], w: number, h: number): string {
  const nums = values.filter((v): v is number => v !== null);
  if (nums.length === 0) return "";
  const lo = Math.min(...nums);
  const hi = Math.max(...nums);
  const x = (i: number) => (values.length > 1 ? (i / (values.length - 1)) * w : w / 2);
  const y = (v: number) => (hi === lo ? h / 2 : h - ((v - lo) / (hi - lo)) * h);
  let d = "";
  let pen = false;
  values.forEach((v, i) => {
    if (v === null) {
      pen = false;
      return;
    }
    d += `${pen ? "L" : "M"}${x(i).toFixed(1)} ${y(v).toFixed(1)}`;
    pen = true;
  });
  return d;
}

// formatValue writes a number short, in the language's digits, without a unit: the metric's own
// unit is not known to the view.
export function formatValue(v: number, lang = "en"): string {
  const a = Math.abs(v);
  if (a !== 0 && (a >= 1e12 || a < 1e-3)) return new Intl.NumberFormat(lang, { notation: "scientific", maximumFractionDigits: 2 }).format(v);
  return new Intl.NumberFormat(lang, { maximumSignificantDigits: 4 }).format(v);
}

export interface Sample {
  labels: Labels; // with __name__
  value?: number; // the instant answer
  points?: (number | null)[]; // the range answer, one per step
}

async function prom<T>(path: string, params: URLSearchParams, signal?: AbortSignal): Promise<T> {
  const res = await fetch("/prometheus/api/v1" + path + "?" + params, {
    credentials: "same-origin",
    headers: { Accept: "application/json", "Accept-Language": i18next.language || "en" },
    signal,
  });
  const body = (await res.json()) as { status: string; error?: string; data: T };
  if (!res.ok || body.status !== "success") throw new Error(body.error ?? res.statusText);
  return body.data;
}

// fetchCatalog lists the series the host has had in the last day.
export async function fetchCatalog(host: string, signal?: AbortSignal): Promise<Labels[]> {
  const end = Math.floor(Date.now() / 1000);
  const params = new URLSearchParams({ start: String(end - seenWithinS), end: String(end), limit: String(seriesLimit) });
  params.append("match[]", `{${hostMatcher(host)}}`);
  return prom<Labels[]>("/series", params, signal);
}

// fetchNow is the last value of every series of the host.
export async function fetchNow(host: string, signal?: AbortSignal): Promise<Sample[]> {
  const data = await prom<{ result: { metric: Labels; value: [number, string] }[] }>("/query", new URLSearchParams({ query: `{${hostMatcher(host)}}` }), signal);
  return data.result.map((r) => ({ labels: r.metric, value: Number(r.value[1]) })).filter((s) => Number.isFinite(s.value));
}

// fetchSparks is the last hour of every series of the host, one value per step.
export async function fetchSparks(host: string, signal?: AbortSignal): Promise<Sample[]> {
  const end = Math.floor(Date.now() / 1000);
  const start = end - sparkSpanS;
  const data = await prom<{ result: { metric: Labels; values: [number, string][] }[] }>(
    "/query_range",
    new URLSearchParams({ query: `{${hostMatcher(host)}}`, start: String(start), end: String(end), step: String(sparkStepS) }),
    signal,
  );
  const n = Math.floor((end - start) / sparkStepS) + 1;
  return data.result.map((r) => {
    const points: (number | null)[] = new Array(n).fill(null);
    for (const [t, v] of r.values) {
      const i = Math.round((t - start) / sparkStepS);
      const x = Number(v);
      if (i >= 0 && i < n && Number.isFinite(x)) points[i] = x;
    }
    return { labels: r.metric, points };
  });
}

// seriesKey identifies a series by its labels, to match the instant and range answers.
export function seriesKey(labels: Labels): string {
  return Object.keys(labels)
    .sort()
    .map((k) => `${k}=${labels[k]}`)
    .join(",");
}
