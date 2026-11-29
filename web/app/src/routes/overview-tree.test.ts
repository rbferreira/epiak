// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { buildTree, treeRows, type TreeNode } from "./overview-tree";
import { type OverviewRow } from "./overview-data";

const host = (name: string, state = "up", extra: Partial<OverviewRow> = {}): OverviewRow => ({
  key: "host:" + name,
  name,
  kind: "host",
  state,
  problems: 0,
  ...extra,
});

// names renders the forest as "parent(child(...))" by name, for readable assertions.
const names = (nodes: TreeNode[]): string[] =>
  nodes.map((n) => (n.children.length ? `${n.row.name}[${names(n.children).join(",")}]` : n.row.name));

describe("buildTree", () => {
  it("nests children under their parent and keeps the order of the rows", () => {
    const rows = [host("pve1"), host("vm1"), host("vm2"), host("nas")];
    const parents = (r: OverviewRow) => ({ "host:vm1": ["host:pve1"], "host:vm2": ["host:pve1"] })[r.key] ?? [];
    expect(names(buildTree(rows, parents, () => true))).toEqual(["pve1[vm1,vm2]", "nas"]);
  });

  it("shows an object under each of its parents", () => {
    const rows = [host("db1"), host("cache1"), host("app1")];
    const parents = (r: OverviewRow) => (r.name === "app1" ? ["host:db1", "host:cache1"] : []);
    const forest = buildTree(rows, parents, () => true);
    expect(names(forest)).toEqual(["db1[app1]", "cache1[app1]"]);
    expect(forest[0]?.children[0]?.id).not.toBe(forest[1]?.children[0]?.id);
  });

  it("ignores a parent that is not a row and an object as its own parent", () => {
    const rows = [host("a"), host("b")];
    const parents = (r: OverviewRow) => (r.name === "a" ? ["host:a", "host:gone"] : ["host:a"]);
    expect(names(buildTree(rows, parents, () => true))).toEqual(["a[b]"]);
  });

  it("keeps a match and its ancestors only", () => {
    const rows = [host("pve1"), host("vm1"), host("vm2"), host("nas")];
    const parents = (r: OverviewRow) => (r.name.startsWith("vm") ? ["host:pve1"] : []);
    expect(names(buildTree(rows, parents, (r) => r.name === "vm1"))).toEqual(["pve1[vm1]"]);
    expect(buildTree(rows, parents, () => false)).toEqual([]);
  });

  it("hides the dependents of a match that do not match", () => {
    const rows = [host("pve1"), host("vm1")];
    const parents = (r: OverviewRow) => (r.name === "vm1" ? ["host:pve1"] : []);
    expect(names(buildTree(rows, parents, (r) => r.name === "pve1"))).toEqual(["pve1"]);
  });

  it("ends a cycle and still shows every object", () => {
    const rows = [host("a"), host("b"), host("c")];
    const parents = (r: OverviewRow) => ({ "host:a": ["host:b"], "host:b": ["host:a"], "host:c": [] })[r.key] ?? [];
    const forest = buildTree(rows, parents, () => true);
    const shown = new Set<string>();
    const walk = (nodes: TreeNode[]) => nodes.forEach((n) => (shown.add(n.row.name), walk(n.children)));
    walk(forest);
    expect([...shown].sort()).toEqual(["a", "b", "c"]);
  });
});

describe("treeRows", () => {
  it("nests a host's checks under the host and adds them as rows, leaving out the host check", () => {
    const data = { objects: [host("web1"), host("db1")], checks: [
      { id: 7, name: "site", host: "web1", state: "down" },
      { id: 8, name: "web1", host: "web1", state: "up" }, // the host check: the host itself
    ] };
    const { rows, parentsOf } = treeRows({
      objects: data.objects,
      checks: data.checks,
      hostCheck: new Map([["web1", "web1"]]),
      runsOn: new Map(),
      dependsOn: new Map(),
    });
    expect(rows.map((r) => r.name)).toContain("web1/site");
    expect(rows.map((r) => r.name)).not.toContain("web1/web1");
    const site = rows.find((r) => r.name === "web1/site");
    expect(site?.state).toBe("down");
    expect(parentsOf(site as OverviewRow)).toEqual(["host:web1"]);
  });

  it("keeps a speed check below its plan apart from an outage (#276)", () => {
    const { rows } = treeRows({
      objects: [host("isp")],
      checks: [{ id: 9, name: "speed", host: "isp", state: "down", below_plan: true }],
      hostCheck: new Map(),
      runsOn: new Map(),
      dependsOn: new Map(),
    });
    expect(rows.find((r) => r.name === "isp/speed")?.below_plan).toBe(true);
  });

  it("puts a guest under the node it runs on and a host under the host it depends on", () => {
    const { rows, parentsOf } = treeRows({
      objects: [host("pve1"), host("vm1"), host("app1"), host("db1")],
      checks: [],
      hostCheck: new Map(),
      runsOn: new Map([["vm1", "pve1"]]),
      dependsOn: new Map([["app1", ["db1"]]]),
    });
    const byName = (n: string) => rows.find((r) => r.name === n) as OverviewRow;
    expect(parentsOf(byName("vm1"))).toEqual(["host:pve1"]);
    expect(parentsOf(byName("app1"))).toEqual(["host:db1"]);
    expect(parentsOf(byName("pve1"))).toEqual([]);
  });

  it("gives a standalone check the hosts it depends on as parents", () => {
    const { rows, parentsOf } = treeRows({
      objects: [host("router"), { key: "check:3", name: "wan", kind: "check", state: "up", problems: 0 }],
      checks: [{ id: 3, name: "wan", state: "up", depends_on: ["router"] }],
      hostCheck: new Map(),
      runsOn: new Map(),
      dependsOn: new Map(),
    });
    expect(parentsOf(rows.find((r) => r.key === "check:3") as OverviewRow)).toEqual(["host:router"]);
  });
});
