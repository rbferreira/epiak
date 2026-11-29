// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from "vitest";
import { canRegisterServiceWorker, registerServiceWorker, type Environment } from "./register";

function container() {
  return { register: vi.fn(() => Promise.resolve({} as ServiceWorkerRegistration)) };
}

function env(over: Partial<Environment> = {}): Environment {
  return { production: true, secure: true, serviceWorker: container() as unknown as ServiceWorkerContainer, ...over };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("canRegisterServiceWorker", () => {
  it("only in production, on a secure context, where the browser has workers", () => {
    expect(canRegisterServiceWorker(env())).toBe(true);
    expect(canRegisterServiceWorker(env({ production: false }))).toBe(false);
    expect(canRegisterServiceWorker(env({ secure: false }))).toBe(false);
    expect(canRegisterServiceWorker(env({ serviceWorker: undefined }))).toBe(false);
  });
});

describe("registerServiceWorker", () => {
  it("registers /sw.js at the root after the page loads, in production", () => {
    const sw = container();
    registerServiceWorker(env({ serviceWorker: sw as unknown as ServiceWorkerContainer }));
    expect(sw.register).not.toHaveBeenCalled();
    window.dispatchEvent(new Event("load"));
    expect(sw.register).toHaveBeenCalledWith("/sw.js", { scope: "/" });
  });

  it("skips development, even on a secure context", () => {
    const sw = container();
    registerServiceWorker(env({ production: false, serviceWorker: sw as unknown as ServiceWorkerContainer }));
    window.dispatchEvent(new Event("load"));
    expect(sw.register).not.toHaveBeenCalled();
  });

  it("skips a non-secure context (plain HTTP on the LAN)", () => {
    const sw = container();
    registerServiceWorker(env({ secure: false, serviceWorker: sw as unknown as ServiceWorkerContainer }));
    window.dispatchEvent(new Event("load"));
    expect(sw.register).not.toHaveBeenCalled();
  });
});
