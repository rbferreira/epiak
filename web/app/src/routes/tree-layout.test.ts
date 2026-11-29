// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { buildTree, layoutRadial, layoutRadialCluster, layoutTree, layoutTreeDown, type TreeNode } from "./tree-layout";

interface R {
  key: string;
}
const n = (key: string, ...children: TreeNode<R>[]): TreeNode<R> => ({ id: key, row: { key }, children });
const at = <T,>(list: T[], i: number): T => {
  const v = list[i];
  if (v === undefined) throw new Error("no item " + i);
  return v;
};
const opts = { colW: 100, rowH: 20, wrapAt: 0, wrapRows: 4 };

describe("buildTree (shared with the overview)", () => {
  it("nests a child under its parent and drops a parent that is not a row", () => {
    const rows: R[] = [{ key: "a" }, { key: "b" }, { key: "c" }];
    const parents: Record<string, string[]> = { b: ["a"], c: ["zzz", "c"] };
    const f = buildTree(rows, (r) => parents[r.key] ?? [], () => true);
    expect(f.map((x) => x.row.key)).toEqual(["a", "c"]);
    expect(at(f, 0).children.map((x) => x.row.key)).toEqual(["b"]);
  });
  it("does not loop on a cycle", () => {
    const rows: R[] = [{ key: "a" }, { key: "b" }];
    const f = buildTree(rows, (r) => [r.key === "a" ? "b" : "a"], () => true);
    expect(f).toHaveLength(1);
    expect(at(at(f, 0).children, 0).children).toHaveLength(0);
  });
});

describe("layoutTree", () => {
  it("puts depth in x, leaves in rows and a parent in the middle of its children", () => {
    const g = layoutTree(n("r", n("a"), n("b")), opts);
    const by = Object.fromEntries(g.nodes.map((p) => [p.id, p])) as Record<string, (typeof g.nodes)[number] | undefined>;
    expect(by.r?.x).toBe(50);
    expect(by.a?.x).toBe(150);
    expect(by.a?.y).toBe(10);
    expect(by.b?.y).toBe(30);
    expect(by.r?.y).toBe(20);
    expect(g.height).toBe(40);
    expect(g.width).toBe(200);
    expect(g.edges).toEqual([
      { from: "r", to: "a" },
      { from: "r", to: "b" },
    ]);
  });
  it("a lone node is one row", () => {
    const g = layoutTree(n("r"), opts);
    expect(g.nodes).toHaveLength(1);
    expect(g.height).toBe(20);
  });
  it("puts many leaf siblings in a grid instead of one tall column, centering the parent", () => {
    const leaves = Array.from({ length: 10 }, (_, i) => n("l" + i));
    const g = layoutTree(n("r", ...leaves), { ...opts, wrapAt: 6, wrapRows: 4 });
    expect(g.height).toBe(4 * 20);
    expect(g.width).toBe(100 + 3 * 100); // the root column and three grid columns
    expect(g.blocks).toHaveLength(1);
    expect(g.blocks[0]?.from).toBe("r");
    expect(g.blocks[0]?.ids).toHaveLength(10);
    expect(g.edges).toEqual([{ from: "r", to: "l0" }]); // one edge, to the grid
    expect(g.nodes.find((p) => p.id === "r")?.y).toBe(40); // centered across the 4 rows (10..70)
    expect(new Set(g.nodes.map((p) => `${p.x},${p.y}`)).size).toBe(11); // no two share a cell
  });
  it("keeps a branch of a node apart from its leaf grid", () => {
    const leaves = Array.from({ length: 6 }, (_, i) => n("l" + i));
    const g = layoutTree(n("r", n("b", n("x")), ...leaves), { ...opts, wrapAt: 6, wrapRows: 3 });
    const ys = g.nodes.filter((p) => p.id !== "r").map((p) => p.y);
    expect(g.nodes).toHaveLength(9);
    expect(g.height).toBe(4 * 20);
    expect(ys.filter((y) => y === 10)).toHaveLength(2); // b and x share the first row
  });
});

describe("layoutRadial", () => {
  const ro = { ringGap: 60, minArc: 20, labelPad: 100 };
  it("puts the root at the center and children on a ring", () => {
    const g = layoutRadial(n("r", n("a"), n("b"), n("c"), n("d")), ro);
    const root = g.nodes.find((p) => p.id === "r");
    expect(root?.r).toBe(0);
    expect(root?.x).toBeCloseTo(g.size / 2);
    const ring = g.nodes.filter((p) => p.id !== "r");
    expect(new Set(ring.map((p) => Math.round(p.r))).size).toBe(1);
    expect(at(ring, 0).r).toBeGreaterThanOrEqual(60);
  });
  it("pushes a crowded ring out so neighbours keep minArc", () => {
    const leaves = Array.from({ length: 100 }, (_, i) => n("l" + i));
    const g = layoutRadial(n("r", ...leaves), ro);
    const ring = g.nodes.filter((p) => p.id !== "r");
    const arc = (2 * Math.PI * at(ring, 0).r) / 100;
    expect(arc).toBeGreaterThanOrEqual(20 - 1e-6);
    expect(g.edges).toHaveLength(100);
  });
  it("turns the labels on the left half so they read upright", () => {
    const g = layoutRadial(n("r", n("a"), n("b")), ro);
    const [a, b] = ["a", "b"].map((id) => g.nodes.find((p) => p.id === id));
    expect(a?.flip).toBe(false); // right half
    expect(b?.flip).toBe(true);
    expect(b?.rot).toBeCloseTo(360); // b is due west: its text points west, turned over to read upright
  });
  it("gives a node with more leaves a wider slice", () => {
    const g = layoutRadial(n("r", n("a", n("a1"), n("a2"), n("a3")), n("b")), ro);
    const at = (id: string) => g.nodes.find((p) => p.id === id)?.angle ?? 0;
    // a spans 3/4 of the circle, centered at 3/8 of it; b spans the last quarter
    expect(at("a")).toBeCloseTo(Math.PI * 2 * (3 / 8));
    expect(at("b")).toBeCloseTo(Math.PI * 2 * (7 / 8));
  });
});

describe("layoutTreeDown", () => {
  it("is the same tidy tree turned a quarter: depth goes down, siblings go across", () => {
    const leaf = (key: string): TreeNode<{ key: string }> => ({ id: key, row: { key }, children: [] });
    const root: TreeNode<{ key: string }> = { id: "r", row: { key: "r" }, children: [leaf("a"), leaf("b"), leaf("c")] };
    const g = layoutTreeDown(root, { levelH: 100, colW: 50, wrapAt: 0, wrapRows: 0 });
    const by = new Map(g.nodes.map((p) => [p.id, p]));
    expect(by.get("r")).toMatchObject({ x: 75, y: 50 });
    expect([by.get("a")?.y, by.get("b")?.y, by.get("c")?.y]).toEqual([150, 150, 150]);
    expect([by.get("a")?.x, by.get("b")?.x, by.get("c")?.x]).toEqual([25, 75, 125]);
    expect([g.width, g.height]).toEqual([150, 200]);
  });
});

describe("layoutRadialCluster", () => {
  const leaf = (key: string): TreeNode<{ key: string }> => ({ id: key, row: { key }, children: [] });
  const node = (key: string, children: TreeNode<{ key: string }>[]): TreeNode<{ key: string }> => ({ id: key, row: { key }, children });
  it("puts every leaf on the outer ring and an inner node between its leaves", () => {
    const root = node("r", [node("a", [leaf("a1"), leaf("a2")]), node("b", [leaf("b1")]), leaf("c")]);
    const g = layoutRadialCluster(root, { ringGap: 80, minArc: 10, labelPad: 100, branchGap: 1 });
    const by = new Map(g.nodes.map((p) => [p.id, p]));
    for (const id of ["a1", "a2", "b1", "c"]) expect(by.get(id)?.r).toBeCloseTo(g.leafR);
    expect(by.get("r")?.r).toBe(0);
    const a = by.get("a");
    expect(a?.r).toBeLessThan(g.leafR);
    expect(a?.angle).toBeCloseTo(((by.get("a1")?.angle ?? 0) + (by.get("a2")?.angle ?? 0)) / 2);
    expect(g.edges).toHaveLength(6);
    expect(g.size).toBeCloseTo((g.leafR + 100) * 2);
  });
  it("puts a single leaf on leafR and marks crowded inner neighbours", () => {
    const single = layoutRadialCluster(node("r", [leaf("only")]), { ringGap: 80, minArc: 10, labelPad: 100, branchGap: 1 });
    expect(single.nodes.find((p) => p.id === "only")?.r).toBeCloseTo(single.leafR);

    const many = node(
      "r",
      Array.from({ length: 12 }, (_, i) => node("s" + i, [leaf("l" + i)])),
    );
    const dense = layoutRadialCluster(many, { ringGap: 60, minArc: 8, labelPad: 100, branchGap: 0.2 });
    expect(dense.nodes.some((p) => !p.leaf && p.depth === 1 && p.crowded)).toBe(true);
  });
});
