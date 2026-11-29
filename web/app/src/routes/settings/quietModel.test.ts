// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { blankQuiet, quietBody, quietErrors, quietFrom, normalizeClock, quietSentence, quietValid, toggleDay } from "./quietModel";

// A stand-in for t that shows the key and its parameters, so the test needs no catalog.
const t = ((key: string, p?: Record<string, unknown>) => (p ? `${key}(${Object.entries(p).map(([k, v]) => `${k}=${String(v)}`).join(",")})` : key)) as never;

describe("quiet hours", () => {
  it("starts from a night, every day, critical only", () => {
    expect(blankQuiet()).toEqual({ from: "23:00", to: "07:00", days: [], always_from: "critical" });
    expect(quietValid(blankQuiet())).toBe(true);
  });
  it("refuses a time that is not HH:MM and a window that ends when it starts", () => {
    expect(quietErrors({ ...blankQuiet(), from: "25:00" })).toEqual({ from: "quiet.err_time" });
    expect(quietErrors({ ...blankQuiet(), to: "" })).toEqual({ to: "quiet.err_time" });
    expect(quietErrors({ ...blankQuiet(), from: "07:00", to: "07:00" })).toEqual({ to: "quiet.err_same" });
    expect(quietErrors({ ...blankQuiet(), from: "00:00", to: "23:59" })).toEqual({});
  });
  it("toggles days and keeps them in order", () => {
    expect(toggleDay([5], 1, true)).toEqual([1, 5]);
    expect(toggleDay([1, 5], 5, false)).toEqual([1]);
    expect(toggleDay([1], 1, true)).toEqual([1]);
  });
  it("sends seven days as every day, and no block as null", () => {
    expect(quietBody({ ...blankQuiet(), days: [0, 1, 2, 3, 4, 5, 6] })?.days).toEqual([]);
    expect(quietBody({ ...blankQuiet(), days: [6, 5] })?.days).toEqual([5, 6]);
    expect(quietBody(null)).toBeNull();
  });
  it("reads what the API sent", () => {
    expect(quietFrom(null)).toBeNull();
    expect(quietFrom({ from: "22:00", to: "06:00", days: [5] })).toEqual({ from: "22:00", to: "06:00", days: [5], always_from: "critical" });
  });
  it("says what it does in words", () => {
    expect(quietSentence(blankQuiet(), t)).toBe("quiet.preview(from=23:00,to=07:00,days=quiet.days_every,line=quiet.line_critical)");
    expect(quietSentence({ ...blankQuiet(), days: [5, 6], always_from: "high" }, t)).toBe(
      "quiet.preview(from=23:00,to=07:00,days=quiet.days_on(list=weekday.fri, weekday.sat),line=quiet.line_high)",
    );
  });
});

describe("normalizeClock", () => {
  it("writes what was typed as 24-hour HH:MM", () => {
    expect(normalizeClock("22:30")).toBe("22:30");
    expect(normalizeClock("9:30")).toBe("09:30");
    expect(normalizeClock("930")).toBe("09:30");
    expect(normalizeClock("2230")).toBe("22:30");
    expect(normalizeClock(" 7 ")).toBe("07:00");
    expect(normalizeClock("22")).toBe("22:00");
  });
  it("leaves what cannot be read, for the form to name", () => {
    for (const bad of ["", "24:00", "12:60", "7pm", "9:5", "abc"]) expect(normalizeClock(bad)).toBe(bad);
  });
});
