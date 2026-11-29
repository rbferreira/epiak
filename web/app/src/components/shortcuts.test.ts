// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { places } from "./places";
import { CHORD_MS, chordStep, goKeys, shortcutRows } from "./shortcuts";

const free = { typing: false, blocked: false };
const keys = goKeys(places);

describe("places", () => {
  it("gives every place its own key after G, and never G itself", () => {
    const all = places.map((p) => p.go);
    expect(new Set(all).size).toBe(all.length);
    expect(all).not.toContain("g");
    expect(keys.o).toBe("/");
    expect(keys.i).toBe("/incidents");
    expect(keys.s).toBe("/settings");
  });
});

describe("chordStep", () => {
  it("waits after G and goes with the next key", () => {
    const first = chordStep(null, { key: "g" }, 1000, free, keys);
    expect(first).toEqual({ pendingAt: 1000, consume: true });
    const second = chordStep(first.pendingAt, { key: "h" }, 1400, free, keys);
    expect(second).toEqual({ pendingAt: null, to: "/hosts", consume: true });
  });

  it("takes a capital G and a capital second key too", () => {
    const first = chordStep(null, { key: "G" }, 0, free, keys);
    expect(chordStep(first.pendingAt, { key: "I" }, 100, free, keys).to).toBe("/incidents");
  });

  it("lets the second key come within the time and not after", () => {
    expect(chordStep(0, { key: "o" }, CHORD_MS, free, keys).to).toBe("/");
    const late = chordStep(0, { key: "o" }, CHORD_MS + 1, free, keys);
    expect(late.to).toBeUndefined();
    expect(late.consume).toBe(false);
  });

  it("does nothing for a second key that is no place's, and forgets the G", () => {
    expect(chordStep(0, { key: "z" }, 100, free, keys)).toEqual({ pendingAt: null, consume: false });
  });

  it("starts again with a second G", () => {
    expect(chordStep(0, { key: "g" }, 500, free, keys)).toEqual({ pendingAt: 500, consume: true });
  });

  it("ignores a lone place key", () => {
    expect(chordStep(null, { key: "h" }, 0, free, keys)).toEqual({ pendingAt: null, consume: false });
  });

  it("does nothing while typing, while a dialog is open, or with a modifier held", () => {
    for (const ctx of [{ typing: true, blocked: false }, { typing: false, blocked: true }]) {
      expect(chordStep(null, { key: "g" }, 0, ctx, keys)).toEqual({ pendingAt: null, consume: false });
      expect(chordStep(0, { key: "h" }, 1, ctx, keys).to).toBeUndefined();
    }
    for (const mod of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
      expect(chordStep(null, { key: "g", ...mod }, 0, free, keys).consume).toBe(false);
      expect(chordStep(0, { key: "h", ...mod }, 1, free, keys).to).toBeUndefined();
    }
  });
});

describe("shortcutRows", () => {
  it("lists the go-to field, then G and the key of every place", () => {
    const rows = shortcutRows(places);
    expect(rows.slice(0, 2).map((r) => r.keys.join("+"))).toEqual(["Ctrl+K", "/"]);
    expect(rows).toHaveLength(2 + places.length);
    expect(rows[2]).toEqual({ keys: ["G", "O"], label: "nav.overview", alias: "rail.overview", then: true });
  });
});
