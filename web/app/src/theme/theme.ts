// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Appearance belongs to the device, not the user (spec 004 research R10, ADR-0014): theme, bar,
// background and look are kept in this browser only.

export type Theme = "system" | "light" | "dark";
export type Bar = "glass" | "solid";
export type Background = "plain" | "grid";
// The look (spec 108): Instrument is today's, solid and square; the glass looks are tokens.css's.
export type Look = "instrument" | "glass-a" | "glass-b";

export interface Appearance {
  theme: Theme;
  bar: Bar;
  background: Background;
  look: Look;
}

const KEYS = { theme: "epiak.theme", bar: "epiak.bar", background: "epiak.background", look: "epiak.look" } as const;
const DEFAULTS: Appearance = { theme: "system", bar: "glass", background: "plain", look: "instrument" };
const CHOICES = {
  theme: ["system", "light", "dark"],
  bar: ["glass", "solid"],
  background: ["plain", "grid"],
  look: ["instrument", "glass-a", "glass-b"],
} as const;
export const LOOKS = CHOICES.look;

// lookHasOwnBars says whether a look decides the bar and the background itself, so the device's
// choices of those apply to Instrument only (spec 108, US1.3).
export function lookHasOwnBars(look: Look): boolean {
  return look !== "instrument";
}

// While something holds a look (panel mode is always Instrument, DESIGN.md §8), the device's look
// waits underneath and comes back when the hold is released.
let held: Look | null = null;

function read<K extends keyof Appearance>(k: K): Appearance[K] {
  try {
    const v = localStorage.getItem(KEYS[k]);
    return ((CHOICES[k] as readonly string[]).includes(v ?? "") ? v : DEFAULTS[k]) as Appearance[K];
  } catch {
    return DEFAULTS[k];
  }
}

export function storedAppearance(): Appearance {
  return { theme: read("theme"), bar: read("bar"), background: read("background"), look: read("look") };
}

export function storedTheme(): Theme {
  return read("theme");
}

// applyAppearance writes the choices on the root element, where tokens.css reads them.
export function applyAppearance(a: Appearance = storedAppearance()): void {
  const root = document.documentElement;
  if (a.theme === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", a.theme);
  root.setAttribute("data-bar", a.bar);
  root.setAttribute("data-grid", a.background === "grid" ? "on" : "off");
  root.setAttribute("data-look", held ?? a.look);
}

// holdLook keeps a look on the page whatever the device chose, until the returned release is
// called. Panel mode holds Instrument: solid and plain, readable from across a room.
export function holdLook(look: Look): () => void {
  held = look;
  applyAppearance();
  return () => {
    held = null;
    applyAppearance();
  };
}

export function applyTheme(theme: Theme = storedTheme()): void {
  applyAppearance({ ...storedAppearance(), theme });
}

export function setAppearance<K extends keyof Appearance>(k: K, v: Appearance[K]): void {
  try {
    if (v === DEFAULTS[k]) localStorage.removeItem(KEYS[k]);
    else localStorage.setItem(KEYS[k], v);
  } catch {
    // storage refused (private window): the choice lasts until the page closes
  }
  const apply = () => applyAppearance({ ...storedAppearance(), [k]: v });
  if (k === "theme" || k === "look") switchTheme(apply);
  else apply();
}

// switchTheme applies a theme or a look without a flash (spec 085): where the browser has view transitions
// the old page cross-fades into the new one; elsewhere, or when the system asks for reduced motion,
// transitions are held for the frames of the switch, so no control fades on its own behind the
// others.
function switchTheme(apply: () => void): void {
  const doc = document as Document & { startViewTransition?: (update: () => void) => unknown };
  const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (!still && typeof doc.startViewTransition === "function") {
    doc.startViewTransition(apply);
    return;
  }
  const root = document.documentElement;
  root.setAttribute("data-switching", "");
  apply();
  const later = typeof requestAnimationFrame === "function" ? requestAnimationFrame : (f: () => void) => window.setTimeout(f, 16);
  later(() => later(() => root.removeAttribute("data-switching")));
}

export function setTheme(theme: Theme): void {
  setAppearance("theme", theme);
}
