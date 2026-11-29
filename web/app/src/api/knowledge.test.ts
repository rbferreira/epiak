// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { why } from "../components/KnowledgeSection";
import { gist, groupDrafts, missing, proposals, subjectLink, subjectWords, topic, withType, type Entry, type EntryInput } from "./knowledge";

const input = (over: Partial<EntryInput> = {}): EntryInput => ({
  type: "resolution",
  title: "NAS drops",
  body: "",
  fields: { symptom: "no reply" },
  subjects: ["host:nas"],
  incidents: [],
  ...over,
});

describe("the entry form's rules", () => {
  it("asks for the fix only to confirm a resolution", () => {
    expect(missing(input(), false)).toEqual([]);
    expect(missing(input(), true)).toEqual(["fix"]);
    expect(missing(input({ fields: { symptom: "x", fix: "reboot" } }), true)).toEqual([]);
  });

  it("asks for a runbook's steps or link, a title and a subject", () => {
    expect(missing(input({ type: "runbook", fields: { when: "db down" } }), true)).toEqual(["steps"]);
    expect(missing(input({ type: "runbook", fields: { when: "db down", url: "https://wiki.example.com" } }), true)).toEqual([]);
    expect(missing(input({ title: " ", subjects: [] }), false)).toEqual(["title", "subjects"]);
  });

  it("drops the fields the new type does not have", () => {
    const changed = withType(input({ fields: { symptom: "no reply", fix: "reboot", cause: "NIC" } }), "known_issue");
    expect(changed.type).toBe("known_issue");
    expect(changed.fields).toEqual({ symptom: "no reply" });
  });
});

describe("what a list shows", () => {
  const entry = (over: Partial<Entry>): Pick<Entry, "type" | "fields" | "body"> => ({ type: "note", fields: {}, body: "", ...over });

  it("shows the fix of a resolution, else its symptom, and the first line only", () => {
    expect(gist(entry({ type: "resolution", fields: { symptom: "down", fix: "reboot the NIC\nthen wait" } }))).toBe("reboot the NIC");
    expect(gist(entry({ type: "resolution", fields: { symptom: "down" } }))).toBe("down");
    expect(gist(entry({ type: "note", body: "\nsecond" }))).toBe("");
    expect(gist(entry({ type: "note", body: "x".repeat(300) })).length).toBe(200);
  });

  it("says why an entry is shown, in words", () => {
    const t = (k: string, o?: Record<string, unknown>) => k + (o ? JSON.stringify(o) : "");
    const e = {} as Entry;
    expect(why(t, { rank: 2, reason: "label", via: "label:role=db", entry: e })).toBe('knowledge.why.label{"label":"role=db"}');
    expect(why(t, { rank: 3, reason: "neighbour", via: "host:sw-2", entry: e })).toBe('knowledge.why.neighbour{"via":"host:sw-2"}');
    expect(why(t, { rank: 4, reason: "text", via: "no reply", entry: e })).toBe("knowledge.why.text");
  });
});

describe("subjects", () => {
  it("proposes the object, its host, the host's labels and its checks, once each", () => {
    expect(proposals("check:12", { name: "web-01", labels: { role: "web" } }, [{ id: 12 }, { id: 13 }])).toEqual([
      "check:12",
      "host:web-01",
      "label:role=web",
      "check:13",
    ]);
    expect(proposals("host:nas")).toEqual(["host:nas"]);
  });

  it("links an object subject to its page", () => {
    expect(subjectLink("host:web 01")).toBe("/hosts/web%2001");
    expect(subjectLink("check:12/blips")).toBe("/checks/12");
    expect(subjectLink("label:role=db")).toBeNull();
    expect(subjectLink("epiak:any")).toBeNull();
  });
});

describe("the review queue", () => {
  const draft = (id: number, title: string, subjects: string[], created_at: string) =>
    ({ id, title, subjects, created_at }) as unknown as Entry;
  const t = (k: string, o?: Record<string, unknown>) => k + (o ? JSON.stringify(o) : "");

  it("names a draft's topic the way a person knows it", () => {
    expect(topic(draft(1, "app-node1/gateway: HTTP 503", ["check:33"], "")).name).toBe("app-node1/gateway");
    expect(topic(draft(2, "Incident #206: app-node1/gateway", ["check:33"], "")).name).toBe("app-node1/gateway");
    expect(topic(draft(3, "@linux_swap_used|app-node3: 91%, limit > 80%", ["threshold:4/f35"], "")).name).toBe("@linux_swap_used|app-node3");
    expect(topic(draft(4, "web-01 down", ["host:web-01"], "")).name).toBe("web-01");
    expect(topic(draft(5, "Epiak: telegram failed", ["epiak:channel/homelab-alerts"], "")).name).toBe("homelab-alerts");
  });

  it("groups drafts about the same thing, oldest first", () => {
    const groups = groupDrafts([
      draft(3, "b: x", ["check:2"], "2026-11-03"),
      draft(1, "a: x", ["check:1"], "2026-11-01"),
      draft(2, "Incident #9: a", ["check:1"], "2026-11-02"),
    ]);
    expect(groups.map((g) => [g.key, g.entries.map((e) => e.id)])).toEqual([
      ["check:1", [1, 2]],
      ["check:2", [3]],
    ]);
  });

  it("writes a subject in words", () => {
    expect(subjectWords(t, "host:web-01")).toBe("web-01");
    expect(subjectWords(t, "check:48/x")).toBe('knowledge.subject.check{"id":"48"}');
    expect(subjectWords(t, "epiak:any")).toBe("knowledge.subject.any");
    expect(subjectWords(t, "threshold:1/abc")).toBe("knowledge.subject.threshold");
  });
});
