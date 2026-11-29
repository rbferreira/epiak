// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { runBulk } from "./bulk";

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
