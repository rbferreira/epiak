// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { createHash } from "node:crypto";
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";

// The UI is built here and copied into internal/webui/dist by `make ui` (research R1). In
// development, `npm run dev` proxies the API to a running Epiak (EPIAK_URL).
const target = process.env.EPIAK_URL ?? "https://127.0.0.1:8443";

// The service worker (public/sw.js, spec 039) names its cache after the build and precaches the
// app shell. Once the bundle is written, this plugin fills in the build id (a hash of index.html,
// which names every hashed asset, and of the shell files beside it) and the list of shell files.
const shellFiles = ["/", "/index.html", "/favicon.svg", "/manifest.webmanifest", "/icon-192.png", "/icon-512.png", "/icon-maskable-512.png"];

function serviceWorker(): Plugin {
  return {
    name: "epiak-service-worker",
    apply: "build",
    closeBundle() {
      const dist = fileURLToPath(new URL("./dist", import.meta.url));
      // The id changes when the page does, and when any other shell file does (an icon, the manifest):
      // otherwise sw.js stays the same, no new worker installs, and the old copies are served on.
      const hash = createHash("sha256").update(readFileSync(`${dist}/index.html`));
      for (const f of shellFiles.slice(2)) hash.update(readFileSync(`${dist}${f}`));
      const build = hash.digest("hex").slice(0, 12);
      const assets = readdirSync(`${dist}/assets`).map((f) => `/assets/${f}`).sort();
      const sw = `${dist}/sw.js`;
      const source = readFileSync(sw, "utf8")
        .replace('"__EPIAK_BUILD__"', JSON.stringify(build))
        .replace("__EPIAK_SHELL__", JSON.stringify([...shellFiles, ...assets]));
      if (source.includes("__EPIAK_")) throw new Error("sw.js: a build placeholder was not filled in");
      writeFileSync(sw, source);
    },
  };
}

export default defineConfig({
  plugins: [react(), serviceWorker()],
  build: {
    outDir: "dist",
    manifest: true,
    target: "es2022",
    modulePreload: { polyfill: false },
  },
  server: {
    proxy: {
      "/api": { target, secure: false },
      "/prometheus": { target, secure: false },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    include: ["src/**/*.test.{ts,tsx}", "scripts/**/*.test.mjs"],
  },
});
