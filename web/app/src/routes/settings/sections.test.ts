// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { grouped, sections } from "./sections";

describe("grouped", () => {
  it("puts My settings first, then the groups in order, every section once", () => {
    const g = grouped(sections);
    expect(g.map((x) => x.group)).toEqual([null, "alerts", "access", "system", "plugins", "advanced"]);
    expect(g[0]?.items.map((x) => x.key)).toEqual(["me"]);
    expect(g.flatMap((x) => x.items)).toHaveLength(sections.length);
  });
  it("leaves out a group with nothing to show", () => {
    const g = grouped(sections.filter((x) => !x.admin));
    expect(g.map((x) => x.group)).toEqual([null, "alerts", "access"]);
  });
  it("puts the YAML editor last, under Advanced, for administrators only", () => {
    const advanced = grouped(sections).find((x) => x.group === "advanced");
    expect(advanced?.items.map((x) => x.key)).toEqual(["yaml"]);
    expect(advanced?.items[0]?.admin).toBe(true);
  });
  it("lists Coolify and Epiak itself under System", () => {
    const system = grouped(sections).find((x) => x.group === "system");
    expect(system?.items.map((x) => x.key)).toEqual(expect.arrayContaining(["clusters", "coolify", "ai", "inside"]));
  });
  it("lists Plugins as a group of its own, apart from the system screens (spec 107)", () => {
    const g = grouped(sections);
    expect(g.find((x) => x.group === "plugins")?.items.map((x) => x.to)).toEqual(["/settings/plugins"]);
    expect(g.find((x) => x.group === "system")?.items.map((x) => x.to)).not.toContain("/settings/plugins");
  });
  it("no longer holds the status pages: they are in Charts (spec 107)", () => {
    expect(sections.map((x) => x.to)).not.toContain("/settings/status-pages");
  });
});
