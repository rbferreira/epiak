// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { bandAt, eligible, extremes, hasBand, historyEnd, hourlyBand, slotOf, HOUR, SLOTS } from "./baseline";

const WEEK = SLOTS * HOUR;
// A Monday 09:00 UTC, aligned to the hour.
const t0 = Math.floor(Date.parse("2026-10-05T09:00:00Z") / 1000);

describe("slotOf", () => {
  it("repeats every week and changes every hour", () => {
    expect(slotOf(t0 + WEEK)).toBe(slotOf(t0));
    expect(slotOf(t0 + HOUR)).toBe((slotOf(t0) + 1) % SLOTS);
    expect(slotOf(t0 + HOUR - 1)).toBe(slotOf(t0));
  });
});

describe("hourlyBand", () => {
  // Hourly points whose value is the hour's end; the point at t0 + HOUR summarizes the hour at t0.
  const weeks = (n: number, lo: (w: number) => number, hi: (w: number) => number) => {
    const x: number[] = [];
    const mins: number[] = [];
    const maxs: number[] = [];
    for (let w = 0; w < n; w++) {
      x.push(t0 + w * WEEK + HOUR);
      mins.push(lo(w));
      maxs.push(hi(w));
    }
    return { x, mins, maxs };
  };
  it("is the mean of the weekly lows to the mean of the weekly highs", () => {
    const { x, mins, maxs } = weeks(4, (w) => 10 + w, (w) => 50 + 2 * w);
    const b = hourlyBand(x, mins, maxs);
    const s = slotOf(t0);
    expect(b.lo[s]).toBeCloseTo(11.5);
    expect(b.hi[s]).toBeCloseTo(53);
    expect(b.lo[(s + 1) % SLOTS]).toBeNull();
  });
  it("needs two weeks of an hour, and says nothing for less", () => {
    const { x, mins, maxs } = weeks(1, () => 1, () => 2);
    expect(hasBand(hourlyBand(x, mins, maxs))).toBe(false);
  });
  it("skips gaps and orders a low that is above its high", () => {
    const { x, maxs } = weeks(3, () => 0, (w) => 10 + w);
    const mins: (number | null)[] = [20, null, 30];
    const b = hourlyBand(x, mins, maxs);
    const s = slotOf(t0);
    expect(b.lo[s]).toBeCloseTo(11); // weeks 0 and 2: min(20, 10) and min(30, 12)
    expect(b.hi[s]).toBeCloseTo(25); // max(20, 10) and max(30, 12)
  });
});

describe("bandAt", () => {
  it("reads the band at each time of an axis", () => {
    const b = { lo: Array<number | null>(SLOTS).fill(null), hi: Array<number | null>(SLOTS).fill(null) };
    b.lo[slotOf(t0)] = 1;
    b.hi[slotOf(t0)] = 2;
    expect(bandAt(b, [t0, t0 + 60, t0 + HOUR])).toEqual({ lo: [1, 1, null], hi: [2, 2, null] });
  });
});

describe("eligible", () => {
  it("offers a baseline to up to three lines over up to two weeks", () => {
    expect(eligible(86400, 1)).toBe(true);
    expect(eligible(14 * 86400, 3)).toBe(true);
    expect(eligible(14 * 86400 + 1, 1)).toBe(false);
    expect(eligible(86400, 4)).toBe(false);
    expect(eligible(86400, 0)).toBe(false);
  });
});

describe("extremes", () => {
  it("wraps a query in its lowest and highest value per hour", () => {
    const [lo, hi] = extremes({ expr: "up", label: "x" });
    expect(lo).toEqual({ expr: "min_over_time((up)[1h:5m])", label: "x" });
    expect(hi.expr).toBe("max_over_time((up)[1h:5m])");
  });

  it("keeps the inner rate window short, not the hourly step's", () => {
    const [lo] = extremes({ expr: "rate(x[$window])" });
    expect(lo.expr).toBe("min_over_time((rate(x[900s]))[1h:5m])");
  });
});

describe("historyEnd", () => {
  it("is the start of the day, so a following chart asks once a day", () => {
    expect(historyEnd(t0)).toBe(Math.floor(Date.parse("2026-10-05T00:00:00Z") / 1000));
    expect(historyEnd(t0 + 60)).toBe(historyEnd(t0));
  });
});
