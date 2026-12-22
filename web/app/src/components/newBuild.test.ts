// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from "vitest";
import { onNewBuild, type Build } from "./newBuild";

const gone = new TypeError("Failed to fetch dynamically imported module");
const page = (script: string) => `<html><script type="module" src="${script}"></script></html>`;

function build(over: Partial<Build>) {
  return { page: async () => page("/assets/index-new.js"), running: () => "/assets/index-old.js", reload: vi.fn<() => void>(), ...over };
}

// settled tells a promise that stays pending from one that answered.
const settled = (p: Promise<unknown>) => Promise.race([p.then(() => true, () => true), new Promise<boolean>((r) => setTimeout(() => r(false), 20))]);

describe("onNewBuild", () => {
  it("leaves alone the code that loads", async () => {
    const b = build({});
    await expect(onNewBuild(async () => "screen", b)()).resolves.toBe("screen");
    expect(b.reload).not.toHaveBeenCalled();
  });

  it("loads the page again when the server's page is of another build, and keeps waiting", async () => {
    const b = build({});
    const load = onNewBuild(() => Promise.reject(gone), b)();
    expect(await settled(load)).toBe(false);
    expect(b.reload).toHaveBeenCalledTimes(1);
  });

  it("shows the failure when the server's page is of the build that is running", async () => {
    const b = build({ page: async () => page("/assets/index-old.js") });
    await expect(onNewBuild(() => Promise.reject(gone), b)()).rejects.toBe(gone);
    expect(b.reload).not.toHaveBeenCalled();
  });

  it("shows the failure when the server does not answer, or answers with an error", async () => {
    for (const answer of [() => Promise.reject(new TypeError("Failed to fetch")), async () => ""]) {
      const b = build({ page: answer });
      await expect(onNewBuild(() => Promise.reject(gone), b)()).rejects.toBe(gone);
      expect(b.reload).not.toHaveBeenCalled();
    }
  });

  it("shows the failure when it cannot tell which build is running", async () => {
    const b = build({ running: () => null });
    await expect(onNewBuild(() => Promise.reject(gone), b)()).rejects.toBe(gone);
    expect(b.reload).not.toHaveBeenCalled();
  });
});
