// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The two-key shortcuts of spec 083: "G" and then the key of a place goes there (G O the overview,
// G H the hosts). The logic is kept apart from the component so it is tested without a browser.
import type { Place } from "./places";

// How long the second key may take after the "G".
export const CHORD_MS = 1500;

export interface KeyLike {
  key: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
}

// goKeys maps the key after "G" to the place's path.
export function goKeys(places: Pick<Place, "to" | "go">[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const p of places) out[p.go] = p.to;
  return out;
}

export interface ChordResult {
  pendingAt: number | null; // when the "G" was pressed, while it waits for its second key
  to?: string; // the place to go to
  consume: boolean; // the event was ours: stop it
}

// chordStep advances the shortcut by one key press. Nothing happens while the person types in a
// field, while a dialog or a menu is open, or with a modifier held; the "G" waits CHORD_MS for its
// second key, and a key that is no place's cancels it.
export function chordStep(
  pendingAt: number | null,
  e: KeyLike,
  now: number,
  ctx: { typing: boolean; blocked: boolean },
  keys: Record<string, string>,
): ChordResult {
  if (ctx.typing || ctx.blocked || e.ctrlKey || e.metaKey || e.altKey) return { pendingAt: null, consume: false };
  const key = e.key.length === 1 ? e.key.toLowerCase() : e.key;
  if (pendingAt !== null && now - pendingAt <= CHORD_MS) {
    const to = keys[key];
    if (to) return { pendingAt: null, to, consume: true };
  }
  if (key === "g") return { pendingAt: now, consume: true };
  return { pendingAt: null, consume: false };
}

// isTyping says whether a key press went to something the person writes in.
export function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.closest("input, textarea, select, [contenteditable]") !== null;
}

// A row of the keyboard list: the keys (one chip each) and the catalog key of what they do.
export interface ShortcutRow {
  keys: string[];
  label: string;
  alias?: string; // catalog key of the side bar's short name for the place, when it has one
  then?: boolean; // the keys are pressed one after the other, not together
}

// shortcutRows is the keyboard list: the go-to field, then a row for every place.
export function shortcutRows(places: Pick<Place, "go" | "title" | "label">[]): ShortcutRow[] {
  return [
    { keys: ["Ctrl", "K"], label: "goto.keys_open" },
    { keys: ["/"], label: "goto.keys_open" },
    ...places.map((p) => ({ keys: ["G", p.go.toUpperCase()], label: p.title, alias: p.label, then: true })),
  ];
}
