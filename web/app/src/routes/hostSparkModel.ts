// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The small CPU line on a host's row (spec 083): the last hour of CPU of every host that shows on
// the page, from one range query for all of them, drawn as one SVG path. Kept apart from the screen
// so it is tested without a browser.
import i18next from "i18next";
import { cpuOf } from "./host-metrics";

export const SPARK_RANGE_S = 3600; // the last hour
export const SPARK_STEP_S = 180; // 21 points
export const SPARK_W = 60; // the drawing's own units; the SVG stretches to the column
export const SPARK_H = 14;

// SPARK_MAX is how many hosts one query names, however many the list has been opened to.
export const SPARK_MAX = 200;

// sparkHosts names the hosts a query is made for: the first SPARK_MAX of those given (in the order
// of the list, so the rows on top are the ones that draw), sorted so the same set is the same key.
export function sparkHosts(names: string[]): string[] {
  return names.slice(0, SPARK_MAX).sort();
}

// sparkQuery asks for the CPU of the named hosts, in whole percents (shorter to send), one series
// per host.
export function sparkQuery(hosts: string[]): string {
  return `round((${cpuOf(hosts).replaceAll("$window", "300s")}), 1)`;
}

interface PromMatrix {
  status: string;
  error?: string;
  data?: { result: { metric: Record<string, string>; values: [number, string][] }[] };
}

// sparksFrom lays an answer out per host: the values on the step grid from start to end, null where
// a point is missing. A host with fewer than two points has no line.
export function sparksFrom(body: PromMatrix, start: number, end: number, step: number): Map<string, (number | null)[]> {
  const slots = Math.floor((end - start) / step) + 1;
  const out = new Map<string, (number | null)[]>();
  for (const r of body.data?.result ?? []) {
    const host = r.metric.host;
    if (!host) continue;
    const values: (number | null)[] = new Array(slots).fill(null);
    let n = 0;
    for (const [t, v] of r.values) {
      const at = Math.round((t - start) / step);
      const x = Number(v);
      if (at >= 0 && at < slots && Number.isFinite(x)) {
        values[at] = Math.min(100, Math.max(0, x));
        n++;
      }
    }
    if (n >= 2) out.set(host, values);
  }
  return out;
}

// SPARK_MIN_SPAN is the fewest points of a share the line's height stands for: a host that sits at
// 8% draws a quiet line in the middle, not a ruler-flat one, and a host that swings 5 to 70% fills
// the height. The meter above the line says where on the whole 0 to 100 it is.
export const SPARK_MIN_SPAN = 20;

// sparkRange is the scale of a line: the values' own range, never narrower than SPARK_MIN_SPAN and
// kept inside 0 to 100.
export function sparkRange(values: (number | null)[]): [number, number] {
  const real = values.filter((v): v is number => v !== null);
  if (real.length === 0) return [0, 100];
  let lo = Math.min(...real);
  let hi = Math.max(...real);
  if (hi - lo < SPARK_MIN_SPAN) {
    const mid = (lo + hi) / 2;
    lo = mid - SPARK_MIN_SPAN / 2;
    hi = mid + SPARK_MIN_SPAN / 2;
  }
  if (lo < 0) {
    hi -= lo;
    lo = 0;
  }
  if (hi > 100) {
    lo -= hi - 100;
    hi = 100;
  }
  return [Math.max(0, lo), hi];
}

export interface Spark {
  path: string;
  last: { x: number; y: number } | null; // the newest point, the one "now" is drawn on
}

// sparkShape draws values as a polyline in a w by h box, scaled to their own range (sparkRange). A
// missing point breaks the line; with nothing to draw the path is "".
export function sparkShape(values: (number | null)[], w = SPARK_W, h = SPARK_H): Spark {
  if (values.length < 2) return { path: "", last: null };
  const pad = 2; // so the stroke and the dot are not cut at the edges
  const [lo, hi] = sparkRange(values);
  const dx = w / (values.length - 1);
  let d = "";
  let pen = false;
  let last: Spark["last"] = null;
  values.forEach((v, i) => {
    if (v === null) {
      pen = false;
      return;
    }
    const x = i * dx;
    const y = h - pad - ((v - lo) / (hi - lo)) * (h - 2 * pad);
    d += `${pen ? "L" : "M"}${x.toFixed(1)} ${y.toFixed(1)}`;
    pen = true;
    last = { x, y };
  });
  return { path: d, last };
}

// sparkPath is the path alone.
export const sparkPath = (values: (number | null)[], w = SPARK_W, h = SPARK_H): string => sparkShape(values, w, h).path;

// cpuSeverity is the severity of an open incident about the host's CPU, if any: its colour is the
// one thing that tints the line. An incident is about CPU when its name says so.
export function cpuSeverity(incidents: { root_name: string; severity: string }[]): string | undefined {
  const order = ["critical", "high", "medium", "low"];
  let best: string | undefined;
  for (const i of incidents) {
    if (!/\bcpu\b/i.test(i.root_name)) continue;
    if (best === undefined || order.indexOf(i.severity) < order.indexOf(best)) best = i.severity;
  }
  return best;
}

// fetchSparks asks for the last hour of CPU of the named hosts with one request. It is a POST (the
// query API takes it, and needs no token for it) because a page of hosts is a long query.
export async function fetchSparks(hosts: string[], nowMs: number, signal?: AbortSignal): Promise<Map<string, (number | null)[]>> {
  if (hosts.length === 0) return new Map();
  const end = Math.floor(nowMs / 1000 / SPARK_STEP_S) * SPARK_STEP_S;
  const start = end - SPARK_RANGE_S;
  const res = await fetch("/prometheus/api/v1/query_range", {
    method: "POST",
    credentials: "same-origin",
    headers: { Accept: "application/json", "Content-Type": "application/x-www-form-urlencoded", "Accept-Language": i18next.language || "en" },
    body: new URLSearchParams({ query: sparkQuery(hosts), start: String(start), end: String(end), step: String(SPARK_STEP_S) }),
    signal,
  });
  const body = (await res.json()) as PromMatrix;
  if (!res.ok || body.status !== "success") throw new Error(body.error ?? res.statusText);
  return sparksFrom(body, start, end, SPARK_STEP_S);
}
