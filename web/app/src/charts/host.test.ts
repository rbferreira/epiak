// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { groupCharts, hostPlotHeight, toQueries, type PackageChart } from "./host";

const memory: PackageChart = {
  id: "memory",
  unit: "bytes",
  series: [
    { expr: "used", label: "used" },
    { expr: "total", label: "total" },
  ],
};

describe("toQueries", () => {
  it("marks a total as the reference the other line is read against", () => {
    const [used, total] = toQueries(memory);
    expect(used).toEqual({ expr: "used", label: "chart.series.used" });
    expect(total).toEqual({ expr: "total", label: "chart.series.total", reference: true });
  });
});

describe("toQueries for a container", () => {
  it("draws its limit as a reference line too", () => {
    const [used, limit] = toQueries({ id: "container_memory", unit: "bytes", series: [{ expr: "u", label: "used" }, { expr: "l", label: "limit" }] });
    expect(used?.reference).toBeUndefined();
    expect(limit).toEqual({ expr: "l", label: "chart.series.limit", reference: true });
  });
});

describe("hostPlotHeight", () => {
  it("is one height for every host chart", () => {
    expect(hostPlotHeight).toBe(120);
  });
});

describe("groupCharts", () => {
  const c = (id: string, group?: string): PackageChart => ({ id, unit: "none", series: [{ expr: id }], ...(group ? { group } : {}) });
  const ids = (xs: ReturnType<typeof groupCharts>) => xs.map((x) => `${x.group}:${x.charts.map((y) => y.id).join(",")}`);

  it("draws the sections in a fixed order, each chart in the package's order", () => {
    const got = groupCharts([c("net", "network"), c("fs", "storage"), c("cpu", "overview"), c("disk", "storage"), c("psi", "pressure")]);
    expect(ids(got)).toEqual(["overview:cpu", "storage:fs,disk", "network:net", "pressure:psi"]);
  });

  it("puts a chart with no group, or an unknown one, in the overview", () => {
    expect(ids(groupCharts([c("a"), c("b", "somewhere")]))).toEqual(["overview:a,b"]);
  });

  it("leaves out charts with no data and the sections they empty", () => {
    const all = [c("cpu", "overview"), c("fs", "storage"), c("inodes", "storage"), c("net", "network")];
    expect(ids(groupCharts(all, new Set(["fs", "inodes", "net"])))).toEqual(["overview:cpu"]);
    expect(ids(groupCharts(all, new Set(["fs"])))).toEqual(["overview:cpu", "storage:inodes", "network:net"]);
    expect(groupCharts(all, new Set(all.map((x) => x.id)))).toEqual([]);
  });
});
