// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { clampSeries, midTruncate, shouldResetZoom, summarize, varies, withAlpha, yRange } from "./Chart";
import { format } from "./query";

describe("withAlpha", () => {
  it("turns a token into a translucent fill, and anything else into nothing", () => {
    expect(withAlpha("#82a9e2", 0.07)).toBe("rgba(130, 169, 226, 0.07)");
    expect(withAlpha("rgb(1,2,3)", 0.5)).toBe("transparent");
  });
});

describe("yRange", () => {
  it("holds a share to its whole, whatever the values", () => {
    expect(yRange("percent", 3, 40)).toEqual([0, 100]);
    expect(yRange("percent", -2127.2, 101.5)).toEqual([0, 100]);
    expect(yRange("ratio", -0.2, 1.4)).toEqual([0, 1]);
  });
  it("starts anything else at zero with a little room above", () => {
    expect(yRange("bytes", 5, 200)[0]).toBe(0);
    expect(yRange("bytes", 5, 200)[1]).toBeCloseTo(220);
    expect(yRange("bytes", -4, 0)).toEqual([-4, 1]);
  });
});

describe("clampSeries", () => {
  it("holds a percent between 0 and 100, keeping gaps, so the statistics never leave the range", () => {
    const [x] = clampSeries("percent", [{ label: "cpu", values: [null, 3.7, -2127.2, 82.9, 140] }]);
    expect(x?.values).toEqual([null, 3.7, 0, 82.9, 100]);
    const [sum] = summarize([x as { label: string; values: (number | null)[] }], () => "--s1");
    expect(sum).toMatchObject({ min: 0, max: 100 });
  });
  it("holds a ratio between 0 and 1 and leaves other units alone", () => {
    expect(clampSeries("ratio", [{ values: [-0.1, 0.5, 1.2] }])[0]?.values).toEqual([0, 0.5, 1]);
    expect(clampSeries("bytes", [{ values: [-5, 1e12] }])[0]?.values).toEqual([-5, 1e12]);
  });
});

describe("varies", () => {
  const fmt = (v: number | null) => format(v, "bytes", "en");
  it("is false for a line that did not move as far as it can be read", () => {
    expect(varies({ min: 8 * 1024 ** 3, max: 8 * 1024 ** 3 }, fmt)).toBe(false);
    expect(varies({ min: 8 * 1024 ** 3, max: 8 * 1024 ** 3 + 1000 }, fmt)).toBe(false); // within rounding
    expect(varies({ min: null, max: null }, fmt)).toBe(false);
  });
  it("is true when the written values differ", () => {
    expect(varies({ min: 1.1 * 1024 ** 3, max: 2.1 * 1024 ** 3 }, fmt)).toBe(true);
    expect(varies({ min: 30.8, max: 40.3 }, (v) => format(v, "percent", "en"))).toBe(true);
  });
});

describe("midTruncate", () => {
  it("keeps the end of a long mount, where mounts differ, and short names whole", () => {
    expect(midTruncate("/data", 36)).toBe("/data");
    const out = midTruncate("10.100.0.162:/data nfs4 /data/movies/sg-4", 24);
    expect(out.length).toBeLessThanOrEqual(24);
    expect(out.endsWith("movies/sg-4")).toBe(true);
    expect(out).toContain("…");
  });
});

describe("summarize", () => {
  it("gives the last, lowest and highest value, skipping gaps", () => {
    const [x] = summarize([{ label: "cpu", values: [null, 4, 1, 9, null] }], () => "--s1");
    expect(x).toMatchObject({ now: 9, min: 1, max: 9, avg: 14 / 3, reference: false });
  });
  it("marks a reference line, which gets a value and no statistics", () => {
    const [x] = summarize([{ label: "total", values: [8, 8], reference: true }], () => "--s1");
    expect(x?.reference).toBe(true);
  });
});

describe("shouldResetZoom", () => {
  const expr = 'epiak_check_latency_seconds{host="web1",type="ping"}';
  it("keeps zoom when a fixed range only advances or widens with live time", () => {
    expect(shouldResetZoom({ subject: expr, periodS: 3600, range: [1000, 4600] }, { subject: expr, periodS: 3630, range: [1000, 4630] })).toBe(false);
    expect(shouldResetZoom({ subject: expr, periodS: 7200, range: [1000, 8200] }, { subject: expr, periodS: 7245, range: [985, 8230] })).toBe(false);
  });
  it("resets zoom when the subject, period, mode, or fixed window changes", () => {
    expect(shouldResetZoom({ subject: expr, periodS: 3600, range: [1000, 4600] }, { subject: 'epiak_check_latency_seconds{host="pve1",type="ping"}', periodS: 3600, range: [1000, 4600] })).toBe(true);
    expect(shouldResetZoom({ subject: expr, periodS: 3600 }, { subject: expr, periodS: 86400 })).toBe(true);
    expect(shouldResetZoom({ subject: expr, periodS: 3600 }, { subject: expr, periodS: 3600 })).toBe(false);
    expect(shouldResetZoom({ subject: expr, periodS: 3600, range: [1000, 4600] }, { subject: expr, periodS: 3600 })).toBe(true);
    expect(shouldResetZoom({ subject: expr, periodS: 3600, range: [1000, 4600] }, { subject: expr, periodS: 3600, range: [2000, 5600] })).toBe(true);
    expect(shouldResetZoom({ subject: expr, periodS: 3600, range: [2000, 5600] }, { subject: expr, periodS: 3600, range: [1000, 4600] })).toBe(true);
  });
});
