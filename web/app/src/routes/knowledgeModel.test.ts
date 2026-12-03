// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { Entry } from "../api/knowledge";
import {
  about,
  authorOf,
  foldRuns,
  groupDraftCount,
  groupsFor,
  groupUniformState,
  isPersonKind,
  kindTone,
  openOn,
  pickAll,
  statusOf,
  stripGroupName,
  toggle,
  viewCounts,
  whenOf,
} from "./knowledgeModel";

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

describe("stripGroupName", () => {
  it("drops the group's object name from the start or end when separated", () => {
    expect(stripGroupName("vpn-office: WireGuard tunnel disconnected", "vpn-office")).toBe("WireGuard tunnel disconnected");
    expect(stripGroupName("VPN-OFFICE — endpoint rotated", "vpn-office")).toBe("endpoint rotated");
    expect(stripGroupName("Incident #153: vpn-office", "vpn-office")).toBe("Incident #153");
    expect(stripGroupName("Incidente #412 · vpn-office", "vpn-office")).toBe("Incidente #412");
  });
  it("keeps the original title when it does not repeat the group name or nothing would remain", () => {
    expect(stripGroupName("Draft one", "web1")).toBe("Draft one");
    expect(stripGroupName("web1", "web1")).toBe("web1");
    expect(stripGroupName("web1: ", "web1")).toBe("web1: ");
    expect(stripGroupName("web10: disk full", "web1")).toBe("web10: disk full");
  });
});

describe("foldRuns", () => {
  it("folds three or more consecutive entries of the same kind and state with range and newest age", () => {
    const res = entry(1, { type: "resolution", status: "confirmed", title: "vpn: Fix" });
    const note = entry(2, { type: "note", status: "confirmed", title: "vpn: Note" });
    const r1 = entry(3, { type: "postmortem", status: "draft", title: "Incident #153: vpn", incidents: [153], created_at: "2026-11-01T10:00:00Z" });
    const r2 = entry(4, { type: "postmortem", status: "draft", title: "Incident #200: vpn", incidents: [200], created_at: "2026-11-05T10:00:00Z" });
    const r3 = entry(5, { type: "postmortem", status: "draft", title: "Incident #412: vpn", incidents: [412], created_at: "2026-11-09T10:00:00Z" });

    const items = foldRuns([res, note, r1, r2, r3]);
    expect(items).toHaveLength(3);
    expect(items[0]?.kind).toBe("entry");
    expect(items[1]?.kind).toBe("entry");
    const run = items[2];
    expect(run?.kind).toBe("run");
    if (run?.kind === "run") {
      expect(run.type).toBe("postmortem");
      expect(run.status).toBe("draft");
      expect(run.entries.map((e) => e.id)).toEqual([3, 4, 5]);
      expect(run.newestAt).toBe("2026-11-09T10:00:00Z");
      expect(run.range).toEqual({ from: 153, to: 412 });
    }
  });
  it("leaves two consecutive entries unfolded and splits when kind or state changes", () => {
    const a = entry(1, { type: "note", status: "draft" });
    const b = entry(2, { type: "note", status: "draft" });
    const c = entry(3, { type: "note", status: "confirmed" });
    const items = foldRuns([a, b, c]);
    expect(items.every((x) => x.kind === "entry")).toBe(true);
    expect(items).toHaveLength(3);
  });
  it("parses incident numbers from titles when incidents list is empty, and returns null range when none", () => {
    const notes = [1, 2, 3].map((id) => entry(id, { type: "note", status: "draft", title: `Draft ${id}`, incidents: [] }));
    const folded = foldRuns(notes);
    expect(folded[0]?.kind).toBe("run");
    if (folded[0]?.kind === "run") expect(folded[0].range).toBeNull();
  });
});

describe("kind and group helpers", () => {
  it("distinguishes person-written kinds from incident reports", () => {
    expect(isPersonKind("resolution")).toBe(true);
    expect(isPersonKind("note")).toBe(true);
    expect(isPersonKind("runbook")).toBe(true);
    expect(isPersonKind("known_issue")).toBe(true);
    expect(isPersonKind("postmortem")).toBe(false);
  });
  it("maps each knowledge kind to its mark tone", () => {
    expect(kindTone("resolution")).toBe("s6");
    expect(kindTone("note")).toBe("s1");
    expect(kindTone("runbook")).toBe("s4");
    expect(kindTone("known_issue")).toBe("s2");
    expect(kindTone("postmortem")).toBe("plain");
    expect(kindTone("other")).toBe("plain");
  });
  it("counts drafts in a group", () => {
    expect(groupDraftCount([entry(1, { status: "confirmed" }), entry(2, { status: "draft" }), entry(3, { status: "draft" })])).toBe(2);
    expect(groupDraftCount([entry(1, { status: "confirmed" })])).toBe(0);
  });
  it("reports the shared state when every row of a group matches, and null otherwise", () => {
    expect(groupUniformState([entry(1, { status: "confirmed" }), entry(2, { status: "confirmed" })])).toBe("confirmed");
    expect(groupUniformState([entry(1, { status: "draft" })])).toBe("draft");
    expect(groupUniformState([entry(1, { status: "confirmed" }), entry(2, { status: "archived" })])).toBeNull();
    expect(groupUniformState([])).toBeNull();
  });
});
