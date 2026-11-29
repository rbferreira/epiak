// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { sameSpot, spotOf, styleOf, type Frame } from "./glide";

const group: Frame = { left: 100, top: 50, width: 400, height: 300, borderLeft: 1, borderTop: 1, scrollLeft: 0, scrollTop: 0 };

describe("spotOf", () => {
  it("measures an item inside the group's border", () => {
    expect(spotOf({ left: 101, top: 51, width: 66, height: 52 }, group)).toEqual({ x: 0, y: 0, w: 66, h: 52 });
    expect(spotOf({ left: 201, top: 111, width: 66.4, height: 51.6 }, group)).toEqual({ x: 100, y: 60, w: 66, h: 52 });
  });
  it("follows the group's scroll, so the highlight scrolls with its item", () => {
    const scrolled = { ...group, scrollTop: 120 };
    // the item is now 20 px under the group's top on screen, 140 px into its content
    expect(spotOf({ left: 101, top: 71, width: 10, height: 10 }, scrolled).y).toBe(140);
  });
});

describe("sameSpot", () => {
  it("tells a move from no move", () => {
    const a = { x: 1, y: 2, w: 3, h: 4 };
    expect(sameSpot(a, { ...a })).toBe(true);
    expect(sameSpot(a, { ...a, y: 3 })).toBe(false);
    expect(sameSpot(null, a)).toBe(false);
    expect(sameSpot(null, null)).toBe(true);
  });
});

describe("styleOf", () => {
  it("moves by transform and sizes the highlight", () => {
    expect(styleOf({ x: 4, y: 60, w: 66, h: 52 })).toEqual({ transform: "translate(4px, 60px)", width: "66px", height: "52px" });
  });
});
