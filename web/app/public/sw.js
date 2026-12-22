// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Epiak's service worker (spec 039). It caches the app shell only: the page, its hashed JavaScript,
// CSS and fonts, and the icons, so the app opens without the network. Everything else goes to the
// network untouched, above all the API, the Prometheus API, the agents and the event stream: the
// monitoring data must never be stale. The build (vite.config.ts) replaces the two placeholders
// below: the build id names the cache, so a new release replaces the old one.

const BUILD = "__EPIAK_BUILD__";
const SHELL = __EPIAK_SHELL__;
const CACHE = `epiak-shell-${BUILD}`;
const PAGE = "/index.html";
const NEVER = ["/api/", "/prometheus/", "/agent/", "/install.sh", "/metrics"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches.open(CACHE).then(async (cache) => {
      // A file that fails to come must not stop the worker from installing (addAll rejects on the
      // first): the rest serves offline, the missing one goes to the network. Without the page, no.
      await Promise.allSettled(SHELL.map((path) => cache.add(path)));
      if (!(await cache.match(PAGE))) throw new Error("the page was not cached");
    }),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k.startsWith("epiak-shell-") && k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  if (NEVER.some((prefix) => url.pathname.startsWith(prefix))) return;
  if ((request.headers.get("accept") || "").includes("text/event-stream")) return;
  if (request.mode === "navigate" || url.pathname === "/" || url.pathname === PAGE) {
    event.respondWith(pageFirst(request));
    return;
  }
  if (SHELL.includes(url.pathname)) {
    event.respondWith(cacheFirst(request));
  }
});

// The page comes from the network when it can, so a new release is seen at once; the cached copy
// opens the app when the server cannot be reached, or a proxy in front of it answers with an error.
async function pageFirst(request) {
  const cache = await caches.open(CACHE);
  try {
    const response = await fetch(request);
    if (response.status >= 500) return (await cache.match(PAGE)) || response;
    if (response.ok && (response.headers.get("content-type") || "").startsWith("text/html")) {
      await cache.put(PAGE, response.clone());
    }
    return response;
  } catch (error) {
    const cached = await cache.match(PAGE);
    if (cached) return cached;
    throw error;
  }
}

// The hashed assets of the shell never change under their name, so the cache answers them.
async function cacheFirst(request) {
  const cache = await caches.open(CACHE);
  const cached = await cache.match(request);
  return cached || fetch(request);
}
