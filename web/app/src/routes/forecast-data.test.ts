// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { forecastName, forecastWhen, type Forecast } from "./forecast-data";

const base: Forecast = {
  host: "web1",
  threshold: "linux filesystem_used",
  mountpoint: "/",
  value: 80,
  limit: 90,
  slope_per_day: 2,
  r2: 0.95,
  crosses_at: "2026-11-19T12:00:00Z",
  computed_at: "2026-11-15T12:00:00Z",
};

describe("forecastWhen", () => {
  it("rounds whole days to the nearest day", () => {
    expect(forecastWhen(base)).toEqual({ kind: "days", count: 4 });
    expect(forecastWhen({ ...base, crosses_at: "2026-11-17T00:00:00Z" })).toEqual({ kind: "days", count: 2 });
  });

  it("says less than a day under 24 hours", () => {
    expect(forecastWhen({ ...base, crosses_at: "2026-11-15T20:00:00Z" })).toEqual({ kind: "less_than_day" });
  });

  it("says less than a day for a crossing in the past", () => {
    expect(forecastWhen({ ...base, crosses_at: "2026-11-14T00:00:00Z" })).toEqual({ kind: "less_than_day" });
  });
});

describe("forecastName", () => {
  it("names the disk, with its mountpoint when there is one", () => {
    expect(forecastName(base, "Disk")).toBe("Disk /");
    expect(forecastName({ ...base, mountpoint: "C:" }, "Disk")).toBe("Disk C:");
    expect(forecastName({ ...base, mountpoint: "" }, "Disk")).toBe("Disk");
  });
});
