// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The layout work the overview's dependency tree (spec 052) and the network map (spec 068) share:
// the forest of objects under their parents, and the two geometries drawn from a tree, a tidy
// left-to-right tree and radial rings. Pure functions, no DOM.

// One occurrence of an object under one of its parents (or at the top). id is the path of keys to
// it, so an object under two parents has two ids and collapsing one leaves the other open.
export interface TreeNode<R extends { key: string }> {
  id: string;
  row: R;
  children: TreeNode<R>[];
}

// buildTree lays the rows out as a forest. parentsOf gives the keys of an object's parents; a key
// that is not a row, or the object itself, is no parent. An object with no parent is a root. keep
// says which rows match the filter: a node is kept when it matches or a node below it does, so a
// match shows its ancestors and nothing else. A cycle in the data never loops: the walk stops at an
// object already on its path, and an object only a cycle reaches becomes a root of its own.
export function buildTree<R extends { key: string }>(
  rows: R[],
  parentsOf: (r: R) => string[],
  keep: (r: R) => boolean,
): TreeNode<R>[] {
  const byKey = new Set(rows.map((r) => r.key));
  const kids = new Map<string, R[]>();
  const roots: R[] = [];
  for (const r of rows) {
    const parents = [...new Set(parentsOf(r))].filter((p) => p !== r.key && byKey.has(p));
    if (parents.length === 0) roots.push(r);
    for (const p of parents) kids.set(p, [...(kids.get(p) ?? []), r]);
  }
  const seen = new Set<string>();
  const walk = (r: R, path: string[], id: string): TreeNode<R> | undefined => {
    seen.add(r.key);
    const children: TreeNode<R>[] = [];
    for (const c of kids.get(r.key) ?? []) {
      if (path.includes(c.key)) continue;
      const n = walk(c, [...path, r.key], `${id}\n${c.key}`);
      if (n) children.push(n);
    }
    return keep(r) || children.length > 0 ? { id, row: r, children } : undefined;
  };
  const out: TreeNode<R>[] = [];
  for (const r of roots) {
    const n = walk(r, [], r.key);
    if (n) out.push(n);
  }
  for (const r of rows) {
    if (seen.has(r.key)) continue;
    const n = walk(r, [], r.key);
    if (n) out.push(n);
  }
  return out;
}

export interface Edge {
  from: string; // node id
  to: string;
}

export interface Placed<R extends { key: string }> {
  id: string;
  row: R;
  depth: number;
  x: number; // the node's anchor (its center)
  y: number;
}

export interface TreeOptions {
  colW: number; // distance between levels
  rowH: number; // height of a node's row
  wrapAt: number; // a parent with this many leaf children puts them in a grid; 0 never does
  wrapRows: number; // the grid's rows before it starts another column
}

export interface TreeBlock {
  x: number;
  y: number;
  w: number;
  h: number;
  from?: string; // parent node id that owns this leaf grid
  ids?: string[]; // placed node ids in this leaf grid
}

export interface TreeGeometry<R extends { key: string }> {
  nodes: Placed<R>[];
  edges: Edge[];
  blocks: TreeBlock[]; // the frame of each leaf grid
  width: number;
  height: number;
}

// layoutTree places one tree from left to right: depth is the column, leaves take the rows in order
// and a parent sits at the middle of its children. The leaves of a parent with many of them go in a
// grid beside it (one edge, to the grid's first cell, and a frame) so 250 devices under a gateway
// do not make 250 rows.
export function layoutTree<R extends { key: string }>(root: TreeNode<R>, o: TreeOptions): TreeGeometry<R> {
  const nodes: Placed<R>[] = [];
  const edges: Edge[] = [];
  const blocks: TreeBlock[] = [];
  let cursor = 0; // the next free row
  let maxCol = 0;
  const at = (n: TreeNode<R>, depth: number, col: number, row: number): Placed<R> => {
    maxCol = Math.max(maxCol, col);
    const p = { id: n.id, row: n.row, depth, x: col * o.colW + o.colW / 2, y: row * o.rowH + o.rowH / 2 };
    nodes.push(p);
    return p;
  };
  const place = (n: TreeNode<R>, depth: number): Placed<R> => {
    const leaves = n.children.filter((c) => c.children.length === 0);
    const wrap = o.wrapAt > 0 && leaves.length >= o.wrapAt;
    const inner = wrap ? n.children.filter((c) => c.children.length > 0) : n.children;
    if (n.children.length === 0) return at(n, depth, depth, cursor++);
    const me = at(n, depth, depth, 0); // y is fixed below, once the children are placed
    const ys: number[] = [];
    for (const c of inner) {
      const k = place(c, depth + 1);
      edges.push({ from: n.id, to: k.id });
      ys.push(k.y);
    }
    if (wrap) {
      const rows = Math.min(o.wrapRows, leaves.length);
      const start = cursor;
      const ids: string[] = [];
      let firstY = 0;
      let lastY = 0;
      leaves.forEach((l, i) => {
        const k = at(l, depth + 1, depth + 1 + Math.floor(i / rows), start + (i % rows));
        ids.push(k.id);
        if (i === 0) {
          edges.push({ from: n.id, to: k.id });
          firstY = k.y;
        }
        if (k.y > lastY) lastY = k.y;
      });
      ys.push(firstY, lastY);
      cursor += rows;
      blocks.push({
        x: (depth + 1) * o.colW + 4,
        y: start * o.rowH + 3,
        w: Math.ceil(leaves.length / rows) * o.colW - 8,
        h: rows * o.rowH - 6,
        from: n.id,
        ids,
      });
    }
    me.y = (Math.min(...ys) + Math.max(...ys)) / 2;
    return me;
  };
  place(root, 0);
  return { nodes, edges, blocks, width: (maxCol + 1) * o.colW, height: Math.max(cursor, 1) * o.rowH };
}

export interface RadialOptions {
  ringGap: number; // least distance between rings
  minArc: number; // least arc a node may have to itself on its ring
  labelPad: number; // room outside the last ring for the labels
}

export interface RadialPlaced<R extends { key: string }> extends Placed<R> {
  angle: number; // radians from the top, clockwise
  r: number;
  rot: number; // degrees to turn a label so it runs along the radius
  flip: boolean; // the node is on the left half: the label ends at the node and is turned 180
}

export interface RadialGeometry<R extends { key: string }> {
  nodes: RadialPlaced<R>[];
  edges: Edge[];
  size: number; // the drawing is size by size, centered on (size / 2, size / 2)
}

// layoutRadial places one tree on rings around its root: depth is the ring and each node takes the
// slice of the circle its leaves need, so leaves are evenly spaced. A ring is as far out as its
// tightest node needs for minArc, which is what keeps 250 siblings readable.
export function layoutRadial<R extends { key: string }>(root: TreeNode<R>, o: RadialOptions): RadialGeometry<R> {
  const leaves = new Map<string, number>();
  const count = (n: TreeNode<R>): number => {
    const k = n.children.length === 0 ? 1 : n.children.reduce((s, c) => s + count(c), 0);
    leaves.set(n.id, k);
    return k;
  };
  count(root);
  const raw: { n: TreeNode<R>; depth: number; a0: number; a1: number }[] = [];
  const walk = (n: TreeNode<R>, depth: number, a0: number, a1: number) => {
    raw.push({ n, depth, a0, a1 });
    let a = a0;
    const total = leaves.get(n.id) ?? 1;
    for (const c of n.children) {
      const w = ((a1 - a0) * (leaves.get(c.id) ?? 1)) / total;
      walk(c, depth + 1, a, a + w);
      a += w;
    }
  };
  walk(root, 0, 0, Math.PI * 2);
  const slot = new Map<number, number>(); // the tightest slice of each ring
  for (const { depth, a0, a1 } of raw) slot.set(depth, Math.min(slot.get(depth) ?? Infinity, a1 - a0));
  const radius: number[] = [0];
  for (let d = 1; slot.has(d); d++) {
    radius.push(Math.max((radius[d - 1] ?? 0) + o.ringGap, o.minArc / (slot.get(d) as number)));
  }
  const reach = (radius[radius.length - 1] ?? 0) + o.labelPad;
  const nodes: RadialPlaced<R>[] = raw.map(({ n, depth, a0, a1 }) => {
    const angle = (a0 + a1) / 2;
    const r = radius[depth] ?? 0;
    const deg = (angle * 180) / Math.PI - 90; // the label's direction, from east
    const flip = Math.cos((deg * Math.PI) / 180) < -1e-9;
    return {
      id: n.id,
      row: n.row,
      depth,
      angle,
      r,
      x: reach + r * Math.sin(angle),
      y: reach - r * Math.cos(angle),
      rot: flip ? deg + 180 : deg,
      flip,
    };
  });
  const edges: Edge[] = [];
  const stack = [root];
  while (stack.length > 0) {
    const n = stack.pop() as TreeNode<R>;
    for (const c of n.children) {
      edges.push({ from: n.id, to: c.id });
      stack.push(c);
    }
  }
  return { nodes, edges, size: reach * 2 };
}

// layoutTreeDown places one tree from the top down: depth is the row and the leaves take the
// columns, the same tidy layout as layoutTree turned a quarter (levelH is the distance between
// levels, colW a node's column). A parent's many leaves go in a grid under it, wrapRows to a row.
export function layoutTreeDown<R extends { key: string }>(root: TreeNode<R>, o: { levelH: number; colW: number; wrapAt: number; wrapRows: number }): TreeGeometry<R> {
  const g = layoutTree(root, { colW: o.levelH, rowH: o.colW, wrapAt: o.wrapAt, wrapRows: o.wrapRows });
  return {
    nodes: g.nodes.map((p) => ({ ...p, x: p.y, y: p.x })),
    edges: g.edges,
    blocks: g.blocks.map((b) => ({ x: b.y, y: b.x, w: b.h, h: b.w, from: b.from, ids: b.ids })),
    width: g.height,
    height: g.width,
  };
}

export interface ClusterPlaced<R extends { key: string }> extends RadialPlaced<R> {
  leaf: boolean;
  slot: number; // the angle a leaf has to itself, radians (0 for an inner node)
  crowded?: boolean; // inner node is close to a neighbour on its ring: orient its label radially
}

export interface ClusterGeometry<R extends { key: string }> {
  nodes: ClusterPlaced<R>[];
  edges: Edge[];
  size: number;
  leafR: number; // the ring the leaves are on
  rings: number[]; // the radius of each depth with an inner node
}

// layoutRadialCluster is a radial dendrogram (#245): every leaf on the outer ring, evenly spaced
// with a gap between branches, and each inner node on the ring of its depth, at the middle of its
// leaves. The branches are the nodes of the first depth with at least three of them, so a gateway
// that holds everything does not make one branch of the whole tree.
export function layoutRadialCluster<R extends { key: string }>(root: TreeNode<R>, o: { ringGap: number; minArc: number; labelPad: number; branchGap: number }): ClusterGeometry<R> {
  const perDepth: number[] = [];
  let maxDepth = 0;
  const scan = (n: TreeNode<R>, d: number) => {
    perDepth[d] = (perDepth[d] ?? 0) + 1;
    maxDepth = Math.max(maxDepth, d);
    n.children.forEach((c) => scan(c, d + 1));
  };
  scan(root, 0);
  const branchIdx = perDepth.findIndex((k, i) => i >= 1 && k >= 3);
  const branchDepth = branchIdx >= 1 ? branchIdx : 1;
  // leaves in order, with the branch each belongs to
  const leaves: { n: TreeNode<R>; branch: string }[] = [];
  const collect = (n: TreeNode<R>, d: number, branch: string) => {
    const b = d === branchDepth ? n.id : branch;
    if (n.children.length === 0) leaves.push({ n, branch: b });
    n.children.forEach((c) => collect(c, d + 1, b));
  };
  collect(root, 0, root.id);
  let slots = 0;
  const slotOf = new Map<string, number>();
  let last: string | null = null;
  for (const l of leaves) {
    if (last !== null && l.branch !== last) slots += o.branchGap;
    slotOf.set(l.n.id, slots + 0.5);
    slots += 1;
    last = l.branch;
  }
  if (leaves.length > 1 && last !== null && leaves[0]?.branch !== last) slots += o.branchGap;
  const step = (Math.PI * 2) / Math.max(slots, 1);
  const depth = Math.max(maxDepth, 1);
  const leafR = Math.max(depth * o.ringGap, (slots * o.minArc) / (Math.PI * 2));
  const minInner = Math.min(leafR * 0.45, 64);
  const ringOf = (d: number) => (depth <= 1 ? leafR * 0.55 : minInner + ((leafR - minInner) * d) / (depth + 0.28));
  const reach = leafR + o.labelPad;
  const nodes: ClusterPlaced<R>[] = [];
  const edges: Edge[] = [];
  const place = (n: TreeNode<R>, d: number): number => {
    const leaf = n.children.length === 0;
    let angle: number;
    if (leaf) angle = (slotOf.get(n.id) ?? 0) * step;
    else {
      const as = n.children.map((c) => {
        edges.push({ from: n.id, to: c.id });
        return place(c, d + 1);
      });
      angle = (Math.min(...as) + Math.max(...as)) / 2;
    }
    const r = d === 0 ? 0 : leaf ? leafR : ringOf(d);
    const deg = (angle * 180) / Math.PI - 90;
    const flip = Math.cos((deg * Math.PI) / 180) < -1e-9;
    nodes.push({ id: n.id, row: n.row, depth: d, angle, r, x: reach + r * Math.sin(angle), y: reach - r * Math.cos(angle), rot: flip ? deg + 180 : deg, flip, leaf, slot: leaf ? step : 0 });
    return angle;
  };
  place(root, 0);
  // Mark inner nodes whose horizontal labels would collide with a neighbour on the same ring.
  for (let d = 1; d < depth; d++) {
    const ringNodes = nodes.filter((p) => p.depth === d && !p.leaf).sort((a, b) => a.angle - b.angle);
    if (ringNodes.length < 2) continue;
    for (let i = 0; i < ringNodes.length; i++) {
      const cur = ringNodes[i] as ClusterPlaced<R>;
      const prev = ringNodes[(i - 1 + ringNodes.length) % ringNodes.length] as ClusterPlaced<R>;
      const next = ringNodes[(i + 1) % ringNodes.length] as ClusterPlaced<R>;
      const closeTo = (q: ClusterPlaced<R>) => q !== cur && Math.abs(cur.y - q.y) < 26 && Math.abs(cur.x - q.x) < 138;
      if (closeTo(prev) || closeTo(next)) cur.crowded = true;
    }
  }
  const rings: number[] = [];
  for (let d = 1; d < depth; d++) if (nodes.some((p) => p.depth === d && !p.leaf)) rings.push(ringOf(d));
  return { nodes, edges, size: reach * 2, leafR, rings };
}
