// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Draws the PNG icons of the installed app (spec 039) from public/favicon.svg, with the Chromium
// that Playwright brings (the `playwright` package is already a dependency of @playwright/test, so
// nothing is added). Run it after a change of the mark: `node scripts/icons.mjs` from web/app.
// Output: icon-192.png and icon-512.png (the mark on transparency), icon-maskable-512.png (the mark
// on the dark canvas, inside the 80% safe zone of a maskable icon) and apple-touch-icon.png (the
// maskable one at 180 px: iOS fills transparency with black).

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright";

const publicDir = join(dirname(fileURLToPath(import.meta.url)), "..", "public");
const mark = readFileSync(join(publicDir, "favicon.svg"), "utf8");
const body = mark.replace(/^<svg[^>]*>/, "").replace(/<\/svg>\s*$/, "");

// The dark canvas token (--bg, dark theme) of docs/design/DESIGN.md.
const CANVAS = "#131416";
// The mark is 32 units wide; at 12.8 units per 1/32 of the icon it spans 80% of it, so its
// circle (radius 14) stays inside the maskable safe zone (radius 40%).
const maskable = `<rect width="512" height="512" fill="${CANVAS}"/>` +
  `<g transform="translate(256 256) scale(12.8) translate(-16 -16)">${body}</g>`;
const plain = `<g>${body}</g>`;

const jobs = [
  { name: "icon-192.png", size: 192, viewBox: "0 0 32 32", inner: plain },
  { name: "icon-512.png", size: 512, viewBox: "0 0 32 32", inner: plain },
  { name: "icon-maskable-512.png", size: 512, viewBox: "0 0 512 512", inner: maskable },
  { name: "apple-touch-icon.png", size: 180, viewBox: "0 0 512 512", inner: maskable },
];

const browser = await chromium.launch();
try {
  for (const job of jobs) {
    const page = await browser.newPage({ viewport: { width: job.size, height: job.size }, deviceScaleFactor: 1 });
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${job.size}" height="${job.size}" ` +
      `viewBox="${job.viewBox}" style="display:block">${job.inner}</svg>`;
    await page.setContent(`<!doctype html><html><body style="margin:0;background:transparent">${svg}</body></html>`);
    await page.screenshot({
      path: join(publicDir, job.name),
      omitBackground: true,
      clip: { x: 0, y: 0, width: job.size, height: job.size },
    });
    await page.close();
    console.log(`wrote ${job.name} (${job.size}x${job.size})`);
  }
} finally {
  await browser.close();
}
