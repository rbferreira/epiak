// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from "vitest";
import { noteServerDate } from "../api/clock";
import { maintenanceBody, runBulk } from "./bulk";

describe("runBulk", () => {
  it("never runs more than four at once, goes on after a failure, and keeps the order", async () => {
    let running = 0;
    let most = 0;
    const seen: number[] = [];
    const out = await runBulk(
      Array.from({ length: 10 }, (_, i) => i),
      async (i) => {
        running++;
        most = Math.max(most, running);
        await new Promise((r) => setTimeout(r, (10 - i) * 2));
        running--;
        if (i === 3) throw new Error("refused");
      },
      4,
      (n) => seen.push(n),
    );
    expect(most).toBe(4);
    expect(out.map((o) => o.item)).toEqual([0, 1, 2, 3, 4, 5, 6, 7, 8, 9]);
    expect(out.filter((o) => !o.ok)).toEqual([{ item: 3, ok: false, error: "refused" }]);
    expect(seen.at(-1)).toBe(10);
  });

  it("does nothing for nothing", async () => {
    expect(await runBulk([], async () => undefined)).toEqual([]);
  });
});

describe("maintenanceBody", () => {
  afterEach(() => {
    noteServerDate("Mon, 21 Dec 2026 12:00:00 GMT", Date.parse("Mon, 21 Dec 2026 12:00:00 GMT"));
    vi.useRealTimers();
  });

  it("starts a one-off window at the server's now when the browser clock is five minutes ahead", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-21T12:05:00Z"));
    noteServerDate("Mon, 21 Dec 2026 12:00:00 GMT", Date.now());
    expect(maintenanceBody("host:web1", 3600, "disk swap")).toEqual({
      object: "host:web1",
      kind: "once",
      starts_at: "2026-12-21T12:00:00.000Z",
      ends_at: "2026-12-21T13:00:00.000Z",
      note: "disk swap",
    });
  });

  it("is a switch with no duration", () => {
    expect(maintenanceBody("host:web1", 0, "")).toEqual({ object: "host:web1", kind: "switch", active: true, note: "" });
  });
});
