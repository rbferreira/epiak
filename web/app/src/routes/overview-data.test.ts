// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { allWell, filtered, labelChoices, ordered, type OverviewRow } from "./overview-data";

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

describe("allWell", () => {
  it("is false with any incident or failure", () => {
    expect(allWell({ counts: { up: 3 }, incidents: [], objects: [] })).toBe(true);
    expect(allWell({ counts: { up: 3, down: 1 }, incidents: [], objects: [] })).toBe(false);
  });
});
