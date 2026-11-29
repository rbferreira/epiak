// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Fails when two modules in src/ answer to the same import on a filesystem that ignores case
// (Windows, macOS by default): Inside.tsx beside inside.ts is two files on Linux, but there
// `import "./Inside"` finds inside.ts first and the build breaks. CI runs on Linux and would
// never see it, so this check does.
import { readdirSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../src", import.meta.url));
const code = /\.(ts|tsx|js|jsx|mts|mjs)$/;
const clashes = [];
let modules = 0;

function walk(dir) {
  const byImport = new Map(); // what an import names, lower-cased -> the entries it may find
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    // A folder counts too: `import "./charts"` may mean charts/index.ts or Charts.tsx.
    if (entry.isDirectory()) walk(join(dir, entry.name));
    else if (!code.test(entry.name)) continue;
    modules++;
    const key = entry.name.replace(code, "").toLowerCase();
    byImport.set(key, [...(byImport.get(key) ?? []), entry.name]);
  }
  for (const names of byImport.values()) {
    if (names.length > 1) clashes.push(`${relative(root, dir).replaceAll("\\", "/") || "."}: ${names.join(", ")}`);
  }
}

walk(root);
if (clashes.length) {
  console.error(`modules that one import cannot tell apart on Windows or macOS (rename one of each):\n${clashes.join("\n")}`);
  process.exit(1);
}
console.log(`casing: ${modules} modules and folders, each import names one of them`);
