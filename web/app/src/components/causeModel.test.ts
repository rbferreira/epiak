// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { answerNotes, checkFirstText, factLink, factWords, formatClaimIndex, reasoningCounts, type ModelAnswer } from "./causeModel";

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

describe("reasoning helpers", () => {
  it("counts claims and cited facts across all claims", () => {
    const f = (id: string) => ({ id, kind: "event", at: null, text: id });
    expect(
      reasoningCounts([
        { text: "one", facts: [f("event:1"), f("event:2")] },
        { text: "two", facts: [f("object:host:web1")] },
      ]),
    ).toEqual({ claims: 2, facts: 3 });
    expect(reasoningCounts([])).toEqual({ claims: 0, facts: 0 });
  });
  it("extracts check_first when present and ignores absent or blank values", () => {
    expect(checkFirstText({})).toBeNull();
    expect(checkFirstText({ check_first: null })).toBeNull();
    expect(checkFirstText({ check_first: "   " })).toBeNull();
    expect(checkFirstText({ check_first: " Check the uplink switch firmware. " })).toBe("Check the uplink switch firmware.");
  });
  it("formats two-digit claim indices", () => {
    expect([formatClaimIndex(0), formatClaimIndex(9)]).toEqual(["01", "10"]);
  });
});
