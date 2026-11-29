// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The arithmetic of the sliding focus (spec 085, DESIGN.md §10): where the one highlight of a
// group goes, measured against the group it slides in.

export interface Rect {
  left: number;
  top: number;
  width: number;
  height: number;
}

// The group as the highlight sees it: its box on screen, its border (an absolute child starts
// inside the border) and how far it has scrolled (the highlight scrolls with the items).
export interface Frame extends Rect {
  borderLeft: number;
  borderTop: number;
  scrollLeft: number;
  scrollTop: number;
}

export interface Spot {
  x: number;
  y: number;
  w: number;
  h: number;
}

// spotOf is where an item sits inside its group, in the group's own coordinates.
export function spotOf(item: Rect, group: Frame): Spot {
  return {
    x: Math.round(item.left - group.left - group.borderLeft + group.scrollLeft),
    y: Math.round(item.top - group.top - group.borderTop + group.scrollTop),
    w: Math.round(item.width),
    h: Math.round(item.height),
  };
}

// sameSpot says whether a move would change nothing, so the highlight is not written again.
export function sameSpot(a: Spot | null, b: Spot | null): boolean {
  if (!a || !b) return a === b;
  return a.x === b.x && a.y === b.y && a.w === b.w && a.h === b.h;
}

// styleOf is the highlight's style for a spot: it moves by transform only; its size is set, not
// animated (FR-002).
export function styleOf(s: Spot): { transform: string; width: string; height: string } {
  return { transform: `translate(${s.x}px, ${s.y}px)`, width: `${s.w}px`, height: `${s.h}px` };
}
