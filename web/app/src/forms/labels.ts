// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { CSSProperties } from "react";

// The rule of a label, what its fields offer, and its colours (spec 021). The rule is the server's
// (internal/inventory/labels.go): a key of letters, digits and _, not starting with a digit or
// with __, and not one Epiak sets itself; a value of any text.

// The colours an administrator can give a pair (DESIGN.md §4): chart series tokens and the --l-* label tokens, none of them a state colour.
export const labelColors = ["blue", "cyan", "teal", "indigo", "violet", "plum", "magenta", "mauve", "brown", "slate"] as const;
export type LabelColor = (typeof labelColors)[number] | `#${string}`;

// hexStyle gives a colour of the picker (#rrggbb) to a label's square; a palette name comes from CSS.
export function hexStyle(color: string | undefined): CSSProperties | undefined {
  return color && isHexColor(color) ? ({ "--label-color": color } as CSSProperties) : undefined;
}

// isHexColor says whether a colour is one of the picker's, #rrggbb, rather than a palette name.
export const isHexColor = (c: string): c is `#${string}` => /^#[0-9a-fA-F]{6}$/.test(c);

// What a key may not be: the names Epiak sets on series itself.
export const reservedForHosts: readonly string[] = ["host", "check", "type", "state", "maintenance"];
export const reservedForTargets: readonly string[] = ["job", "instance", "host"];

// A pair in use, as GET /labels lists it.
export interface LabelPair {
  key: string;
  value: string;
  count: number;
  color: string; // a palette name, or "" for none
}

export type KeyProblem = "invalid" | "reserved" | null;

const keyPattern = /^[a-zA-Z_][a-zA-Z0-9_]*$/;

// keyProblem says why a key is refused, or null when it is fine. An empty key is not a problem
// while it is being typed: the row is dropped when saved, as before.
export function keyProblem(key: string, reserved: readonly string[] = reservedForHosts): KeyProblem {
  if (key === "") return null;
  if (!keyPattern.test(key) || key.startsWith("__")) return "invalid";
  return reserved.includes(key) ? "reserved" : null;
}

// rank orders a typed text against a candidate: 0 starts with it, 1 contains it, -1 does not match.
function rank(candidate: string, typed: string): number {
  if (typed === "") return 0;
  const i = candidate.toLowerCase().indexOf(typed.toLowerCase());
  return i < 0 ? -1 : i === 0 ? 0 : 1;
}

// filterOptions keeps the options that match what was typed, those that start with it first, then
// those that contain it, each group in the order the options came in (the most used first). Nothing
// is offered when the only match is what is already typed.
export function filterOptions(options: readonly string[], typed: string, limit = 50): string[] {
  const found = [...new Set(options)]
    .map((o) => [o, rank(o, typed)] as const)
    .filter(([, r]) => r >= 0)
    .sort((a, b) => a[1] - b[1])
    .map(([o]) => o);
  if (found.length === 1 && found[0] === typed) return [];
  return found.slice(0, limit);
}

// keysIn lists the keys in use, the most used first, then alphabetical; reserved ones are never
// offered.
export function keysIn(pairs: readonly LabelPair[], reserved: readonly string[] = reservedForHosts): string[] {
  const used = new Map<string, number>();
  for (const p of pairs) if (!reserved.includes(p.key)) used.set(p.key, (used.get(p.key) ?? 0) + p.count);
  return [...used.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([k]) => k);
}

// valuesOf lists the values in use for a key, the most used first, then alphabetical.
export function valuesOf(pairs: readonly LabelPair[], key: string): string[] {
  return pairs
    .filter((p) => p.key === key)
    .sort((a, b) => b.count - a.count || a.value.localeCompare(b.value))
    .map((p) => p.value);
}

// The editor's rows: a key and a value each, in the order they were added. A draft key may be empty
// or repeated while a person types; it is turned into the API's map when saved.
export type LabelRow = [key: string, value: string];

export function rowsOf(labels: Record<string, string>): LabelRow[] {
  return Object.entries(labels);
}

// labelsOf is what is sent: trimmed, rows without a key or a value dropped, the last of a
// repeated key winning.
export function labelsOf(rows: readonly LabelRow[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of rows) {
    const key = k.trim();
    const value = v.trim();
    if (key !== "" && value !== "") out[key] = value;
  }
  return out;
}

// colorOf is a pair's colour in the list of pairs, "" when it has none.
export function colorOf(pairs: readonly LabelPair[] | undefined, key: string, value: string): LabelColor | "" {
  const c = pairs?.find((p) => p.key === key && p.value === value)?.color;
  if (!c) return "";
  return labelColors.includes(c as (typeof labelColors)[number]) || isHexColor(c) ? (c as LabelColor) : "";
}
