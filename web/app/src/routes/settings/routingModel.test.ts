// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { blankSchedule, formatLabels, memberLabel, move, parseLabels, removeSchedule, renameSchedule, toBody, toDraft, toggle, type Routing } from "./routingModel";

const sample: Routing = {
  rules: [
    { severities: ["critical"], labels: { env: "prod" }, channels: ["tg"], on_call: ["weekly"] },
    { severities: [], labels: {}, channels: ["mail"], on_call: [] },
  ],
  schedules: [{ name: "weekly", timezone: "UTC", weekday: 1, handover: "09:00", starts_on: "2026-11-02", members: [{ user: "ana", channels: ["tg"] }, { channels: ["mail"] }] }],
};

describe("labels", () => {
  it("reads key=value pairs and bare keys", () => {
    expect(parseLabels("env=prod, tier ,  role = db\n")).toEqual({ env: "prod", tier: "", role: "db" });
    expect(parseLabels("  ")).toEqual({});
  });
  it("writes them back the same way", () => {
    expect(formatLabels({ env: "prod", tier: "" })).toBe("env=prod, tier");
  });
});

describe("draft", () => {
  it("round trips what the API sent", () => {
    expect(toBody(toDraft(sample))).toEqual(sample);
  });
  it("sends the labels as typed", () => {
    const d = toDraft(sample);
    d.rules = d.rules.map((r, i) => (i === 1 ? { ...r, labels: "env=dev" } : r));
    expect(toBody(d).rules[1]?.labels).toEqual({ env: "dev" });
  });
});

describe("lists", () => {
  it("moves an item and stops at the ends", () => {
    expect(move([1, 2, 3], 0, 1)).toEqual([2, 1, 3]);
    expect(move([1, 2, 3], 0, -1)).toEqual([1, 2, 3]);
    expect(move([1, 2, 3], 2, 1)).toEqual([1, 2, 3]);
  });
  it("toggles a value", () => {
    expect(toggle(["a"], "b")).toEqual(["a", "b"]);
    expect(toggle(["a", "b"], "a")).toEqual(["b"]);
  });
});

describe("schedules", () => {
  it("renames a schedule in the rules that use it", () => {
    const d = renameSchedule(toDraft(sample), 0, "night");
    expect(d.schedules[0]?.name).toBe("night");
    expect(d.rules[0]?.on_call).toEqual(["night"]);
  });
  it("does not move another schedule's rules when a name is typed through theirs", () => {
    const first = sample.schedules[0] as Routing["schedules"][number];
    const two: Routing = {
      rules: [
        { severities: [], labels: {}, channels: ["tg"], on_call: ["oncall"] },
        { severities: [], labels: {}, channels: ["tg"], on_call: ["oncall-2"] },
      ],
      schedules: [
        { ...first, name: "oncall" },
        { ...first, name: "oncall-2" },
      ],
    };
    let d = toDraft(two);
    for (const typed of ["oncall-", "oncall-2", "oncall-2x"]) d = renameSchedule(d, 0, typed);
    const body = toBody(d);
    expect(body.schedules.map((s) => s.name)).toEqual(["oncall-2x", "oncall-2"]);
    expect(body.rules.map((r) => r.on_call)).toEqual([["oncall-2x"], ["oncall-2"]]);
  });
  it("removes a schedule from the rules that use it", () => {
    const d = removeSchedule(toDraft(sample), 0);
    expect(d.schedules).toEqual([]);
    expect(d.rules[0]?.on_call).toEqual([]);
  });
  it("starts a new one on Monday morning with one empty person", () => {
    expect(blankSchedule("a", "UTC")).toMatchObject({ weekday: 1, handover: "09:00", members: [{ channels: [] }] });
  });
  it("labels a person by user, else by first channel", () => {
    expect(memberLabel({ user: "ana", channels: ["tg"] })).toBe("ana");
    expect(memberLabel({ channels: ["mail"] })).toBe("mail");
  });
});
