// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { calendarDays, dayKey, fromLocalInput, objectLink, openOn, phaseGroups, phaseOf, toLocalInput, until, viewCounts, type Listed } from "./maintenanceModel";

const now: Listed = { id: 1, object: "host:b", kind: "switch", active_now: true };
const soon: Listed = { id: 2, object: "host:a", kind: "weekly", next_start: "2026-12-01T02:00:00Z" };
const later: Listed = { id: 3, object: "host:c", kind: "weekly", next_start: "2026-12-05T02:00:00Z" };
const over: Listed = { id: 4, object: "check:12", kind: "once", ends_at: "2026-11-14T13:00:00Z" };
const older: Listed = { id: 5, object: "host:ic", kind: "once", ends_at: "2026-10-28T11:00:00Z" };
const name = (o: string) => o;

describe("maintenance views", () => {
  it("split the windows into now, planned and ended", () => {
    expect([now, soon, over].map(phaseOf)).toEqual(["now", "next", "ended"]);
    expect(viewCounts([now, soon, later, over, older])).toEqual({ current: 3, ended: 2, all: 5, now: 1, next: 2 });
  });
  it("open on what runs and is planned, or on all when nothing is", () => {
    expect(openOn([over, soon])).toBe("current");
    expect(openOn([over, older])).toBe("all");
  });
  it("group in a fixed order, the next start first and the last ended first", () => {
    const g = phaseGroups([older, later, over, soon, now], "all", name);
    expect(g.map((x) => [x.phase, x.windows.map((w) => w.id)])).toEqual([["now", [1]], ["next", [2, 3]], ["ended", [4, 5]]]);
    expect(phaseGroups([older, soon], "current", name).map((x) => x.phase)).toEqual(["next"]);
    expect(phaseGroups([older, soon], "ended", name).map((x) => x.phase)).toEqual(["ended"]);
  });
  it("link to the host or the check", () => {
    expect(objectLink("host:ops-dashboard")).toBe("/hosts/ops-dashboard");
    expect(objectLink("check:12")).toBe("/checks/12");
  });
  it("say how long until a start", () => {
    const t0 = Date.parse("2026-11-28T00:00:00Z");
    expect(until("2026-12-01T02:00:00Z", t0, "en")).toMatch(/^in 3 /);
    expect(until("2026-11-28T02:00:00Z", t0, "en")).toMatch(/^in 2 h/);
  });
});

describe("maintenance calendar days", () => {
  it("builds 30 consecutive UTC calendar days and keys runs in UTC", () => {
    const start = new Date("2026-11-01T00:30:00Z");
    const days = calendarDays(start, 30, "UTC");
    expect(days).toHaveLength(30);
    expect(days[0]?.key).toBe("2026-11-01");
    expect(days[0]?.day).toBe(1);
    expect(days[29]?.key).toBe("2026-11-30");
    expect(days[29]?.day).toBe(30);
    expect(new Set(days.map((d) => d.key)).size).toBe(30);
    expect(dayKey(new Date("2026-11-01T00:30:00Z"), "UTC")).toBe("2026-11-01");
    expect(dayKey(new Date("2026-10-31T23:30:00Z"), "UTC")).toBe("2026-10-31");
  });

  it("produces 30 unique consecutive local days across month and DST boundaries", () => {
    const days = calendarDays(new Date(2026, 9, 20), 30);
    expect(days).toHaveLength(30);
    expect(new Set(days.map((d) => d.key)).size).toBe(30);
    expect(days[0]?.key).toBe("2026-10-20");
    expect(days[29]?.key).toBe("2026-11-18");
  });
});

describe("datetime-local fields", () => {
  it("read and write the zone the screen shows times in, whatever the browser's is", () => {
    expect(fromLocalInput("2026-12-21T02:00", "UTC")).toBe("2026-12-21T02:00:00.000Z");
    expect(toLocalInput("2026-12-21T02:00:00Z", "UTC")).toBe("2026-12-21T02:00");
    expect(fromLocalInput("", "UTC")).toBeNull();
    expect(toLocalInput(null, "UTC")).toBe("");
  });
  it("keeps the browser's zone when none is chosen", () => {
    const iso = "2026-12-21T02:00:00.000Z";
    expect(fromLocalInput(toLocalInput(iso))).toBe(iso);
  });
});
