// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The logic of saved views (spec 047): the rules the menu checks before it asks the server, and
// the choices it shows. The server still decides; these only save a round trip and say why.

// ViewFilter is what a view saves: the search text and the label of the object list and Insights.
export interface ViewFilter {
  search: string;
  label: string;
}

// SavedView is a view as the server sends it (GET /me/views).
export interface SavedView extends ViewFilter {
  id: number;
  name: string;
  version: number;
  created_at: string;
}

// NAME_MAX is the longest name a view may have, in characters (spec 047, FR-001).
export const NAME_MAX = 60;

// NameProblem says why a name cannot be saved; null means it can.
export type NameProblem = "empty" | "long" | "taken";

// nameProblem checks a name against the rules: not empty, at most NAME_MAX characters, and not
// the name of another of the person's views (own is the view being renamed, which may keep its name).
export function nameProblem(name: string, taken: readonly string[], own = ""): NameProblem | null {
  const n = name.trim();
  if (n === "") return "empty";
  if ([...n].length > NAME_MAX) return "long";
  if (n !== own && taken.includes(n)) return "taken";
  return null;
}

// hasFilter reports whether something is set that a view could save.
export function hasFilter(f: ViewFilter): boolean {
  return f.search.trim() !== "" || f.label !== "";
}

// showMenu decides whether the menu is drawn at all: with no view and no filter the screen is the
// same as before views existed (spec 047, FR-005).
export function showMenu(f: ViewFilter, count: number): boolean {
  return count > 0 || hasFilter(f);
}

// sortedViews lists the views by name, as the menu shows them.
export function sortedViews(vs: readonly SavedView[]): SavedView[] {
  return [...vs].sort((a, b) => a.name.localeCompare(b.name));
}

// filterOf is what applying a view sets: both parameters, so a view without a label clears it.
export function filterOf(v: SavedView): ViewFilter {
  return { search: v.search ?? "", label: v.label ?? "" };
}

// isCurrent marks the view whose filter is the one on the screen now.
export function isCurrent(v: SavedView, f: ViewFilter): boolean {
  const a = filterOf(v);
  return a.search.trim() === f.search.trim() && a.label === f.label;
}
