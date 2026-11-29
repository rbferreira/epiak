// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The baseline band (spec 043, #113): the usual range of a series for each hour of the week,
// drawn behind its line. It comes from the rollups, which keep each bucket's lowest and highest
// value (ADR-0003), so PromQL's min_over_time and max_over_time are exact at any age.
import { queryRange, type SeriesQuery } from "./query";

export const HOUR = 3600;
export const SLOTS = 168; // hours in a week
export const BASELINE_WEEKS = 4; // how far back the usual range looks
export const MIN_WEEKS = 2; // a slot with fewer weeks of data draws no band
export const MAX_SPAN = 14 * 86400; // a period longer than this is not offered a baseline
export const MAX_SERIES = 3; // more lines would turn the band into a muddy layer

export interface Band {
  lo: (number | null)[]; // SLOTS values
  hi: (number | null)[];
}

// slotOf is the hour of the week, in UTC, that unix time t falls in. The rollups are aligned to
// UTC (ADR-0003), so a bucket never straddles two slots.
export function slotOf(t: number): number {
  return Math.floor(t / HOUR) % SLOTS;
}

// hourlyBand folds hourly lowest and highest values into one usual range per hour of the week:
// the mean of the weekly lows to the mean of the weekly highs. A point at t summarizes the hour
// that ends at t. A slot with fewer than MIN_WEEKS weeks of data stays empty.
export function hourlyBand(x: number[], mins: (number | null)[], maxs: (number | null)[]): Band {
  const lows: number[][] = Array.from({ length: SLOTS }, () => []);
  const highs: number[][] = Array.from({ length: SLOTS }, () => []);
  x.forEach((t, i) => {
    const lo = mins[i];
    const hi = maxs[i];
    if (lo === null || lo === undefined || hi === null || hi === undefined) return;
    const slot = slotOf(t - HOUR);
    lows[slot]?.push(Math.min(lo, hi));
    highs[slot]?.push(Math.max(lo, hi));
  });
  const mean = (v: number[]) => v.reduce((a, b) => a + b, 0) / v.length;
  const fold = (slots: number[][]) => slots.map((v) => (v.length >= MIN_WEEKS ? mean(v) : null));
  return { lo: fold(lows), hi: fold(highs) };
}

// bandAt gives the band's low and high at each time of a chart's axis.
export function bandAt(band: Band, x: number[]): { lo: (number | null)[]; hi: (number | null)[] } {
  const lo: (number | null)[] = [];
  const hi: (number | null)[] = [];
  for (const t of x) {
    const s = slotOf(t);
    lo.push(band.lo[s] ?? null);
    hi.push(band.hi[s] ?? null);
  }
  return { lo, hi };
}

// hasBand tells whether the band says anything at all.
export function hasBand(band: Band): boolean {
  return band.lo.some((v) => v !== null);
}

// eligible says whether a chart is offered a baseline: a period up to MAX_SPAN, and no more than
// MAX_SERIES lines that are not references.
export function eligible(span: number, lines: number): boolean {
  return span <= MAX_SPAN && lines >= 1 && lines <= MAX_SERIES;
}

// innerWindow is the rate window inside the subquery. Left as $window, the hourly step would make
// it one hour, and the rates would already be smoothed over the hour: lowest and highest would be
// almost equal. Fifteen minutes still holds at least two samples in the 5-minute rollups that
// four-week-old data lives in (ADR-0003).
export const innerWindow = "900s";

// extremes wraps a query in its lowest and highest value per hour, sampled every five minutes.
export function extremes(q: SeriesQuery): [SeriesQuery, SeriesQuery] {
  const e = q.expr.replaceAll("$window", innerWindow);
  return [
    { ...q, expr: `min_over_time((${e})[1h:5m])` },
    { ...q, expr: `max_over_time((${e})[1h:5m])` },
  ];
}

// historyEnd is where the history ends: the start of the UTC day of the period's first moment, so
// the request does not change with every minute of a following chart.
export function historyEnd(from: number): number {
  return Math.floor(from / 86400) * 86400;
}

// fetchBands asks for the usual range of every query's series, in the order the chart draws them.
// A query whose lows and highs do not line up (a series that came or went between them) gets
// nothing rather than a wrong band.
export async function fetchBands(queries: SeriesQuery[], from: number, signal?: AbortSignal): Promise<(Band | null)[][]> {
  const end = historyEnd(from);
  const start = end - BASELINE_WEEKS * 7 * 86400;
  return Promise.all(
    queries.map(async (q) => {
      const [lo, hi] = extremes(q);
      const [a, b] = await Promise.all([queryRange([lo], start, end, HOUR, signal), queryRange([hi], start, end, HOUR, signal)]);
      if (a.series.length !== b.series.length) return [];
      return a.series.map((s, i) => hourlyBand(a.x, s.values, b.series[i]?.values ?? []));
    }),
  );
}
