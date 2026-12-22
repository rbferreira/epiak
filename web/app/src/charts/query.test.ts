// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import i18next from "i18next";
import { beforeAll, describe, expect, it, vi } from "vitest";

const getMock = vi.fn();
vi.mock("../api/client", async (orig) => ({ ...(await orig<typeof import("../api/client")>()), get: (...a: unknown[]) => getMock(...a) }));

import { axisLabels, format, legendOf, merge, queryInstant, startFor, stepFor, windowFor } from "./query";

describe("a 200 answer that says it failed", () => {
  beforeAll(() => i18next.init({ lng: "en", keySeparator: false, resources: { en: { translation: { "common.server_error": "Server error ({{status}})" } } } }));
  it("carries the server's words, or says there was an error when it sent none", async () => {
    getMock.mockResolvedValueOnce({ status: "error", error: "bad query" });
    await expect(queryInstant("up")).rejects.toThrow("bad query");
    getMock.mockResolvedValueOnce({ status: "error" });
    await expect(queryInstant("up")).rejects.toThrow("Server error (200)");
  });
});

describe("startFor", () => {
  it("puts the last point of the grid on the live edge, and starts at or before the period", () => {
    const to = 1_800_000_137;
    for (const [period, step] of [[3600, 60], [86400, 540], [86400 * 30, 21600]] as const) {
      const from = to - period;
      const start = startFor(from, to, step);
      expect(start).toBeLessThanOrEqual(from);
      expect(from - start).toBeLessThan(step);
      expect((to - start) % step).toBe(0);
      // The grid merge draws ends on `to`: a check that began a minute ago has a point there.
      const x = merge(start, to, step, []).x;
      expect(x[x.length - 1]).toBe(to);
    }
  });
});

describe("stepFor", () => {
  it("never goes below the 60 s collection", () => {
    expect(stepFor(3600, 800)).toBe(60);
  });
  it("draws at most one point per pixel, in whole minutes", () => {
    const fiveYears = 5 * 365 * 86400;
    const step = stepFor(fiveYears, 800);
    expect(step % 60).toBe(0);
    expect(fiveYears / step).toBeLessThanOrEqual(800);
  });
  it("widens the rate window with the step", () => {
    expect(windowFor(60)).toBe("300s");
    expect(windowFor(3600)).toBe("3600s");
  });
});

describe("legendOf", () => {
  it("names series by the labels that differ", () => {
    expect(
      legendOf([
        { __name__: "fs", host: "web1", mountpoint: "/" },
        { __name__: "fs", host: "web1", mountpoint: "/var" },
      ]),
    ).toEqual(["/", "/var"]);
  });
});

describe("merge", () => {
  it("lays series on one axis with gaps where data is missing", () => {
    const r = merge(0, 180, 60, [
      { q: { expr: "a", label: "read" }, result: [{ metric: {}, values: [[0, "1"], [120, "3"]] }] },
    ]);
    expect(r.x).toEqual([0, 60, 120, 180]);
    expect(r.series[0]).toEqual({ label: "read", values: [1, null, 3, null] });
  });
});

describe("format", () => {
  it("writes units", () => {
    expect(format(0.256, "ratio")).toBe("25.6%");
    expect(format(1536, "bytes")).toBe("1.5 KiB");
    expect(format(3 * 1024 * 1024, "bytes_per_second")).toBe("3 MiB/s");
    expect(format(54.26, "celsius")).toBe("54.3 °C");
    expect(format(372.73, "mbit", "pt-BR")).toBe("373"); // the unit is in the title (#277)
    expect(format(0.0123, "seconds")).toBe("12 ms");
    expect(format(3564000, "seconds")).toBe("41d 6h");
    expect(format(200, "seconds")).toBe("3m 20s");
    expect(format(3600, "seconds")).toBe("1h 0m");
    expect(format(90, "seconds")).toBe("90 s");
    expect(format(null, "bytes")).toBe("–");
  });
});

describe("axisLabels", () => {
  it("adds precision until no two ticks read the same", () => {
    expect(axisLabels([0, 0.005, 0.01], "none", "en")).toEqual(["0", "0.005", "0.01"]);
    expect(axisLabels([0, 50, 100], "percent", "en")).toEqual(["0%", "50%", "100%"]);
  });
  it("writes zero bare on an axis of durations", () => {
    expect(axisLabels([0, 3600, 7200], "seconds", "en")).toEqual(["0", "1h 0m", "2h 0m"]);
    expect(axisLabels([0, 0.5, 1], "seconds", "en")).toEqual(["0 ms", "500 ms", "1 s"]);
  });
});
