// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The tree view of the object list (spec 052): each object under the objects it depends on, its
// dependents nested below. The server sends the rows and the dependencies; this file lays them out.

import { ordered, type OverviewRow } from "./overview-data";
import { buildTree, type TreeNode as BaseNode } from "./tree-layout";

// A check as GET /checks sends it: its host (empty when standalone), what it depends on and its state.
export interface CheckRef {
  id: number;
  name: string;
  host?: string;
  state: string;
  below_plan?: boolean;
  depends_on?: string[];
}

// A node of the object tree; the forest itself is shared with the network map (tree-layout.ts).
export type TreeNode = BaseNode<OverviewRow>;
export { buildTree };

// TreeInput is what the Hosts screen already reads, plus the checks (GET /checks).
export interface TreeInput {
  objects: OverviewRow[];
  checks: CheckRef[];
  hostCheck: Map<string, string>; // host name -> the name of its host check, which is the host itself
  runsOn: Map<string, string>; // host name -> the host it runs on
  dependsOn: Map<string, string[]>; // host name -> the hosts it depends on
}

// treeRows is every object of the tree, in the list's order, with the checks that belong to a host
// added (the overview counts those in their host and does not list them): a check's row is its
// key, its name "host/check" and its own state. The host check is the host, so it is left out.
// parentsOf gives each row's parents: a host's runs-on host and depends-on hosts; a check's host and
// the hosts it depends on.
export function treeRows(input: TreeInput): { rows: OverviewRow[]; parentsOf: (r: OverviewRow) => string[] } {
  const keys = new Set(input.objects.map((r) => r.key));
  const hosted: OverviewRow[] = [];
  for (const c of input.checks) {
    const key = `check:${c.id}`;
    if (keys.has(key) || !c.host) continue;
    if (input.hostCheck.get(c.host) === c.name) continue;
    hosted.push({ key, name: `${c.host}/${c.name}`, kind: "check", state: c.state, below_plan: c.below_plan, problems: 0 });
  }
  const rows = ordered([...input.objects, ...hosted]);
  const hostKey = new Map<string, string>();
  for (const r of rows) if (r.kind === "host") hostKey.set(r.name, r.key);
  const checkByKey = new Map<string, CheckRef>(input.checks.map((c) => [`check:${c.id}`, c]));
  const keysOf = (names: (string | undefined)[]) =>
    names.flatMap((n) => (n !== undefined && hostKey.has(n) ? [hostKey.get(n) as string] : []));
  const parentsOf = (r: OverviewRow): string[] => {
    if (r.kind === "host") {
      return keysOf([input.runsOn.get(r.name), ...(input.dependsOn.get(r.name) ?? [])]);
    }
    if (r.kind === "check") {
      const c = checkByKey.get(r.key);
      if (!c) return [];
      return keysOf([c.host, ...(c.depends_on ?? [])]);
    }
    return [];
  };
  return { rows, parentsOf };
}

export type ObjectsView = "list" | "tree";

const VIEW_KEY = "epiak.objects.view";

// readObjectsView is the view chosen on this browser; a browser that refuses storage gets the list.
export function readObjectsView(): ObjectsView {
  try {
    return localStorage.getItem(VIEW_KEY) === "tree" ? "tree" : "list";
  } catch {
    return "list";
  }
}

// writeObjectsView keeps the choice; the list, the default, is the absence of the key.
export function writeObjectsView(v: ObjectsView): void {
  try {
    if (v === "list") localStorage.removeItem(VIEW_KEY);
    else localStorage.setItem(VIEW_KEY, v);
  } catch {
    // storage refused (private window): the choice lasts until the page closes
  }
}
