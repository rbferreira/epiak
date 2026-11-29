// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { lines, split, type BulkPlan } from "./bulk-plan";

// A translator that shows the key and its values, so a test sees what was asked for.
const t = (key: string, opts?: Record<string, unknown>) => key + (opts ? " " + JSON.stringify(opts) : "");

const plan: BulkPlan = {
  action: "remove",
  dry_run: true,
  applied: false,
  apply: 1,
  skip: 2,
  items: [
    { object: "host:a", kind: "host", name: "a", status: "apply", takes: { checks: ["ping", "site"], dependents: ["b"], agent: true } },
    { object: "target:epiak", kind: "target", name: "epiak", status: "skip", reason: "builtin_target", takes: {} },
    { object: "host:x", kind: "host", name: "x", status: "skip", reason: "not_found", takes: {} },
  ],
};

describe("split", () => {
  it("keeps the server's order inside each side", () => {
    const s = split(plan);
    expect(s.apply.map((i) => i.name)).toEqual(["a"]);
    expect(s.skip.map((i) => [i.name, i.reason])).toEqual([
      ["epiak", "builtin_target"],
      ["x", "not_found"],
    ]);
  });
});

describe("lines", () => {
  it("lists checks, dependents and agent of a removal, and every open incident", () => {
    const got = lines("remove", { checks: ["ping", "site"], dependents: ["b"], agent: true, incidents: [{ id: 7, name: "a" }, { id: 9, name: "a/site" }], windows: 2, knowledge: 1 }, t);
    expect(got).toEqual([
      'bulk.takes.checks_removed {"count":2,"names":"ping, site"}',
      'bulk.takes.dependents {"count":1,"names":"b"}',
      'bulk.takes.incident {"id":7,"name":"a"}',
      'bulk.takes.incident {"id":9,"name":"a/site"}',
      "bulk.takes.agent",
      'bulk.takes.windows {"count":2}',
      'bulk.takes.knowledge {"count":1}',
    ]);
  });

  it("says a host stops or starts being monitored for a disable or an enable, and what closes", () => {
    expect(lines("disable", { incidents: [{ id: 3, name: "a" }] }, t, "host")).toEqual(["bulk.takes.host_off", 'bulk.takes.incident {"id":3,"name":"a"}']);
    expect(lines("enable", {}, t, "host")).toEqual(["bulk.takes.host_on"]);
  });

  it("says nothing for a check or a target, or for an empty take", () => {
    expect(lines("disable", {}, t, "check")).toEqual([]);
    expect(lines("enable", {}, t, "target")).toEqual([]);
    expect(lines("remove", {}, t)).toEqual([]);
  });
});
