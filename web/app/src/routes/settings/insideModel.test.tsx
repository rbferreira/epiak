// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Meter } from "../../components/Meter";
import { meterOf, windowOf } from "./insideModel";

describe("meterOf", () => {
  it("has no meter without a budget", () => {
    expect(meterOf({ value: 3, budget: null, over: false })).toBeNull();
  });
  it("puts the budget's tick at 80% and fills in proportion", () => {
    expect(meterOf({ value: 50, budget: 100, over: false })).toEqual({ fill: 40, tick: 80, over: false });
  });
  it("fills past the tick when over, and stops at the end of the track", () => {
    expect(meterOf({ value: 110, budget: 100, over: true })).toEqual({ fill: 88, tick: 80, over: true });
    expect(meterOf({ value: 1000, budget: 100, over: true })?.fill).toBe(100);
  });
  it("is empty, not zero-valued, with no data", () => {
    expect(meterOf({ value: null, budget: 100, over: false })).toEqual({ fill: 0, tick: 80, over: false });
  });
});

describe("Meter", () => {
  // Color only past the budget: the over state is the one thing that differs.
  it("is marked over only when the value is over its budget", () => {
    const { rerender } = render(<Meter fill={40} tick={80} over={false} label="Memory" valueText="1 GiB" />);
    expect(screen.getByRole("meter", { name: "Memory" })).toHaveAttribute("data-over", "false");
    rerender(<Meter fill={88} tick={80} over label="Memory" valueText="1.8 GiB" />);
    const m = screen.getByRole("meter", { name: "Memory" });
    expect(m).toHaveAttribute("data-over", "true");
    expect(m).toHaveAttribute("aria-valuetext", "1.8 GiB");
  });
});

describe("windowOf", () => {
  const now = new Date("2026-11-13T12:00:00Z").getTime();
  it("follows the clock for a length that ends now", () => {
    expect(windowOf({ preset: "1d" }, now)).toEqual({ periodS: 86_400 });
  });
  it("fixes a custom stretch", () => {
    const w = windowOf({ from: new Date("2026-11-12T00:00:00Z"), to: new Date("2026-11-12T06:00:00Z") }, now);
    expect(w.periodS).toBe(6 * 3600);
    expect(w.range).toEqual([Date.parse("2026-11-12T00:00:00Z") / 1000, Date.parse("2026-11-12T06:00:00Z") / 1000]);
  });
});
