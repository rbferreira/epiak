// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { bounds, localInput, parseInput, zoneName } from "./RangePicker";

describe("range fields in the zone of the Times setting", () => {
  const d = new Date("2026-11-13T08:05:00Z");
  it("writes and reads UTC without the browser's offset", () => {
    expect(localInput(d, "UTC")).toBe("2026-11-13T08:05");
    expect(parseInput("2026-11-13T08:05", "UTC").toISOString()).toBe(d.toISOString());
  });
  it("round-trips in the browser's zone", () => {
    expect(parseInput(localInput(d)).getTime()).toBe(d.getTime());
  });
  it("an empty or broken field is not a date", () => {
    expect(Number.isNaN(parseInput("", "UTC").getTime())).toBe(true);
    expect(Number.isNaN(parseInput("nope").getTime())).toBe(true);
  });
  it("names the zone", () => {
    expect(zoneName("UTC")).toBe("UTC");
    expect(zoneName()).not.toBe("");
  });
  it("uses UTC month boundaries for this_month and last_month when the screen is in UTC", () => {
    const nov1 = Date.parse("2026-11-01T01:00:00Z");
    const [thisFrom, thisTo] = bounds({ preset: "this_month" }, nov1, "UTC");
    expect(thisFrom.toISOString()).toBe("2026-11-01T00:00:00.000Z");
    expect(thisTo.toISOString()).toBe("2026-11-01T01:00:00.000Z");

    const jan1 = Date.parse("2026-01-01T01:00:00Z");
    const [lastFrom, lastTo] = bounds({ preset: "last_month" }, jan1, "UTC");
    expect(lastFrom.toISOString()).toBe("2025-12-01T00:00:00.000Z");
    expect(lastTo.toISOString()).toBe("2026-01-01T00:00:00.000Z");
  });
});
