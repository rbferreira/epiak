// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Fails when a package shipped in the UI (not a build or test tool) has a license outside the allow
// list of ADR-0006 and ADR-0012, the same list `make licenses` uses for Go.
import { readFileSync } from "node:fs";

// 0BSD (tslib, through Radix) is a permissive license with no conditions at all, compatible with Apache-2.0.
const allowed = new Set(["Apache-2.0", "MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC", "0BSD", "MPL-2.0"]);
// OFL-1.1 is accepted for fonts only (ADR-0014): the Fontsource packages hold font files and CSS,
// no code. Each one must also be named in NOTICE.
const fontsOnly = /^node_modules\/@fontsource(-variable)?\//;
const notice = readFileSync(new URL("../../../NOTICE", import.meta.url), "utf8");
const lock = JSON.parse(readFileSync(new URL("../package-lock.json", import.meta.url), "utf8"));
const bad = [];
let shipped = 0;
for (const [path, pkg] of Object.entries(lock.packages)) {
  if (path === "" || pkg.dev || pkg.devOptional) continue;
  shipped++;
  // An SPDX expression with OR is fine when one of its choices is allowed.
  const choices = String(pkg.license ?? "UNKNOWN").replace(/[()]/g, "").split(/\s+OR\s+/);
  if (fontsOnly.test(path) && choices.includes("OFL-1.1")) {
    const family = String(lock.packages[path].name ?? path).split("/").pop()?.replaceAll("-", " ") ?? "";
    if (!new RegExp(family, "i").test(notice)) bad.push(`${path.replace(/^node_modules\//, "")}: a font missing from NOTICE`);
    continue;
  }
  if (!choices.some((c) => allowed.has(c.trim()))) bad.push(`${path.replace(/^node_modules\//, "")}: ${pkg.license ?? "no license"}`);
}
if (bad.length) {
  console.error(`licenses not allowed (ADR-0006):\n${bad.join("\n")}`);
  process.exit(1);
}
console.log(`licenses: ${shipped} packages shipped in the UI, all allowed`);
