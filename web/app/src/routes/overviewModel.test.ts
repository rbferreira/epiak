// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { Forecast } from "./forecast-data";
import { alertAction, checkCounter, lastEnded, nearestForecast, severitySplit, watched } from "./overviewModel";

const fc = (host: string, crosses_at: string): Forecast => ({
  host,
  threshold: "disk",
  mountpoint: "/",
  value: 80,
  limit: 90,
  slope_per_day: 1,
  r2: 0.9,
  crosses_at,
  computed_at: "2026-11-29T00:00:00Z",
});

describe("lastEnded", () => {
  const image = { id: 12, root_name: "@image", title: "The container obsnew on the host flow was updated to a new image", closing: "Only an informative record", resolution: "noted", resolved_at: "2026-11-27T10:00:00Z" };
  it("is the one that ended last, not the one opened last, in the sentence of how it ended", () => {
    const got = lastEnded([
      { id: 9, root_name: "a", resolved_at: "2026-11-20T10:00:00Z" },
      { id: 4, root_name: "b", title: "The host b is down", closing: "The host b answers again", resolution: "recovered", resolved_at: "2026-11-25T10:00:00Z" },
      { id: 11, root_name: "c", resolved_at: null },
      { id: 13, root_name: "d", resolution: "merged", resolved_at: "2026-11-26T10:00:00Z" },
      image,
    ]);
    expect(got).toEqual({ id: 4, says: "The host b answers again", at: "2026-11-25T10:00:00Z" });
  });
  it("says what happened, and not that it was resolved, when there are only notices", () => {
    expect(lastEnded([image])).toEqual({ id: 12, says: image.title, at: image.resolved_at });
  });
  it("is nothing when none ended", () => {
    expect(lastEnded([])).toBeNull();
    expect(lastEnded([{ id: 1, root_name: "a", resolved_at: null }])).toBeNull();
  });
});

describe("nearestForecast", () => {
  it("is the one that crosses first", () => {
    expect(nearestForecast([fc("a", "2026-12-20T00:00:00Z"), fc("b", "2026-12-05T00:00:00Z")])?.host).toBe("b");
  });
  it("is nothing without a forecast", () => {
    expect(nearestForecast([])).toBeNull();
  });
});

describe("checkCounter", () => {
  it("counts every check, a host's own among them, with the failing ones out of the ok", () => {
    expect(checkCounter({ checks: 33, checks_up: 32, objects: [] })).toEqual({ up: 32, all: 33 });
  });
  it("falls back to the standalone rows when the server does not say", () => {
    const objects = [
      { key: "check:1", name: "a", kind: "check" as const, state: "up", problems: 0 },
      { key: "check:2", name: "b", kind: "check" as const, state: "down", problems: 0 },
      { key: "host:x", name: "x", kind: "host" as const, state: "up", problems: 0 },
    ];
    expect(checkCounter({ objects })).toEqual({ up: 1, all: 2 });
  });
});

describe("watched", () => {
  const rows = [{ kind: "host" }, { kind: "host" }, { kind: "check" }, { kind: "target" }] as never;
  it("counts the hosts, and every check there is, not only the standalone ones", () => {
    expect(watched(rows, 9)).toEqual({ hosts: 2, checks: 9 });
  });
  it("never says fewer checks than the rows show", () => {
    expect(watched(rows, undefined)).toEqual({ hosts: 2, checks: 1 });
    expect(watched(rows, 0)).toEqual({ hosts: 2, checks: 1 });
  });
});

describe("alertAction", () => {
  const rows = [
    { name: "web 1", kind: "host" as const, alerts: [7] },
    { name: "db1", kind: "host" as const },
  ];
  it("opens the check of a failing check", () => {
    expect(alertAction({ id: 1, root: "check:12" }, rows)).toEqual({ kind: "check", to: "/checks/12" });
  });
  it("opens the host of a host or its agent", () => {
    expect(alertAction({ id: 1, root: "host:db1" }, rows)).toEqual({ kind: "host", to: "/hosts/db1" });
    expect(alertAction({ id: 1, root: "agent:web 1" }, rows)).toEqual({ kind: "host", to: "/hosts/web%201" });
  });
  it("opens the charts of the host whose metric went past its limit", () => {
    expect(alertAction({ id: 7, root: "threshold:r3/abc" }, rows)).toEqual({ kind: "chart", to: "/hosts/web%201" });
  });
  it("has none when the series' host is unknown or the object has no screen", () => {
    expect(alertAction({ id: 8, root: "threshold:r3/abc" }, rows)).toBeNull();
    expect(alertAction({ id: 1, root: "target:node" }, rows)).toBeNull();
  });
});

describe("severitySplit", () => {
  it("counts open incidents in severity order with the top severity first", () => {
    expect(severitySplit([{ severity: "high" }, { severity: "critical" }, { severity: "critical" }, { severity: "low" }])).toEqual({
      top: "critical",
      counts: [
        { severity: "critical", count: 2 },
        { severity: "high", count: 1 },
        { severity: "low", count: 1 },
      ],
    });
  });
  it("returns null when there are no open incidents", () => {
    expect(severitySplit([])).toBeNull();
  });
});
