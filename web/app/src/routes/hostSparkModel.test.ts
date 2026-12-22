// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { cpuSeverity, SPARK_H, SPARK_MAX, SPARK_MIN_SPAN, SPARK_W, sparkHosts, sparkRange, sparkShape, sparkQuery, sparksFrom } from "./hostSparkModel";

describe("sparkQuery", () => {
  it("asks for the named hosts only, in whole percents, with the window spelled out", () => {
    const q = sparkQuery(["web.1", 'we"b']);
    expect(q.startsWith("round((")).toBe(true);
    expect(q.endsWith("), 1)")).toBe(true);
    expect(q).toContain('host=~"web\\\\.1|we\\"b"');
    expect(q).not.toContain("$window");
    expect(q).toContain("[300s]");
  });
});

describe("sparksFrom", () => {
  const body: Parameters<typeof sparksFrom>[0] = {
    status: "success",
    data: {
      result: [
        { metric: { host: "a" }, values: [[0, "10"], [120, "20"], [360, "130"]] as [number, string][] },
        { metric: { host: "b" }, values: [[240, "5"]] as [number, string][] },
        { metric: {}, values: [[0, "1"], [120, "2"]] as [number, string][] },
      ],
    },
  };
  it("lays each host on the step grid, null for a gap, held to 0..100", () => {
    const m = sparksFrom(body, 0, 480, 120);
    expect(m.get("a")).toEqual([10, 20, null, 100, null]);
  });
  it("leaves out a host with fewer than two points, and a series with no host", () => {
    const m = sparksFrom(body, 0, 480, 120);
    expect([...m.keys()]).toEqual(["a"]);
  });
  it("is empty for an answer with nothing", () => {
    expect(sparksFrom({ status: "success" }, 0, 480, 120).size).toBe(0);
  });
});

describe("sparkRange", () => {
  it("is the values' own range when it is wide enough", () => {
    expect(sparkRange([10, 50, 30])).toEqual([10, 50]);
  });
  it("is never narrower than the minimum span, centred on the values", () => {
    expect(sparkRange([8, 8, 8])).toEqual([0, SPARK_MIN_SPAN]); // pushed up from below 0
    expect(sparkRange([50, 52])).toEqual([41, 61]);
    expect(sparkRange([99, 100])).toEqual([80, 100]);
  });
  it("is the whole scale when there is nothing", () => {
    expect(sparkRange([null, null])).toEqual([0, 100]);
  });
});

const sparkPath = (values: (number | null)[], w = SPARK_W, h = SPARK_H) => sparkShape(values, w, h).path;

describe("sparkPath", () => {
  it("runs from the left edge to the right, lowest value at the bottom and highest at the top", () => {
    expect(sparkPath([0, 100], 10, 12)).toBe("M0.0 10.0L10.0 2.0");
  });
  it("draws a flat host in the middle, not on the floor", () => {
    expect(sparkPath([8, 8, 8], 20, 14)).toBe("M0.0 8.0L10.0 8.0L20.0 8.0");
  });
  it("breaks the line at a missing point, and says where the newest point is", () => {
    const shape = sparkShape([50, null, 50, 60], 30, 12);
    expect(shape.path.startsWith("M0.0 ")).toBe(true);
    expect(shape.path.split("M")).toHaveLength(3); // two pieces
    expect(shape.last?.x).toBe(30);
  });
  it("draws nothing for fewer than two values", () => {
    expect(sparkPath([])).toBe("");
    expect(sparkPath([5])).toBe("");
  });
});

describe("cpuSeverity", () => {
  it("is the worst severity among the incidents that are about CPU", () => {
    expect(
      cpuSeverity([
        { root_name: "swap", severity: "critical" },
        { root_name: "CPU · web1", severity: "medium" },
        { root_name: "cpu high · web1", severity: "high" },
      ]),
    ).toBe("high");
  });
  it("is nothing without one", () => {
    expect(cpuSeverity([{ root_name: "swap · web1", severity: "critical" }])).toBeUndefined();
    expect(cpuSeverity([])).toBeUndefined();
  });
});

describe("sparkHosts", () => {
  it("names at most SPARK_MAX hosts, the first of the list, sorted", () => {
    const names = Array.from({ length: 500 }, (_, i) => `h${String(500 - i).padStart(3, "0")}`);
    const got = sparkHosts(names);
    expect(got).toHaveLength(SPARK_MAX);
    expect(got).toEqual([...names.slice(0, SPARK_MAX)].sort());
    expect(got).not.toContain("h001");
    expect(sparkHosts(["b", "a"])).toEqual(["a", "b"]);
  });
});
