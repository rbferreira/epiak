// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 108, FR-002: a look decides every corner, blur and cut, so no module writes its own. A
// module's radius names a token of the look (a round dot, 50%, is the one exception; a 0 may
// square some corners of a shape that names one), its backdrop-filter names a token or none,
// its shadows take their colours from tokens, and the frame's 45-degree cut is drawn in one
// shared place.
/// <reference types="node" />
import { readFileSync, readdirSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

// Vitest runs in web/app.
const src = join(process.cwd(), "src");

// Every CSS module under src/, by its path from src/ ("components/Cut.module.css").
const modules: Record<string, string> = Object.fromEntries(
  (readdirSync(src, { recursive: true }) as string[])
    .filter((f) => f.endsWith(".module.css"))
    .map((f) => [relative(src, join(src, f)).replaceAll("\\", "/"), readFileSync(join(src, f), "utf8")]),
);

// Where a clip-path may be written: the frame's cut, and the ink of a button (its leaning edge,
// inside the button, never the frame).
const CLIP = ["components/Cut.module.css", "components/Button.module.css"];

interface Decl {
  file: string;
  prop: string;
  value: string;
}

function declarations(): Decl[] {
  const out: Decl[] = [];
  for (const [file, raw] of Object.entries(modules)) {
    const css = raw.replace(/\/\*[\s\S]*?\*\//g, "");
    for (const m of css.matchAll(/(?:^|[;{\s])(-?[a-z-]+)\s*:\s*([^;{}]+?)\s*(?:;|(?=\}))/g)) {
      const [, prop = "", value = ""] = m;
      out.push({ file, prop, value: value.replace(/\s+/g, " ") });
    }
  }
  return out;
}

// radiusProblem says what is wrong with a border-radius value, or null when it follows the rule.
function radiusProblem(value: string): string | null {
  if (value === "50%") return null;
  if (!/var\(--r-[a-z-]+\)/.test(value)) return "names no radius token";
  // What is left besides the tokens may scale them (calc, a plain number) or square a corner (0),
  // never add a length of its own.
  const rest = value.replace(/var\(--r-[a-z-]+\)/g, "");
  if (/\d(px|em|rem|%|vw|vh|ch)/.test(rest)) return "writes a length of its own";
  return null;
}

// filterProblem says what is wrong with a backdrop-filter value, or null.
function filterProblem(value: string): string | null {
  return value === "none" || /^var\(--[a-z-]+\)$/.test(value) ? null : "writes a blur of its own";
}

// shadowProblem: a shadow's colour comes from a token (a literal colour is a shadow of its own).
function shadowProblem(value: string): string | null {
  return /#[0-9a-f]{3,8}\b|\brgba?\(|\bhsla?\(/i.test(value) ? "writes a colour of its own" : null;
}

describe("the rule of FR-002", () => {
  it("reads every module", () => {
    expect(Object.keys(modules).length).toBeGreaterThan(70);
  });

  it("knows a radius token from a literal", () => {
    expect(radiusProblem("var(--r-small)")).toBeNull();
    expect(radiusProblem("50%")).toBeNull();
    expect(radiusProblem("var(--r-panel-in) var(--r-panel-in) 0 0")).toBeNull();
    expect(radiusProblem("0")).not.toBeNull();
    expect(radiusProblem("4px")).not.toBeNull();
    expect(radiusProblem("var(--r-small) 4px")).not.toBeNull();
    expect(radiusProblem("calc(var(--r-bar) * 0.45)")).toBeNull();
    expect(radiusProblem("calc(var(--r-bar) + 2px)")).not.toBeNull();
    expect(radiusProblem("var(--radius)")).not.toBeNull();
    expect(filterProblem("blur(14px)")).not.toBeNull();
    expect(filterProblem("var(--surface-filter)")).toBeNull();
    expect(shadowProblem("0 8px 24px rgba(0, 0, 0, 0.16)")).not.toBeNull();
    expect(shadowProblem("inset 4px 0 0 var(--crit), var(--surface-shadow)")).toBeNull();
  });

  it("no module writes a radius, a blur or a shadow's colour of its own", () => {
    const found: string[] = [];
    for (const d of declarations()) {
      const problem =
        d.prop === "border-radius" || /^border-(top|bottom)-(left|right)-radius$/.test(d.prop)
          ? radiusProblem(d.value)
          : d.prop === "backdrop-filter" || d.prop === "-webkit-backdrop-filter"
            ? filterProblem(d.value)
            : d.prop === "box-shadow"
              ? shadowProblem(d.value)
              : null;
      if (problem) found.push(`${d.file}: ${d.prop}: ${d.value} (${problem})`);
    }
    expect(found).toEqual([]);
  });

  it("the frame's cut is drawn in one place", () => {
    const found = declarations()
      .filter((d) => d.prop === "clip-path" && !CLIP.includes(d.file))
      .map((d) => `${d.file}: clip-path: ${d.value}`);
    expect(found).toEqual([]);
  });
});
