// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { answerNotes, factLink, factWords, type ModelAnswer } from "./causeModel";

describe("factLink", () => {
  it("links each kind of fact to where it lives", () => {
    expect(factLink("incident:41", false)).toBe("/incidents/41");
    expect(factLink("chart:db-01/memory@1793000000", false)).toBe("/hosts/db-01");
    expect(factLink("knowledge:5", false)).toBe("/knowledge/5");
    expect(factLink("object:host:nas1", false)).toBe("/hosts/nas1");
    expect(factLink("impact:check:7", false)).toBe("/checks/7");
    expect(factLink("event:812", false)).toBe("#event-812");
    expect(factLink("host_event:db-01/17", false)).toBe("/hosts/db-01");
  });
  it("links the audit log for administrators only, and nothing it cannot name", () => {
    expect(factLink("audit:7", true)).toBe("/settings/audit");
    expect(factLink("audit:7", false)).toBeNull();
    expect(factLink("object:threshold:12/ab", true)).toBeNull();
    expect(factLink("incident:../x", true)).toBeNull();
    expect(factLink("nothing", true)).toBeNull();
  });
});

describe("factWords", () => {
  it("prefers the rule candidate in the reader's language, never the model's words", () => {
    const f = { id: "audit:7", kind: "audit", at: null, text: "web1 changed by alex" };
    expect(factWords(f, [{ ref: "audit:7", text: "web1 alterado por alex" }])).toBe("web1 alterado por alex");
    expect(factWords(f, [])).toBe("web1 changed by alex");
  });
});

describe("answerNotes", () => {
  const base: ModelAnswer = { summary: "s", confidence: "low", claims: [], dropped: 0, structured: true, model: "m", at: "2026-11-29T10:00:00Z" };
  it("says when nothing is cited and how many claims were left out", () => {
    expect(answerNotes({ ...base, structured: false })).toEqual([{ key: "cause.unstructured" }]);
    expect(answerNotes({ ...base, dropped: 2 })).toEqual([{ key: "cause.no_claims" }, { key: "cause.dropped", count: 2 }]);
    expect(answerNotes({ ...base, claims: [{ text: "c", facts: [] }] })).toEqual([]);
  });
});
