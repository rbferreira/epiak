// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { readIncidentsState, resolvedList, writeIncidentsState } from "./incidents-data";

const inc = (id: number, name: string, severity: string, resolved: string | null, reason = "down") => ({
  id,
  root_name: name,
  severity,
  reason,
  resolved_at: resolved,
});

describe("incidents state in the URL", () => {
  it("is 7 days with no filter by default, and writes nothing", () => {
    const s = readIncidentsState(new URLSearchParams());
    expect(s).toEqual({ range: { preset: "7d" }, search: "", severity: "", view: "list" });
    expect(writeIncidentsState(s)).toEqual(new URLSearchParams());
  });
  it("round-trips a preset, a search and a severity", () => {
    const state = { range: { preset: "30d" as const }, search: "db", severity: "high" as const, view: "list" as const };
    const q = writeIncidentsState(state);
    expect(q.toString()).toBe("period=30d&q=db&severity=high");
    expect(readIncidentsState(q)).toEqual(state);
  });
  it("round-trips a custom period and ignores a bad one", () => {
    const from = new Date("2026-11-01T00:00:00Z");
    const to = new Date("2026-11-05T00:00:00Z");
    const q = writeIncidentsState({ range: { from, to }, search: "", severity: "", view: "list" });
    expect(readIncidentsState(q).range).toEqual({ from, to });
    expect(readIncidentsState(new URLSearchParams("from=2026-11-05T00:00:00Z&to=2026-11-01T00:00:00Z")).range).toEqual({ preset: "7d" });
    expect(readIncidentsState(new URLSearchParams("period=forever&severity=loud"))).toEqual({ range: { preset: "7d" }, search: "", severity: "", view: "list" });
  });
  it("carries the timeline view in the link, and only that view", () => {
    const state = readIncidentsState(new URLSearchParams("view=timeline&period=24h"));
    expect(state.view).toBe("timeline");
    expect(writeIncidentsState(state).get("view")).toBe("timeline");
    expect(readIncidentsState(new URLSearchParams("view=other")).view).toBe("list");
    expect(writeIncidentsState({ ...state, view: "list" }).has("view")).toBe(false);
  });
});

describe("resolvedList", () => {
  const rows = [
    inc(1, "web1", "high", "2026-11-12T02:00:00Z"),
    inc(2, "db1", "critical", "2026-11-13T00:26:00Z"),
    inc(3, "web2", "high", "2026-11-12T02:00:00Z", "disk full"),
    inc(4, "gone", "low", null),
  ];
  it("sorts by resolved time, latest first, ties by id, unresolved last", () => {
    expect(resolvedList(rows, "", "").map((r) => r.id)).toEqual([2, 3, 1, 4]);
  });
  it("filters by severity and by name or reason", () => {
    expect(resolvedList(rows, "", "high").map((r) => r.id)).toEqual([3, 1]);
    expect(resolvedList(rows, "DISK", "").map((r) => r.id)).toEqual([3]);
    expect(resolvedList(rows, "web", "critical")).toEqual([]);
  });
});
