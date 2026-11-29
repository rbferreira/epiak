// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Fails when the catalogs do not have the same keys, or when the code uses a key that the English
// catalog lacks (Principle IX, ADR-0009).
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const dir = fileURLToPath(new URL("../src/locales/", import.meta.url));
const load = (f) => JSON.parse(readFileSync(join(dir, f), "utf8"));
const base = load("en.json");
const problems = [];
for (const f of readdirSync(dir).filter((f) => f.endsWith(".json") && f !== "en.json")) {
  const other = load(f);
  for (const k of Object.keys(base)) if (!(k in other)) problems.push(`${f} lacks ${k}`);
  for (const k of Object.keys(other)) if (!(k in base)) problems.push(`${f} has ${k}, which en.json lacks`);
}

// Keys used as t("key") or i18nKey="key" in the sources.
const used = new Set();
const walk = (d) => {
  for (const e of readdirSync(d, { withFileTypes: true })) {
    const p = join(d, e.name);
    if (e.isDirectory()) walk(p);
    else if (/\.(ts|tsx)$/.test(e.name) && !/\.test\./.test(e.name)) {
      for (const m of readFileSync(p, "utf8").matchAll(/\bt\(\s*"([^"]+)"|i18nKey="([^"]+)"/g)) used.add(m[1] ?? m[2]);
    }
  }
};
walk(fileURLToPath(new URL("../src/", import.meta.url)));
// A key with a count is stored as its plural forms (key_one, key_other).
// A key built at run time, t("state." + s), is checked as a prefix that some keys must have.
const has = (k) =>
  /[._]$/.test(k) ? Object.keys(base).some((b) => b.startsWith(k)) : k in base || (`${k}_one` in base && `${k}_other` in base);
for (const k of used) if (!has(k)) problems.push(`code uses ${k}, which en.json lacks`);
// Portuguese counts 0 as singular in the plural rules ("0 evento"), so every count says its zero
// itself (key_zero, which i18next takes for a count of 0 in any language).
for (const k of Object.keys(base))
  if (k.endsWith("_other") && `${k.slice(0, -6)}_one` in base && !(`${k.slice(0, -6)}_zero` in base)) problems.push(`${k.slice(0, -6)} has no _zero form`);

if (problems.length) {
  console.error(problems.join("\n"));
  process.exit(1);
}
console.log(`catalogs: ${Object.keys(base).length} keys, ${used.size} used, all languages complete`);
