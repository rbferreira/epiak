// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Settings › Epiak itself (spec 018): the shapes of GET /status/inside and what the screen derives
// from them. The budgets come from the server; nothing here knows a limit.
import { bounds, rangePresets, type Range } from "../../components/RangePicker";
import type { Unit } from "../../charts/query";

export interface Measure {
  id: string;
  unit: Unit;
  value: number | null;
  budget: number | null;
  basis?: "adr-0011" | "derived";
  over: boolean;
  query: string; // PromQL of the history; $window is the rate window
}

export interface Inside {
  profile: "small" | "standard";
  profile_assumed: boolean;
  measures: Measure[];
}

// The meter runs a quarter past the budget, so the budget's tick sits at 80% and a value over it
// still shows how far over.
const HEADROOM = 1.25;

export interface MeterShape {
  fill: number; // 0 to 100: how much of the track is filled
  tick: number; // 0 to 100: where the budget is
  over: boolean;
}

// meterOf is the meter of a measure, or null when ADR-0011 gives it no budget. A measure with no
// data yet has an empty meter, never a zero fill.
export function meterOf(m: Pick<Measure, "value" | "budget" | "over">): MeterShape | null {
  if (m.budget === null || m.budget <= 0) return null;
  const max = m.budget * HEADROOM;
  const fill = m.value === null ? 0 : Math.min(100, Math.max(0, (m.value / max) * 100));
  return { fill, tick: (m.budget / max) * 100, over: m.over };
}

// windowOf says which period a chart draws: a length that ends now follows the clock, a month or
// a custom stretch is fixed.
export function windowOf(r: Range, now: number): { periodS: number; range?: [number, number] } {
  if ("preset" in r) {
    const p = rangePresets.find((x) => x.id === r.preset);
    if (p && p.s > 0) return { periodS: p.s };
  }
  const [from, to] = bounds(r, now);
  const a = Math.floor(from.getTime() / 1000);
  const b = Math.floor(to.getTime() / 1000);
  return { periodS: b - a, range: [a, b] };
}
