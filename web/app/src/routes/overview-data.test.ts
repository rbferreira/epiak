// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { activeAlerts, allWell, filtered, labelChoices, nextLeave, SEEN_STAYS_MS, ordered, type OverviewRow } from "./overview-data";

const row = (name: string, state: string, extra: Partial<OverviewRow> = {}): OverviewRow => ({
  key: "host:" + name,
  name,
  kind: "host",
  state,
  problems: 0,
  ...extra,
});

describe("ordered", () => {
  it("puts problems first, maintenance after what is up, then by name", () => {
    const rows = [
      row("a-up", "up"),
      row("b-maint", "maintenance"),
      row("c-down", "down"),
      row("d-partly", "up", { problems: 2 }),
      row("e-impacted", "impacted"),
      row("f-unknown", "unknown"),
      row("a-down", "down"),
      row("0-off", "disabled"),
    ];
    expect(ordered(rows).map((r) => r.name)).toEqual([
      "a-down", "c-down", "e-impacted", "d-partly", "f-unknown", "a-up", "b-maint", "0-off",
    ]);
  });
  it("puts a machine that restarts with maintenance, never among the problems (spec 116)", () => {
    const rows = [row("a-up", "up"), row("b-restart", "restarting"), row("c-maint", "maintenance"), row("d-down", "down"), row("0-off", "disabled")];
    expect(ordered(rows).map((r) => r.name)).toEqual(["d-down", "a-up", "b-restart", "c-maint", "0-off"]);
  });
});

describe("filtered", () => {
  const rows = [
    row("web1", "up", { labels: { site: "rio" } }),
    row("web2", "up", { labels: { site: "sp" } }),
    row("db1", "up", { labels: { site: "rio", role: "db" } }),
  ];
  it("searches by part of the name, ignoring case", () => {
    expect(filtered(rows, "WEB", "").map((r) => r.name)).toEqual(["web1", "web2"]);
  });
  it("filters by a label", () => {
    expect(filtered(rows, "", "site=rio").map((r) => r.name)).toEqual(["web1", "db1"]);
    expect(filtered(rows, "web", "site=rio").map((r) => r.name)).toEqual(["web1"]);
  });
  it("offers each label value once", () => {
    expect(labelChoices(rows)).toEqual(["role=db", "site=rio", "site=sp"]);
  });
});

// Spec 117: an info incident someone has seen stays among the active alerts for a minute from its
// acknowledgment, then is no active alert; it stays open.
describe("activeAlerts", () => {
  const seen = "2026-12-21T10:50:00Z";
  const at = Date.parse(seen);
  const i = (id: number, severity: string, by: string | null, when: string | null = seen) => ({ id, severity, acknowledged_by: by, acknowledged_at: by ? when : null });
  const list = [i(1, "info", "alex"), i(2, "info", null), i(3, "high", null), i(4, "high", "ana"), i(5, "critical", null)];
  const ids = (now: number) => activeAlerts(list, now).map((x) => x.id);

  it("names the minute once", () => {
    expect(SEEN_STAYS_MS).toBe(60_000);
  });
  it("keeps a seen info incident at 0 s and 59 s, and drops it at 61 s", () => {
    expect(ids(at)).toEqual([1, 2, 3, 4, 5]);
    expect(ids(at + 59_000)).toEqual([1, 2, 3, 4, 5]);
    expect(ids(at + 61_000)).toEqual([2, 3, 4, 5]);
  });
  it("lists a high incident someone is on at every time, as before", () => {
    for (const s of [0, 59, 61, 3600]) expect(ids(at + s * 1000)).toContain(4);
  });
  it("counts an info incident seen with no time as seen long ago", () => {
    const old = [{ id: 1, severity: "info", acknowledged_by: "alex" }];
    expect(activeAlerts(old, at)).toEqual([]);
  });
  it("leaves the list it was given as it was", () => {
    activeAlerts(list, at + 61_000);
    expect(list).toHaveLength(5);
  });
  it("tells when the next seen info incident leaves", () => {
    expect(nextLeave(list, at)).toBe(at + 60_000);
    expect(nextLeave(list, at + 60_000)).toBeNull();
    const two = [i(1, "info", "alex", "2026-12-21T10:50:30Z"), i(2, "info", "ana")];
    expect(nextLeave(two, at)).toBe(at + 60_000);
    expect(nextLeave(two, at + 61_000)).toBe(at + 90_000);
    expect(nextLeave([i(3, "high", "ana")], at)).toBeNull();
  });
  it("makes the network well when only a seen info incident is open, once its minute is over", () => {
    const incident = { id: 1, root: "x", root_name: "x", severity: "info", state: "open", reason: "", maintenance: false, impacted_count: 0, opened_at: "2026-12-21T10:00:00Z" };
    const seenBy = { ...incident, acknowledged_by: "alex", acknowledged_at: seen };
    expect(allWell({ counts: { up: 3 }, incidents: [seenBy], objects: [] }, at + 30_000)).toBe(false);
    expect(allWell({ counts: { up: 3 }, incidents: [seenBy], objects: [] }, at + 61_000)).toBe(true);
    expect(allWell({ counts: { up: 3 }, incidents: [{ ...incident, acknowledged_by: null }], objects: [] }, at + 61_000)).toBe(false);
  });
});

describe("allWell", () => {
  it("is false with any incident or failure", () => {
    expect(allWell({ counts: { up: 3 }, incidents: [], objects: [] })).toBe(true);
    expect(allWell({ counts: { up: 3, down: 1 }, incidents: [], objects: [] })).toBe(false);
    expect(allWell({ counts: { up: 3, restarting: 2 }, incidents: [], objects: [] })).toBe(true); // as in maintenance
  });
});
