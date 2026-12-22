// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import source from "../../public/sw.js?raw";

type Handler = (event: { waitUntil?: (p: Promise<unknown>) => void; respondWith?: (p: Promise<Response>) => void; request?: unknown }) => void;

// load runs sw.js against a fake cache and a fake network, as the browser would.
function load(network: (path: string) => Response | Promise<Response>) {
  const stored = new Map<string, Response>();
  const cache = {
    add: async (path: string) => {
      const r = await network(path);
      if (!r.ok) throw new Error(path);
      stored.set(path, r);
    },
    put: async (path: string, r: Response) => void stored.set(path, r),
    match: async (r: string | { url: string }) => stored.get(typeof r === "string" ? r : new URL(r.url).pathname),
  };
  const listeners: Record<string, Handler> = {};
  const scope = {
    addEventListener: (type: string, h: Handler) => (listeners[type] = h),
    location: { origin: "https://epiak.test" },
    clients: { claim: async () => undefined },
  };
  const caches = { open: async () => cache, keys: async () => [], delete: async () => true };
  const code = source.replace('"__EPIAK_BUILD__"', '"b1"').replace("__EPIAK_SHELL__", '["/", "/index.html", "/assets/a.js", "/assets/font.woff2"]');
  new Function("self", "caches", "fetch", "URL", code)(scope, caches, async (r: { url: string }) => network(new URL(r.url).pathname), URL);
  const run = (type: string, event: Parameters<Handler>[0]) => {
    let result: Promise<unknown> | undefined;
    listeners[type]?.({ ...event, waitUntil: (p) => (result = p), respondWith: (p) => (result = p) });
    return result;
  };
  return { stored, run };
}

const page = () => new Response("<html></html>", { headers: { "content-type": "text/html" } });

describe("the service worker", () => {
  it("installs when one file of the shell does not come, and does not when the page does not", async () => {
    const ok = load((p) => (p === "/assets/font.woff2" ? new Response("", { status: 404 }) : p.endsWith(".js") ? new Response("js") : page()));
    await expect(ok.run("install", {})).resolves.toBeUndefined();
    expect(ok.stored.has("/assets/a.js")).toBe(true);
    const broken = load((p) => (p === "/index.html" ? new Response("", { status: 500 }) : new Response("x")));
    await expect(broken.run("install", {})).rejects.toThrow("the page was not cached");
  });

  it("opens the cached page when a proxy in front of Epiak answers with a server error", async () => {
    let down = false;
    const w = load(() => (down ? new Response("Bad Gateway", { status: 502 }) : page()));
    await w.run("install", {});
    down = true;
    const answer = (await w.run("fetch", { request: { method: "GET", url: "https://epiak.test/", mode: "navigate", headers: new Headers() } })) as Response;
    expect(answer.status).toBe(200);
    expect(await answer.text()).toBe("<html></html>");
  });
});
