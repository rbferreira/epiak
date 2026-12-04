// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { endFor, request, standing, type MaintWindow } from "./maintenance-data";

const win = (extra: Partial<MaintWindow>): MaintWindow => ({
  id: 1,
  object: "host:ops-dashboard",
  kind: "switch",
  starts_at: "2026-11-14T11:00:00Z",
  ends_at: null,
  note: "",
  version: 1,
  active_now: true,
  ...extra,
});

describe("endFor", () => {
  const now = new Date("2026-11-14T22:30:00Z");
  it("adds hours", () => {
    expect(endFor("1h", now, true, null)?.toISOString()).toBe("2026-11-14T23:30:00.000Z");
    expect(endFor("4h", now, true, null)?.toISOString()).toBe("2026-11-15T02:30:00.000Z");
  });
  it("means the next calendar day at 08:00, even before 08:00", () => {
    expect(endFor("tomorrow", now, true, null)?.toISOString()).toBe("2026-11-15T08:00:00.000Z");
    expect(endFor("tomorrow", new Date("2026-11-14T03:00:00Z"), true, null)?.toISOString()).toBe("2026-11-15T08:00:00.000Z");
    expect(endFor("tomorrow", new Date("2026-12-31T20:00:00Z"), true, null)?.toISOString()).toBe("2027-01-01T08:00:00.000Z");
  });
  it("in the browser's zone it is 08:00 there", () => {
    expect(endFor("tomorrow", now, false, null)?.getHours()).toBe(8);
  });
  it("has no end when open, and reads the custom one", () => {
    expect(endFor("open", now, true, null)).toBeNull();
    expect(endFor("custom", now, true, "2026-11-20T10:00:00Z")?.toISOString()).toBe("2026-11-20T10:00:00.000Z");
    expect(endFor("custom", now, true, null)).toBeNull();
  });
  it("parses a datetime-local custom end in UTC when the screen is in UTC, and local time otherwise", () => {
    expect(endFor("custom", now, true, "2026-11-20T10:00")?.toISOString()).toBe("2026-11-20T10:00:00.000Z");
    const local = endFor("custom", now, false, "2026-11-20T10:00");
    expect(local?.getFullYear()).toBe(2026);
    expect(local?.getMonth()).toBe(10);
    expect(local?.getDate()).toBe(20);
    expect(local?.getHours()).toBe(10);
    expect(local?.getMinutes()).toBe(0);
  });
});

describe("request", () => {
  const now = new Date("2026-11-14T12:00:00Z");
  it("is a switch with no end", () => {
    expect(request("host:a", "open", now, true, null, "n")).toEqual({ body: { object: "host:a", kind: "switch", active: true, note: "n" } });
  });
  it("is a one-off window from now", () => {
    expect(request("check:3", "1h", now, true, null, "")).toEqual({
      body: { object: "check:3", kind: "once", starts_at: "2026-11-14T12:00:00.000Z", ends_at: "2026-11-14T13:00:00.000Z", note: "" },
    });
  });
  it("refuses a custom end that is missing or not in the future", () => {
    expect(request("host:a", "custom", now, true, null, "")).toEqual({ problem: "no_end" });
    expect(request("host:a", "custom", now, true, "not a date", "")).toEqual({ problem: "no_end" });
    expect(request("host:a", "custom", now, true, "2026-11-14T11:00:00Z", "")).toEqual({ problem: "past" });
  });
});

describe("standing", () => {
  it("is not in maintenance with no window and an ordinary state", () => {
    expect(standing([], "host:a", "up", false)).toEqual({ why: null, endable: [], until: null });
  });
  it("lets a running switch or one-off window be ended", () => {
    const s = standing([win({ id: 1 }), win({ id: 2, kind: "once", ends_at: "2026-11-14T13:43:00Z" })], "host:ops-dashboard", "maintenance", false);
    expect(s.why).toBe("window");
    expect(s.endable.map((w) => w.id)).toEqual([1, 2]);
    expect(s.until).toBeNull(); // one of them has no end
  });
  it("knows when it ends", () => {
    const s = standing([win({ kind: "once", ends_at: "2026-11-14T13:43:00Z" }), win({ id: 2, kind: "once", ends_at: "2026-11-14T12:10:00Z" })], "host:ops-dashboard", "maintenance", false);
    expect(s.until).toBe("2026-11-14T13:43:00Z");
  });
  it("ignores windows of other objects and windows not running", () => {
    expect(standing([win({ object: "host:b" }), win({ active_now: false })], "host:ops-dashboard", "up", false).why).toBeNull();
  });
  it("sends a recurring window to the Maintenance screen", () => {
    const s = standing([win({ kind: "weekly" })], "host:ops-dashboard", "maintenance", false);
    expect(s.why).toBe("recurring");
    expect(s.endable).toEqual([]);
  });
  it("says an On-demand guest follows its machine, which is not a window", () => {
    expect(standing([], "host:ops-dashboard", "maintenance", true).why).toBe("on_demand");
  });
  it("says maintenance that comes from somewhere else", () => {
    expect(standing([], "host:ops-dashboard", "maintenance", false).why).toBe("inherited");
  });
});
