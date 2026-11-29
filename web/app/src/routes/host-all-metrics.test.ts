// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { exploreHref, familyOf, filterFamilies, formatValue, groupMetrics, hostMatcher, isCounter, perStep, sparkPath, type Labels } from "./host-all-metrics";

const series: Labels[] = [
  { __name__: "node_disk_read_bytes_total", host: "web", device: "sda" },
  { __name__: "node_disk_read_bytes_total", host: "web", device: "sdb" },
  { __name__: "node_disk_written_bytes_total", host: "web", device: "sda" },
  { __name__: "node_memory_MemFree_bytes", host: "web" },
  { __name__: "node_load1", host: "web" },
  { __name__: "epiak_check_up", host: "web", check: "ping", type: "ping" },
  { __name__: "epiak_systemd_up", host: "web" },
  { __name__: "node_boot_time_seconds", host: "web" },
];

describe("familyOf", () => {
  it("names node_exporter and windows_exporter metrics by two words and the rest by one", () => {
    expect(familyOf("node_disk_read_bytes_total")).toBe("node_disk");
    expect(familyOf("node_load1")).toBe("node");
    expect(familyOf("windows_logical_disk_size_bytes")).toBe("windows_logical");
    expect(familyOf("epiak_check_up")).toBe("epiak");
    expect(familyOf("pve_cpu_usage_ratio")).toBe("pve");
    expect(familyOf("up")).toBe("up");
  });
});

describe("groupMetrics", () => {
  const fams = groupMetrics(series);

  it("counts the series of each name and groups the names by family, in order", () => {
    expect(fams.map((f) => `${f.family}:${f.rows.map((r) => `${r.name}=${r.series}`).join(",")}`)).toEqual([
      "epiak:epiak_check_up=1,epiak_systemd_up=1",
      "node:node_load1=1",
      "node_boot:node_boot_time_seconds=1",
      "node_disk:node_disk_read_bytes_total=2,node_disk_written_bytes_total=1",
      "node_memory:node_memory_MemFree_bytes=1",
    ]);
  });

  it("totals a family's series and keeps every series' own labels, without the host", () => {
    expect(fams.find((f) => f.family === "node_disk")?.series).toBe(3);
    expect(fams[0]?.rows[0]?.labels).toEqual([{ check: "ping", type: "ping" }]);
  });

  it("loses no metric: every name that came in is in a row", () => {
    const names = new Set(series.map((x) => x.__name__));
    expect(new Set(fams.flatMap((f) => f.rows.map((r) => r.name)))).toEqual(names);
  });

  it("skips a series with no name", () => {
    expect(groupMetrics([{ host: "web" }])).toEqual([]);
  });
});

describe("filterFamilies", () => {
  const fams = groupMetrics(series);
  it("keeps the matching names, any case, and the families that have some", () => {
    const got = filterFamilies(fams, " DISK ");
    expect(got.map((f) => f.family)).toEqual(["node_disk"]);
    expect(got[0]?.series).toBe(3);
    expect(filterFamilies(fams, "written")[0]?.rows.map((r) => r.name)).toEqual(["node_disk_written_bytes_total"]);
  });
  it("gives everything back for no text and nothing for no match", () => {
    expect(filterFamilies(fams, "  ")).toBe(fams);
    expect(filterFamilies(fams, "zzz")).toEqual([]);
  });
});

describe("exploreHref", () => {
  it("carries the metric and the host as the query, escaped", () => {
    const href = exploreHref("web 1", "node_load1");
    expect(href.startsWith("/explore?query=")).toBe(true);
    expect(new URLSearchParams(href.split("?")[1]).get("query")).toBe('node_load1{host="web 1"}');
    expect(hostMatcher('a"b\\c')).toBe('host="a\\"b\\\\c"');
  });
});

describe("counters and sparklines", () => {
  it("recognizes a counter by its name", () => {
    expect(isCounter("node_cpu_seconds_total")).toBe(true);
    expect(isCounter("node_load1")).toBe(false);
  });
  it("turns a counter into its growth per step, breaking at a reset or a gap", () => {
    expect(perStep([1, 3, 6, 2, 5, null, 9, 12])).toEqual([null, 2, 3, null, 3, null, null, 3]);
  });
  it("draws a line through the values, with breaks where there is no value", () => {
    expect(sparkPath([0, 10, null, 5], 30, 10)).toBe("M0.0 10.0L10.0 0.0M30.0 5.0");
    expect(sparkPath([null, null], 30, 10)).toBe("");
    expect(sparkPath([4, 4, 4], 20, 10)).toBe("M0.0 5.0L10.0 5.0L20.0 5.0");
    expect(sparkPath([7], 20, 10)).toBe("M10.0 5.0");
  });
});

describe("formatValue", () => {
  it("is short for big and small numbers", () => {
    expect(formatValue(0)).toBe("0");
    expect(formatValue(12345.678)).toBe("12,350");
    expect(formatValue(0.123456)).toBe("0.1235");
    expect(formatValue(1.5e13)).toMatch(/E/i);
  });
});
