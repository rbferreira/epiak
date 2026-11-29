// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Fails when the JavaScript the first page loads, before any lazy route, passes 250 KB gzipped
// (ADR-0009, spec 004 research R13).
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const LIMIT = 250 * 1024;
const dist = fileURLToPath(new URL("../dist/", import.meta.url));
const manifest = JSON.parse(readFileSync(join(dist, ".vite/manifest.json"), "utf8"));
const entry = Object.keys(manifest).find((k) => manifest[k].isEntry);
if (!entry) {
  console.error("budget: no entry in the manifest; run the build first");
  process.exit(2);
}
const seen = new Set();
const visit = (key) => {
  if (seen.has(key)) return;
  seen.add(key);
  for (const i of manifest[key].imports ?? []) visit(i);
};
visit(entry);
let total = 0;
for (const key of seen) {
  const file = manifest[key].file;
  if (file.endsWith(".js")) total += gzipSync(readFileSync(join(dist, file))).length;
}
const kb = (n) => (n / 1024).toFixed(1);
console.log(`budget: first load ${kb(total)} KB of JavaScript gzipped, limit ${kb(LIMIT)} KB`);
if (total > LIMIT) process.exit(1);
