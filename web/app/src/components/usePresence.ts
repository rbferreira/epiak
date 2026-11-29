// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useLayoutEffect, useState } from "react";

// usePresence keeps a floating thing on screen while it leaves (spec 085): `open` turns it on at
// once; turned off, it stays mounted with data-state="closed" until its exit animation ends. With
// no exit animation (reduced motion ends it at once, a test has none) it goes away at once, as
// Radix's own Presence does.
export function usePresence(open: boolean): { mounted: boolean; state: "open" | "closed"; ref: (el: HTMLElement | null) => void } {
  const [mounted, setMounted] = useState(open);
  const [el, setEl] = useState<HTMLElement | null>(null);
  if (open && !mounted) setMounted(true);
  useLayoutEffect(() => {
    if (open || !mounted) return;
    const name = el ? getComputedStyle(el).animationName : "none";
    if (!el || !name || name === "none") {
      setMounted(false);
      return;
    }
    const done = (e: AnimationEvent) => {
      if (e.target === el) setMounted(false);
    };
    el.addEventListener("animationend", done);
    el.addEventListener("animationcancel", done);
    return () => {
      el.removeEventListener("animationend", done);
      el.removeEventListener("animationcancel", done);
    };
  }, [open, mounted, el]);
  const ref = useCallback((node: HTMLElement | null) => setEl(node), []);
  return { mounted, state: open ? "open" : "closed", ref };
}
