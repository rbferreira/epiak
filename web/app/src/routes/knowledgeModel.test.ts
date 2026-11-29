// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { Entry } from "../api/knowledge";
import { about, authorOf, groupsFor, openOn, pickAll, statusOf, toggle, viewCounts, whenOf } from "./knowledgeModel";

const entry = (id: number, over: Partial<Entry> = {}): Entry => ({
  id,
  type: "note",
  title: `entry ${id}`,
  body: "",
  fields: {},
  subjects: ["host:web1"],
  incidents: [],
  status: "confirmed",
  origin: "person",
  created_by: "alex",
  created_at: `2026-11-0${id}T10:00:00Z`,
  confirmed_by: "alex",
  confirmed_at: `2026-11-0${id}T11:00:00Z`,
  updated_by: null,
  updated_at: `2026-11-0${id}T12:00:00Z`,
  version: 1,
  expired: false,
  ...over,
});

describe("the views", () => {
  it("counts the library as what is confirmed and all as every status", () => {
    expect(viewCounts({ drafts: 128, confirmed: 12, archived: 3 })).toEqual({ drafts: 128, library: 12, all: 143 });
  });
  it("opens on the drafts while there are any, then on the library, then on everything", () => {
    expect(openOn({ drafts: 1, confirmed: 12, archived: 0 })).toBe("drafts");
    expect(openOn({ drafts: 0, confirmed: 12, archived: 0 })).toBe("library");
    expect(openOn({ drafts: 0, confirmed: 0, archived: 2 })).toBe("all");
  });
  it("asks the API for the status of the view", () => {
    expect([statusOf("drafts"), statusOf("library"), statusOf("all")]).toEqual(["draft", "confirmed", "all"]);
  });
});

describe("groupsFor", () => {
  it("groups the drafts by what they are about, the oldest first", () => {
    const d = (id: number, host: string) => entry(id, { status: "draft", subjects: ["host:" + host] });
    const groups = groupsFor("drafts", [d(3, "b"), d(1, "a"), d(2, "b")]);
    expect(groups.map((g) => [g.name, g.entries.map((e) => e.id)])).toEqual([
      ["a", [1]],
      ["b", [2, 3]],
    ]);
    expect(groups[0]?.kind).toBe("topic");
  });
  it("groups the library by kind in a fixed order and drops the empty ones", () => {
    const groups = groupsFor("library", [entry(1, { type: "note" }), entry(2, { type: "runbook" }), entry(3, { type: "note" })]);
    expect(groups.map((g) => [g.key, g.entries.length])).toEqual([
      ["runbook", 1],
      ["note", 2],
    ]);
  });
  it("groups everything by status: drafts, library, archived", () => {
    const groups = groupsFor("all", [entry(1, { status: "archived" }), entry(2), entry(3, { status: "draft" })]);
    expect(groups.map((g) => g.key)).toEqual(["draft", "confirmed", "archived"]);
    expect(groups[0]?.kind).toBe("status");
  });
});

describe("a row's facts", () => {
  it("dates a draft from its writing, an entry from its confirmation, an archived one from its archiving", () => {
    expect(whenOf(entry(1, { status: "draft" }))).toBe("2026-11-01T10:00:00Z");
    expect(whenOf(entry(1))).toBe("2026-11-01T11:00:00Z");
    expect(whenOf(entry(1, { status: "archived" }))).toBe("2026-11-01T12:00:00Z");
    expect(whenOf(entry(1, { confirmed_at: null }))).toBe("2026-11-01T12:00:00Z");
  });
  it("says who wrote it", () => {
    expect(authorOf(entry(1))).toEqual({ kind: "person", who: "alex" });
    expect(authorOf(entry(1, { origin: "ai", model: "qwen3.8-max" }))).toEqual({ kind: "ai", model: "qwen3.8-max" });
    expect(authorOf(entry(1, { origin: "mechanical" }))).toEqual({ kind: "mechanical" });
  });
  it("cuts what it applies to, without repeating a name", () => {
    const words = (s: string) => s.replace(/^\w+:/, "");
    expect(about(["host:a", "host:b", "label:role=db", "host:a"], words)).toEqual({ shown: ["a", "b"], more: 1 });
    expect(about([], words)).toEqual({ shown: [], more: 0 });
  });
});

describe("the selection", () => {
  it("toggles one draft without changing the selection it was given", () => {
    const one = new Set([1]);
    expect([...toggle(one, 2)]).toEqual([1, 2]);
    expect([...toggle(one, 1)]).toEqual([]);
    expect([...one]).toEqual([1]);
  });
  it("picks every draft of the list, or none when all are picked", () => {
    expect([...pickAll(new Set([1]), [1, 2, 3])]).toEqual([1, 2, 3]);
    expect([...pickAll(new Set([1, 2, 3]), [1, 2, 3])]).toEqual([]);
    expect([...pickAll(new Set(), [])]).toEqual([]);
  });
});
