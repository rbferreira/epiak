// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { busiest, byHost, cpuOf, fleet, level, metricQueries, seenByHost, seenQueries, shownState, watchedBy, worst } from "./host-metrics";

const sample = (host: string, value: number, extra: Record<string, string> = {}) => ({ metric: { host, ...extra }, value });

describe("byHost", () => {
  it("lays the answers out per host, keeping the fullest filesystem and its mount", () => {
    const m = byHost(
      [sample("a", 12.5), sample("b", 4)],
      [sample("a", 61)],
      [sample("a", 54, { mountpoint: "/" }), sample("a", 87, { mountpoint: "/var" }), sample("b", 120, { mountpoint: "/" })],
    );
    expect(m.get("a")).toEqual({ cpu: 12.5, memory: 61, disk: 87, diskMount: "/var" });
    expect(m.get("b")).toEqual({ cpu: 4, disk: 100, diskMount: "/" });
  });

  it("ignores samples without a host", () => {
    expect(byHost([{ metric: {}, value: 3 }], [], []).size).toBe(0);
  });
});

describe("level and worst", () => {
  it("is medium past the warning limit and critical past the critical one", () => {
    expect(level("disk", 89)).toBe("ok");
    expect(level("disk", 90)).toBe("warn");
    expect(level("disk", 96)).toBe("crit");
    expect(level("cpu", undefined)).toBe("ok");
  });

  it("orders hosts by their worst number", () => {
    expect(worst({ cpu: 10, memory: 92 })).toBe(1);
    expect(worst({ disk: 99 })).toBe(2);
    expect(worst(undefined)).toBe(0);
  });
});

describe("fleet and busiest", () => {
  const m = byHost([sample("a", 30), sample("b", 10), sample("c", 50)], [sample("a", 40), sample("b", 60)], [sample("b", 70, { mountpoint: "/" })]);

  it("averages CPU and memory, and names the fullest disk", () => {
    const f = fleet(m);
    expect(f.hosts).toBe(3);
    expect(f.cpu).toEqual({ avg: 30, top: "c", topValue: 50 });
    expect(f.memory).toEqual({ avg: 50, top: "b", topValue: 60 });
    expect(f.disk).toEqual({ top: "b", topValue: 70, mount: "/" });
  });

  it("lists the busiest hosts first", () => {
    expect(busiest(m, 2)).toEqual(["c", "a"]);
  });
});

describe("metricQueries", () => {
  it("read a windows_exporter host the way a Linux one (spec 022)", () => {
    expect(metricQueries.cpu).toContain("windows_cpu_time_seconds_total");
    expect(metricQueries.memory).toContain("windows_memory_physical_total_bytes");
    expect(metricQueries.disk).toContain("windows_logical_disk_free_bytes");
    expect(metricQueries.disk).toContain('"mountpoint"');
    expect(seenQueries.last).toContain("windows_cpu_time_seconds_total");
  });
});

describe("cpuOf", () => {
  it("escapes host names for a PromQL regular expression", () => {
    expect(cpuOf(["lab.vm", "web1"])).toContain('host=~"lab\\\\.vm|web1"');
  });
});

describe("seenByHost and watchedBy", () => {
  it("keeps the newest good data and the check types of each host", () => {
    const seen = seenByHost(
      [{ metric: { host: "web1" }, value: 1700000000 }],
      [
        { metric: { host: "web1", type: "ping" }, value: 1 },
        { metric: { host: "web1", type: "local" }, value: 2 },
        { metric: { host: "edge", type: "ping" }, value: 1 },
      ],
    );
    expect(seen.get("web1")?.at).toBe(1700000000000);
    expect(seen.get("edge")?.at).toBeUndefined();
    expect(watchedBy(undefined, seen.get("web1"))).toBe("agent");
    expect(watchedBy(undefined, seen.get("edge"))).toBe("ping");
    expect(watchedBy({ cpu: 3 }, undefined)).toBe("agent");
    expect(watchedBy(undefined, undefined)).toBeUndefined();
  });
});

describe("shownState", () => {
  it("does not say 'no data yet' beside meters that have data", () => {
    expect(shownState("unknown", true)).toBe("reporting");
    expect(shownState("unknown", false)).toBe("unknown");
  });
  it("leaves every state a check has judged as it is", () => {
    for (const st of ["up", "down", "impacted", "maintenance", "disabled"]) expect(shownState(st, true)).toBe(st);
  });
});
