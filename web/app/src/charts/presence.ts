// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// A host's presence (spec 048): the ping checks' series, read as an hour-by-hour strip and as
// round-trip and jitter charts. Nothing is collected here; the series are the ones the ping check
// writes (epiak_check_up, epiak_check_latency_seconds), read through the query API the charts use.
import type { SeriesQuery } from "./query";

export const presenceStep = 3600; // one cell per clock hour
export const presenceHours = 168; // seven days
const onlineAt = 0.5; // an hour is online when at least half its probes answered

// quote writes a label value as a PromQL string.
export function quote(v: string): string {
  return '"' + v.replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';
}

// pingSelector selects the ping checks of one host.
export function pingSelector(host: string): string {
  return `{host=${quote(host)},type="ping"}`;
}

// stripWindow is where the strip is evaluated: avg_over_time(...[1h]) at a time t covers the hour
// before t, so each hour is read at its end. The last evaluation is the end of the current clock
// hour, which covers the part of it that has passed: the last cell is the hour the page is in.
export function stripWindow(now: number): { start: number; end: number } {
  const end = Math.floor(now / presenceStep) * presenceStep + presenceStep;
  return { start: end - (presenceHours - 1) * presenceStep, end };
}

// cellStarts turns the evaluation times of stripWindow into the start of the hour each covers.
export function cellStarts(x: number[]): number[] {
  return x.map((t) => t - presenceStep);
}

// stripQuery is the share of a host's probes that answered in each hour, over its enabled ping
// checks. avg_over_time is exact over rollups (ADR-0010), so it is the same at any resolution.
export function stripQuery(host: string): SeriesQuery[] {
  return [{ expr: `avg(avg_over_time(epiak_check_up${pingSelector(host)}[$window]))` }];
}

// rttQuery is the latency of the probes that were answered: a failed probe's latency is the time
// it took to give up, so it is left out (spec 048, FR-005).
export function rttQuery(host: string): SeriesQuery[] {
  const sel = pingSelector(host);
  return [
    {
      expr: `(epiak_check_latency_seconds${sel} and on(check, host, type) (epiak_check_up${sel} == 1))`,
      label: "presence.series.rtt",
    },
  ];
}

// jitterQuery is the standard deviation of the latency over the step's window. It counts failed
// probes too (spec 048, assumption 4).
export function jitterQuery(host: string): SeriesQuery[] {
  return [{ expr: `stddev_over_time(epiak_check_latency_seconds${pingSelector(host)}[$window])`, label: "presence.series.jitter" }];
}

export type HourState = "online" | "gone" | "none";

export interface Hour {
  at: number; // unix seconds, the start of the hour
  state: HourState;
  returned: boolean; // online after a gone hour (no-data hours in between do not count)
}

export interface PresenceSummary {
  online: number;
  gone: number;
  none: number;
  returns: number;
}

// hours turns the strip's values into one state per hour, and marks each return.
export function hours(x: number[], values: (number | null)[]): Hour[] {
  let lastKnown: HourState | null = null;
  return x.map((at, i) => {
    const v = values[i] ?? null;
    const state: HourState = v === null || !Number.isFinite(v) ? "none" : v >= onlineAt ? "online" : "gone";
    const returned = state === "online" && lastKnown === "gone";
    if (state !== "none") lastKnown = state;
    return { at, state, returned };
  });
}

// summarize counts the hours of a strip.
export function summarize(hs: Hour[]): PresenceSummary {
  const out: PresenceSummary = { online: 0, gone: 0, none: 0, returns: 0 };
  for (const h of hs) {
    out[h.state]++;
    if (h.returned) out.returns++;
  }
  return out;
}
