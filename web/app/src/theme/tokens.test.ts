// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// Vitest runs in web/app.
const tokens = readFileSync(join(process.cwd(), "src/theme/tokens.css"), "utf8");

// declarations of the first block that opens with `selector`, as property: value.
function block(selector: string): Record<string, string> {
  const open = tokens.indexOf(selector + " {");
  expect(open, selector).toBeGreaterThanOrEqual(0);
  const start = tokens.indexOf("{", open) + 1;
  let depth = 1;
  let end = start;
  while (depth > 0) {
    const c = tokens[end++];
    if (c === "{") depth++;
    if (c === "}") depth--;
  }
  const out: Record<string, string> = {};
  for (const m of tokens.slice(start, end - 1).replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/(--[\w-]+|color-scheme)\s*:\s*([^;]+);/g)) out[m[1] as string] = (m[2] as string).trim();
  return out;
}

describe("the dark palette, written twice", () => {
  it("is the same under the system's preference and under the chosen theme", () => {
    const system = block(':root:not([data-theme="light"])');
    const chosen = block(':root[data-theme="dark"]');
    expect(Object.keys(chosen).length).toBeGreaterThan(50);
    expect(system).toEqual(chosen);
  });
});
