// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import type { Entry, Retrieval, Retrieved } from "../api/knowledge";
import { organizeRetrieval, readableVia, targetOf, webUrl } from "./knowledgeSectionModel";

const entry = (id: number, over: Partial<Entry> = {}): Entry => ({
  id,
  type: "resolution",
  title: `entry ${id}`,
  body: "",
  fields: {},
  subjects: ["host:web1"],
  incidents: [],
  status: "confirmed",
  origin: "person",
  created_by: "alex",
  created_at: "2026-12-01T10:00:00Z",
  confirmed_by: "alex",
  confirmed_at: "2026-12-01T10:00:00Z",
  updated_by: null,
  updated_at: "2026-12-01T10:00:00Z",
  version: 1,
  expired: false,
  ...over,
});

const hit = (id: number, reason: Retrieved["reason"], over: Partial<Entry> = {}, via = "host:web1"): Retrieved => ({
  rank: id,
  reason,
  via,
  entry: entry(id, over),
});

describe("targetOf", () => {
  it("reads host names from host and agent keys, and classifies checks and others", () => {
    expect(targetOf("host:web1")).toEqual({ kind: "host", name: "web1" });
    expect(targetOf("agent:web1")).toEqual({ kind: "host", name: "web1" });
    expect(targetOf("check:42")).toEqual({ kind: "check", name: null });
    expect(targetOf("threshold:1/abc")).toEqual({ kind: "other", name: null });
  });
});

describe("webUrl", () => {
  it("keeps an http or https address with a host and drops everything else", () => {
    expect(webUrl("https://wiki.example.com/runbook")).toBe("https://wiki.example.com/runbook");
    expect(webUrl("http://wiki.example.com/")).toBe("http://wiki.example.com/");
    for (const bad of ["javascript:alert(1)", "data:text/html,x", "https://", "/knowledge/1", "", undefined]) {
      expect(webUrl(bad)).toBeNull();
    }
  });
});

describe("readableVia", () => {
  it("strips internal host, agent and label prefixes", () => {
    expect(readableVia("host:pve1")).toBe("pve1");
    expect(readableVia("agent:web1")).toBe("web1");
    expect(readableVia("label:role=db")).toBe("role=db");
    expect(readableVia("other")).toBe("other");
  });
});

describe("organizeRetrieval", () => {
  it("features the last_time entry at the top and does not repeat it in groups below", () => {
    const r: Retrieval = {
      last_time: [50],
      entries: [
        hit(50, "subject", { title: "web1: no ping", fields: { fix: "update switch firmware" }, subjects: ["host:web1"] }),
        hit(51, "text", { title: "web2: no ping", subjects: ["host:web2"] }, "no ping"),
        hit(52, "text", { type: "postmortem", title: "Incident #167: web2", subjects: ["host:web2"] }, "no ping"),
      ],
    };
    const org = organizeRetrieval(r, "host:web1");
    expect(org.featured?.item.entry.id).toBe(50);
    expect(org.featured?.sameObject).toBe(true);
    expect(org.groups.map((g) => [g.kind, g.entries.map((e) => e.entry.id)])).toEqual([["similar", [51, 52]]]);
  });

  it("excludes the runbook from groups and splits related entries by shared reason", () => {
    const r: Retrieval = {
      last_time: [1],
      entries: [
        hit(1, "subject", { title: "web1: fix", subjects: ["host:web1"] }),
        hit(2, "subject", { type: "note", title: "web1: hardware note", subjects: ["host:web1"] }),
        hit(3, "label", { type: "runbook", title: "Web tier runbook", subjects: ["label:role=web"] }, "label:role=web"),
        hit(4, "neighbour", { type: "note", title: "Switch note 1", subjects: ["host:sw1"] }, "host:sw1"),
        hit(6, "neighbour", { type: "known_issue", title: "Switch note 2", subjects: ["host:sw1"] }, "host:sw1"),
        hit(7, "label", { type: "note", title: "Web tier note", subjects: ["label:role=web"] }, "label:role=web"),
        hit(5, "text", { title: "nas2: no ping", subjects: ["host:nas2"] }, "no ping"),
      ],
    };
    const org = organizeRetrieval(r, "host:web1");
    expect(org.featured?.item.entry.id).toBe(1);
    expect(org.runbook?.id).toBe(3);
    expect(org.groups.map((g) => [g.kind, g.reason, g.via, g.entries.map((e) => e.entry.id)])).toEqual([
      ["direct", undefined, undefined, [2]],
      ["related", "neighbour", "sw1", [4, 6]],
      ["related", "label", "role=web", [7]],
      ["similar", undefined, undefined, [5]],
    ]);
  });

  it("drops a group left empty once its only entry is shown in the runbook strip", () => {
    const r: Retrieval = {
      last_time: [],
      entries: [hit(9, "text", { type: "runbook", title: "Start order after a power cut" }, "power cut")],
    };
    const org = organizeRetrieval(r, "host:db1");
    expect(org.runbook?.id).toBe(9);
    expect(org.groups).toEqual([]);
  });

  it("handles an agent incident matching a host entry and empty retrievals", () => {
    const r: Retrieval = {
      last_time: [10],
      entries: [hit(10, "label", { subjects: ["host:web1"] }, "label:role=web")],
    };
    expect(organizeRetrieval(r, "agent:web1").featured?.sameObject).toBe(true);
    expect(organizeRetrieval(undefined, "host:web1")).toEqual({ featured: null, runbook: null, groups: [] });
  });
});
