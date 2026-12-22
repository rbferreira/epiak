// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Range queries for charts (research R8): the step follows the chart's width, so five years cost
// no more points than an hour; the answer says which resolution drew each part (ADR-0003).
import i18next from "i18next";
import { get } from "../api/client";

// Where the Prometheus-compatible API starts, beside the Epiak one.
const PROM = "/prometheus/api/v1";

// answerError is the error of a 200 answer that says it failed: a proxy or an older server may send
// no `error`, and the chart's error line must not be empty.
const answerError = (error?: string) => new Error(error || i18next.t("common.server_error", { status: 200 }));

// "mbit": Mbit/s in whole numbers, the unit in the chart's title, so a speed legend keeps its names
// and the range beside them fits (#277).
export type Unit = "none" | "ratio" | "percent" | "bytes" | "bytes_per_second" | "seconds" | "celsius" | "mbit";

export interface SeriesQuery {
  expr: string; // PromQL; $window is replaced by the rate window that suits the step
  label?: string; // a catalog key for the legend; else the labels that tell the series apart
  reference?: boolean; // a capacity or limit (a memory total): drawn dashed, with a value but no statistics
}

export interface RangeResult {
  x: number[]; // unix seconds
  series: { label: string; values: (number | null)[]; reference?: boolean }[];
  resolutions: string[]; // "raw", "5m", … in the order they appear
  warnings: string[];
}

// stepFor is the period divided by the drawable width, rounded up to a whole minute: one point per
// pixel at most, and never finer than the 60 s collection (ADR-0003).
export function stepFor(periodS: number, widthPx: number): number {
  const raw = periodS / Math.max(100, widthPx);
  return Math.max(60, Math.ceil(raw / 60) * 60);
}

// startFor is where the points begin so that the last one falls on `to`, the live edge: a range
// query answers at start, start + step, ... and a grid fixed to the clock would end up to a step
// before now, so a check that started a few minutes ago would have a result and no point to show.
// The grid begins at or before `from` and is a whole number of steps long.
export function startFor(from: number, to: number, step: number): number {
  return to - Math.ceil((to - from) / step) * step;
}

// windowFor is the rate window: at least 5 minutes, and at least a step, so no sample is skipped.
export function windowFor(step: number): string {
  return `${Math.max(300, step)}s`;
}

interface PromSeries {
  metric: Record<string, string>;
  values: [number, string][];
}

interface PromAnswer {
  status: string;
  data?: { resultType: string; result: PromSeries[] };
  warnings?: string[];
  error?: string;
  epiak?: { resolutions: { resolution: string }[] };
}

// legendOf names each series by the labels that differ between them, so "mountpoint=/" rather
// than the whole label set.
export function legendOf(metrics: Record<string, string>[]): string[] {
  const keys = new Set<string>();
  for (const m of metrics) for (const k of Object.keys(m)) if (k !== "__name__") keys.add(k);
  const differing = [...keys].filter((k) => new Set(metrics.map((m) => m[k] ?? "")).size > 1).sort();
  // With nothing that differs, the host names the series, as on the overview's chart of one host.
  return metrics.map((m) => differing.map((k) => m[k] ?? "").filter(Boolean).join(" ") || m.host || m.__name__ || "");
}

// merge lays the answers of several queries on one time axis, start to end by step.
export function merge(start: number, end: number, step: number, answers: { q: SeriesQuery; result: PromSeries[] }[]): RangeResult {
  const x: number[] = [];
  for (let t = start; t <= end; t += step) x.push(t);
  const index = new Map(x.map((t, i) => [t, i]));
  const series: RangeResult["series"] = [];
  for (const { q, result } of answers) {
    const names = legendOf(result.map((r) => r.metric));
    result.forEach((r, i) => {
      const values: (number | null)[] = new Array(x.length).fill(null);
      for (const [t, v] of r.values) {
        const at = index.get(t);
        const n = Number(v);
        if (at !== undefined && Number.isFinite(n)) values[at] = n;
      }
      series.push({
        label: q.label && result.length === 1 ? q.label : [q.label, names[i]].filter(Boolean).join(" "),
        values,
        ...(q.reference ? { reference: true } : {}),
      });
    });
  }
  return { x, series, resolutions: [], warnings: [] };
}

export async function queryRange(queries: SeriesQuery[], start: number, end: number, step: number, signal?: AbortSignal): Promise<RangeResult> {
  const answers = await Promise.all(
    queries.map(async (q) => {
      const params = new URLSearchParams({
        query: q.expr.replaceAll("$window", windowFor(step)),
        start: String(start),
        end: String(end),
        step: String(step),
      });
      const body = await get<PromAnswer>("/query_range?" + params, { base: PROM, signal });
      if (body.status !== "success") throw answerError(body.error);
      return { q, body };
    }),
  );
  const out = merge(start, end, step, answers.map(({ q, body }) => ({ q, result: body.data?.result ?? [] })));
  const seen = new Set<string>();
  for (const { body } of answers) {
    for (const r of body.epiak?.resolutions ?? []) {
      if (!seen.has(r.resolution)) {
        seen.add(r.resolution);
        out.resolutions.push(r.resolution);
      }
    }
    out.warnings.push(...(body.warnings ?? []));
  }
  return out;
}

export interface InstantSample {
  metric: Record<string, string>;
  value: number;
}

// queryInstant asks for one value per series, now (ADR-0010). Values that are not numbers are left
// out.
export async function queryInstant(expr: string, signal?: AbortSignal): Promise<InstantSample[]> {
  const body = await get<{ status: string; error?: string; data?: { result: { metric: Record<string, string>; value: [number, string] }[] } }>(
    "/query?" + new URLSearchParams({ query: expr }),
    { base: PROM, signal },
  );
  if (body.status !== "success") throw answerError(body.error);
  const out: InstantSample[] = [];
  for (const r of body.data?.result ?? []) {
    const n = Number(r.value[1]);
    if (Number.isFinite(n)) out.push({ metric: r.metric, value: n });
  }
  return out;
}

const iec = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];

// duration writes two minutes or more as its two largest units: 41d 3h, 5h 12m, 3m 20s (spec 031:
// an uptime is not read as 3,564,000 s).
function duration(sec: number): string {
  const units: [string, number][] = [["d", 86400], ["h", 3600], ["m", 60], ["s", 1]];
  const parts: string[] = [];
  let rest = Math.round(sec);
  for (const [u, n] of units) {
    const k = Math.floor(rest / n);
    rest -= k * n;
    if (k > 0 || parts.length > 0) parts.push(k + u);
    if (parts.length === 2) break;
  }
  return parts.join(" ");
}

// format writes a value in its unit, short enough for an axis. `more` adds decimals, so an axis whose
// neighbouring ticks round to the same text can tell them apart (axisLabels).
export function format(v: number | null | undefined, unit: Unit, lang = "en", more = 0): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return "–";
  const num = (n: number, digits = 1) => new Intl.NumberFormat(lang, { maximumFractionDigits: digits + more }).format(n);
  switch (unit) {
    case "ratio":
      return num(v * 100) + "%";
    case "percent":
      return num(v) + "%";
    case "celsius":
      return num(v) + " °C";
    case "mbit":
      return num(v, 0);
    case "bytes":
    case "bytes_per_second": {
      let n = Math.abs(v);
      let i = 0;
      while (n >= 1024 && i < iec.length - 1) {
        n /= 1024;
        i++;
      }
      return (v < 0 ? "-" : "") + num(n) + " " + iec[i] + (unit === "bytes_per_second" ? "/s" : "");
    }
    case "seconds":
      // Below 10 ms a decimal tells 1.4 from 1.6 ms, so the axis never repeats a label.
      if (Math.abs(v) >= 120) return (v < 0 ? "-" : "") + duration(Math.abs(v));
      return Math.abs(v) < 1 ? num(v * 1000, Math.abs(v) < 0.01 ? 1 : 0) + " ms" : num(v, 2) + " s";
    default:
      return num(v, 2);
  }
}

// axisLabels writes the ticks of a value axis so that no two read the same: precision is added
// until they differ ("0 / 0,01 / 0,01" becomes "0 / 0,005 / 0,01"). Zero on an axis of durations
// is a bare "0", not "0 ms" beside "4d 15h".
export function axisLabels(ticks: number[], unit: Unit, lang = "en"): string[] {
  let labels: string[] = [];
  for (let more = 0; more <= 4; more++) {
    labels = ticks.map((v) => format(v, unit, lang, more));
    if (new Set(labels).size === labels.length) break;
  }
  if (unit === "seconds" && ticks.some((v) => Math.abs(v) >= 120)) return labels.map((l, i) => (ticks[i] === 0 ? "0" : l));
  return labels;
}
