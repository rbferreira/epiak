// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The service worker (public/sw.js, spec 039) is registered only in a production build, on a
// secure context (HTTPS or localhost), where the browser offers one. In development it would keep
// serving the code being edited.

export interface Environment {
  production: boolean;
  secure: boolean;
  serviceWorker: ServiceWorkerContainer | undefined;
}

export function currentEnvironment(): Environment {
  return {
    production: import.meta.env.PROD,
    secure: window.isSecureContext,
    serviceWorker: "serviceWorker" in navigator ? navigator.serviceWorker : undefined,
  };
}

export function canRegisterServiceWorker(env: Environment): boolean {
  return env.production && env.secure && env.serviceWorker !== undefined;
}

// Registration waits for the load event, so the worker never competes with the first page.
export function registerServiceWorker(env: Environment = currentEnvironment()): void {
  const container = env.serviceWorker;
  if (!canRegisterServiceWorker(env) || container === undefined) return;
  window.addEventListener("load", () => {
    void container.register("/sw.js", { scope: "/" }).catch(() => undefined);
  });
}
