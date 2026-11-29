// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Appearance belongs to the device, not the user (spec 004 research R10, ADR-0014): theme, bar and
// background are kept in this browser only.

export type Theme = "system" | "light" | "dark";
export type Bar = "glass" | "solid";
export type Background = "plain" | "grid";

export interface Appearance {
  theme: Theme;
  bar: Bar;
  background: Background;
}

const KEYS = { theme: "epiak.theme", bar: "epiak.bar", background: "epiak.background" } as const;
const DEFAULTS: Appearance = { theme: "system", bar: "glass", background: "plain" };
const CHOICES = {
  theme: ["system", "light", "dark"],
  bar: ["glass", "solid"],
  background: ["plain", "grid"],
} as const;

function read<K extends keyof Appearance>(k: K): Appearance[K] {
  try {
    const v = localStorage.getItem(KEYS[k]);
    return ((CHOICES[k] as readonly string[]).includes(v ?? "") ? v : DEFAULTS[k]) as Appearance[K];
  } catch {
    return DEFAULTS[k];
  }
}

export function storedAppearance(): Appearance {
  return { theme: read("theme"), bar: read("bar"), background: read("background") };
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
  if (k === "theme") switchTheme(apply);
  else apply();
}

// switchTheme applies a theme without a flash (spec 085): where the browser has view transitions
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
