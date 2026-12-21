// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { inView, listViews, readIncidentsState, resolvedDetail, resolvedList, viewCounts, writeIncidentsState } from "./incidents-data";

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
    expect(s).toEqual({ range: { preset: "7d" }, search: "", severity: "", view: "open" });
    expect(writeIncidentsState(s)).toEqual(new URLSearchParams());
  });
  it("round-trips a preset, a search and a severity", () => {
    const state = { range: { preset: "30d" as const }, search: "db", severity: "high" as const, view: "open" as const };
    const q = writeIncidentsState(state);
    expect(q.toString()).toBe("period=30d&q=db&severity=high");
    expect(readIncidentsState(q)).toEqual(state);
  });
  it("round-trips a custom period and ignores a bad one", () => {
    const from = new Date("2026-11-01T00:00:00Z");
    const to = new Date("2026-11-05T00:00:00Z");
    const q = writeIncidentsState({ range: { from, to }, search: "", severity: "", view: "open" });
    expect(readIncidentsState(q).range).toEqual({ from, to });
    expect(readIncidentsState(new URLSearchParams("from=2026-11-05T00:00:00Z&to=2026-11-01T00:00:00Z")).range).toEqual({ preset: "7d" });
    expect(readIncidentsState(new URLSearchParams("period=forever&severity=loud"))).toEqual({ range: { preset: "7d" }, search: "", severity: "", view: "open" });
  });
  it("carries the timeline view in the link", () => {
    const state = readIncidentsState(new URLSearchParams("view=timeline&period=24h"));
    expect(state.view).toBe("timeline");
    expect(writeIncidentsState(state).get("view")).toBe("timeline");
  });
  it("opens on Open, and carries every other view in the link", () => {
    expect(readIncidentsState(new URLSearchParams("view=other")).view).toBe("open");
    expect(writeIncidentsState(readIncidentsState(new URLSearchParams("view=open&q=db"))).toString()).toBe("q=db");
    for (const v of listViews.filter((v) => v !== "open")) {
      const state = readIncidentsState(new URLSearchParams(`view=${v}`));
      expect(state.view).toBe(v);
      expect(writeIncidentsState(state).toString()).toBe(`view=${v}`);
    }
  });
  it("reads the old ?state=all, which listed both, as All, and writes it the new way", () => {
    const state = readIncidentsState(new URLSearchParams("state=all&period=30d"));
    expect(state.view).toBe("all");
    expect(writeIncidentsState(state).toString()).toBe("period=30d&view=all");
    // A view named in the link wins over the old parameter.
    expect(readIncidentsState(new URLSearchParams("state=all&view=resolved")).view).toBe("resolved");
    expect(readIncidentsState(new URLSearchParams("state=open")).view).toBe("open");
    // The page before it had views listed open and resolved together under the name "list".
    expect(readIncidentsState(new URLSearchParams("view=list")).view).toBe("all");
  });
});

describe("what each view shows", () => {
  const opened = (id: number, name: string, severity: string, at: string, by: string | null = null, reason = "down") => ({
    id,
    root_name: name,
    severity,
    reason,
    opened_at: at,
    acknowledged_by: by,
  });
  const open = [
    opened(1, "web1", "high", "2026-12-03T07:00:00Z", "ana"),
    opened(2, "db1", "critical", "2026-12-03T08:00:00Z"),
    opened(3, "web2", "high", "2026-12-03T06:00:00Z", null, "disk full"),
    opened(4, "port", "medium", "2026-12-03T03:00:00Z"),
  ];
  const resolved = [inc(10, "web1", "high", "2026-12-01T02:00:00Z"), inc(11, "db1", "critical", "2026-12-02T00:00:00Z", "disk full")];
  const ids = (rows: { id: number }[] | null) => rows?.map((r) => r.id) ?? null;

  it("counts every view from the two lists, whatever the filter", () => {
    expect(viewCounts(open, resolved)).toEqual({ open: 4, nobody: 3, resolved: 2, all: 6 });
    expect(viewCounts([], [])).toEqual({ open: 0, nobody: 0, resolved: 0, all: 0 });
  });
  it("Open: the open ones, most severe first then oldest first, and no resolved list", () => {
    const v = inView("open", open, resolved, "", "");
    expect(ids(v.open)).toEqual([2, 3, 1, 4]);
    expect(v.resolved).toBeNull();
  });
  it("Nobody on it: only the open ones nobody took", () => {
    expect(ids(inView("nobody", open, resolved, "", "").open)).toEqual([2, 3, 4]);
    expect(inView("nobody", open, resolved, "", "").resolved).toBeNull();
  });
  it("Resolved: only the resolved ones, latest first", () => {
    const v = inView("resolved", open, resolved, "", "");
    expect(v.open).toBeNull();
    expect(ids(v.resolved)).toEqual([11, 10]);
  });
  it("All: both lists", () => {
    const v = inView("all", open, resolved, "", "");
    expect(ids(v.open)).toEqual([2, 3, 1, 4]);
    expect(ids(v.resolved)).toEqual([11, 10]);
  });
  it("applies the search and the severity to the open ones and to the resolved ones", () => {
    expect(ids(inView("all", open, resolved, "", "high").open)).toEqual([3, 1]);
    expect(ids(inView("all", open, resolved, "", "high").resolved)).toEqual([10]);
    expect(ids(inView("all", open, resolved, "DISK", "").open)).toEqual([3]);
    expect(ids(inView("all", open, resolved, "DISK", "").resolved)).toEqual([11]);
    expect(ids(inView("nobody", open, resolved, "web", "high").open)).toEqual([3]);
    expect(ids(inView("open", open, resolved, "web", "critical").open)).toEqual([]);
  });
  it("leaves the lists it was given as they were", () => {
    inView("all", open, resolved, "", "");
    expect(open.map((r) => r.id)).toEqual([1, 2, 3, 4]);
    expect(resolved.map((r) => r.id)).toEqual([10, 11]);
  });
});

// Spec 117: an info incident someone has seen stays among the open ones; "Nobody on it" keeps only
// what waits for someone.
describe("an info incident that was seen", () => {
  const opened = (id: number, severity: string, by: string | null) => ({
    id,
    root_name: "n" + id,
    severity,
    reason: "r",
    opened_at: "2026-12-21T10:00:00Z",
    acknowledged_by: by,
  });
  const open = [opened(1, "info", "alex"), opened(2, "info", null), opened(3, "high", null)];
  const ids = (rows: { id: number }[] | null) => rows?.map((r) => r.id) ?? null;

  it("is still counted and listed as open, and out of Nobody on it", () => {
    expect(viewCounts(open, [])).toEqual({ open: 3, nobody: 2, resolved: 0, all: 3 });
    expect(ids(inView("open", open, [], "", "").open)).toEqual([3, 1, 2]);
    expect(ids(inView("nobody", open, [], "", "").open)).toEqual([3, 2]);
    expect(ids(inView("open", open, [], "", "info").open)).toEqual([1, 2]);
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

describe("resolvedDetail", () => {
  it("strips the shared subject prefix from a recovery sentence so the row says its subject once", () => {
    expect(
      resolvedDetail({
        root_name: "proxy1/https",
        title: "A checagem https de proxy1 está falhando",
        closing: "A checagem https de proxy1 voltou a passar",
        reason: "502",
      }),
    ).toBe("voltou a passar");
    expect(
      resolvedDetail({
        root_name: "web1",
        title: "The host web1 stopped answering",
        closing: "The host web1 is answering again",
        reason: "no reply",
      }),
    ).toBe("is answering again");
  });

  it("drops the detail when it only repeats the title and keeps a distinct reason", () => {
    expect(
      resolvedDetail({
        root_name: "docker1/web",
        title: "Container web was updated",
        closing: "Container web was updated",
        reason: "",
      }),
    ).toBeNull();
    expect(
      resolvedDetail({
        root_name: "web1",
        title: "Low memory on web1",
        reason: "4.2% (limit 5%)",
      }),
    ).toBe("4.2% (limit 5%)");
  });
});
