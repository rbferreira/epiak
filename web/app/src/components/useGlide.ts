// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useCallback, useEffect, useRef, useState } from "react";
import { sameSpot, spotOf, styleOf, type Spot } from "./glide";

export interface GlideOptions {
  items: string; // the items of the group, as a selector
  current?: string; // the item the mark sits on: aria-current, aria-pressed, aria-selected, data-highlighted
  follow?: boolean; // a second highlight follows the mouse and the keyboard focus among the items
}

// useGlide is the sliding focus of DESIGN.md §10: one highlight that slides between the items of a
// group instead of each item lighting up on its own. The group gets `box`; the highlight is an
// element the group renders (aria-hidden, absolutely placed, Glide.module.css) with `mark` (it
// follows `current`) or `hover` (it follows a mouse and the keyboard). It measures an item once
// per change and moves by transform; it jumps instead of sliding the first time and when the group
// is resized. While it works the group carries data-glide, so the items' own marks step aside; with
// no script, they stay.
export function useGlide<C extends HTMLElement = HTMLElement>({ items, current, follow = false }: GlideOptions) {
  const [box, setBox] = useState<C | null>(null);
  const markEl = useRef<HTMLElement | null>(null);
  const hoverEl = useRef<HTMLElement | null>(null);
  const mark = useCallback((el: HTMLElement | null) => {
    markEl.current = el;
  }, []);
  const hover = useCallback((el: HTMLElement | null) => {
    hoverEl.current = el;
  }, []);

  useEffect(() => {
    if (!box) return;
    const last = new WeakMap<HTMLElement, Spot>();
    const put = (el: HTMLElement | null, item: Element | null, slide: boolean) => {
      if (!el) return;
      if (!item) {
        el.removeAttribute("data-on");
        last.delete(el);
        return;
      }
      const b = box.getBoundingClientRect();
      const spot = spotOf(item.getBoundingClientRect(), {
        left: b.left,
        top: b.top,
        width: b.width,
        height: b.height,
        borderLeft: box.clientLeft,
        borderTop: box.clientTop,
        scrollLeft: box.scrollLeft,
        scrollTop: box.scrollTop,
      });
      const shown = el.hasAttribute("data-on");
      if (shown && sameSpot(last.get(el) ?? null, spot)) return;
      const jump = !slide || !shown;
      if (jump) el.style.transition = "none";
      Object.assign(el.style, styleOf(spot));
      if (jump) {
        void el.offsetWidth; // the jump is drawn before the transition comes back
        el.style.transition = "";
      }
      el.setAttribute("data-on", "");
      last.set(el, spot);
    };
    const sync = (slide: boolean) => {
      if (current) put(markEl.current, box.querySelector(current), slide);
    };
    const settle = () => {
      sync(false);
      put(hoverEl.current, null, false);
    };
    sync(false);
    box.setAttribute("data-glide", "");

    const frame = typeof requestAnimationFrame === "function" ? requestAnimationFrame : (f: () => void) => window.setTimeout(f, 16);
    const cancel = typeof cancelAnimationFrame === "function" ? cancelAnimationFrame : window.clearTimeout;
    let pending = 0;
    const soon = () => {
      cancel(pending);
      pending = frame(() => sync(true));
    };
    const watch = new MutationObserver(soon);
    watch.observe(box, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ["aria-current", "aria-pressed", "aria-selected", "aria-checked", "data-highlighted", "data-here"],
    });
    const resize = typeof ResizeObserver === "function" ? new ResizeObserver(settle) : null;
    resize?.observe(box);
    window.addEventListener("resize", settle);
    void document.fonts?.ready.then(settle);

    const item = (t: EventTarget | null): Element | null => {
      const it = t instanceof Element ? t.closest(items) : null;
      return it && box.contains(it) ? it : null;
    };
    const over = (e: PointerEvent) => {
      if (e.pointerType !== "mouse") return; // on touch the finger is already on the item
      const it = item(e.target);
      if (it) put(hoverEl.current, it, true);
    };
    const leave = () => put(hoverEl.current, null, false);
    const focus = (e: FocusEvent) => {
      const it = item(e.target);
      if (it && byKeyboard(it)) put(hoverEl.current, it, true);
    };
    const blur = (e: FocusEvent) => {
      if (!(e.relatedTarget instanceof Node && box.contains(e.relatedTarget))) leave();
    };
    if (follow) {
      box.addEventListener("pointerover", over);
      box.addEventListener("pointerleave", leave);
      box.addEventListener("focusin", focus);
      box.addEventListener("focusout", blur);
    }
    return () => {
      cancel(pending);
      watch.disconnect();
      resize?.disconnect();
      window.removeEventListener("resize", settle);
      box.removeEventListener("pointerover", over);
      box.removeEventListener("pointerleave", leave);
      box.removeEventListener("focusin", focus);
      box.removeEventListener("focusout", blur);
      box.removeAttribute("data-glide");
    };
  }, [box, items, current, follow]);

  return { box: setBox, mark, hover };
}

// byKeyboard says whether an item got its focus from the keyboard (an engine without :focus-visible
// says no: the pointer already moves the highlight).
function byKeyboard(el: Element): boolean {
  try {
    return el.matches(":focus-visible");
  } catch {
    return false;
  }
}
