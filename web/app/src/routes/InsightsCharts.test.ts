// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { nice } from "./InsightsCharts";

describe("nice", () => {
  it("keeps the top close to the highest mark, with a round half", () => {
    expect(nice(30)).toBe(30);
    expect(nice(31)).toBe(40);
    expect(nice(7)).toBe(8);
    expect(nice(12)).toBe(20);
    expect(nice(5000)).toBe(5000);
  });
  it("never draws a flat chart", () => {
    expect(nice(0)).toBe(1);
    expect(nice(1)).toBe(2);
  });
});
