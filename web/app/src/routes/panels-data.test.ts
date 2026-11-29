// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { chartKey, filterCandidates, miniLayout, shiftId, splitPanels, type Candidate, type PanelAccess } from "./panels-data";

const panel = (id: number, state: PanelAccess["state"]): PanelAccess => ({ id, name: "p" + id, state, content: "overview", created_by: "admin", created_at: "", last_seen_at: null });

describe("splitPanels", () => {
  it("sets the revoked ones apart and keeps the order", () => {
    const { live, revoked } = splitPanels([panel(1, "claimed"), panel(2, "revoked"), panel(3, "waiting"), panel(4, "expired")]);
    expect(live.map((p) => p.id)).toEqual([1, 3, 4]);
    expect(revoked.map((p) => p.id)).toEqual([2]);
  });
});

describe("shiftId", () => {
  it("moves one place and stops at the ends", () => {
    expect(shiftId([1, 2, 3], 1, -1)).toEqual([2, 1, 3]);
    expect(shiftId([1, 2, 3], 1, 1)).toEqual([1, 3, 2]);
    expect(shiftId([1, 2, 3], 0, -1)).toEqual([1, 2, 3]);
    expect(shiftId([1, 2, 3], 2, 1)).toEqual([1, 2, 3]);
    expect(shiftId([1, 2, 3], 7, -1)).toEqual([1, 2, 3]);
  });
});

describe("miniLayout", () => {
  it("draws the overview alone, tiles alone, or both", () => {
    expect(miniLayout("overview", 5)).toMatchObject({ overview: true, tiles: 0, more: 0 });
    expect(miniLayout("charts", 5)).toMatchObject({ overview: false, tiles: 5, more: 0, columns: 3 });
    expect(miniLayout("charts_alerts", 2)).toMatchObject({ overview: true, tiles: 2, columns: 2 });
  });
  it("leaves out what does not fit and says how many", () => {
    expect(miniLayout("charts", 24)).toMatchObject({ tiles: 9, more: 15 });
    expect(miniLayout("charts", 0)).toMatchObject({ tiles: 0, more: 0 });
    expect(miniLayout("charts", 1).columns).toBe(1);
  });
});

describe("chartKey", () => {
  it("tells a host's chart and a query apart, and the same one twice", () => {
    expect(chartKey({ kind: "host", host: "web1", chart: "cpu" })).toBe(chartKey({ kind: "host", host: "web1", chart: "cpu", expr: "ignored" }));
    expect(chartKey({ kind: "host", host: "web1", chart: "cpu" })).not.toBe(chartKey({ kind: "host", host: "web2", chart: "cpu" }));
    expect(chartKey({ kind: "query", expr: "up" })).not.toBe(chartKey({ kind: "host", host: "up", chart: "" }));
  });
});

describe("filterCandidates", () => {
  const c = (title: string, sub: string): Candidate => ({ key: title + sub, group: "host", title, sub, input: { title, kind: "host", host: sub, chart: "x", period: "6h" } });
  const all = [c("web1 · CPU", "web1"), c("web1 · Memory", "web1"), c("db1 · CPU", "db1")];
  it("needs every word, anywhere, in any case", () => {
    expect(filterCandidates(all, "").length).toBe(3);
    expect(filterCandidates(all, "cpu").map((x) => x.title)).toEqual(["web1 · CPU", "db1 · CPU"]);
    expect(filterCandidates(all, "WEB1 mem").map((x) => x.title)).toEqual(["web1 · Memory"]);
    expect(filterCandidates(all, "nothing")).toEqual([]);
  });
});
