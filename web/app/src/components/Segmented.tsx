// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { useRef, type KeyboardEvent, type ReactNode } from "react";
import s from "./Segmented.module.css";

export interface SegmentedOption<T extends string> {
  value: T;
  label: ReactNode;
}

// nextValue is the keyboard of a radio group: the arrow keys move the choice and wrap around.
export function nextValue<T>(order: readonly T[], current: T, key: string): T | null {
  const n = order.length;
  if (n === 0) return null;
  const i = Math.max(0, order.indexOf(current));
  if (key === "ArrowRight" || key === "ArrowDown") return order[(i + 1) % n] ?? null;
  if (key === "ArrowLeft" || key === "ArrowUp") return order[(i - 1 + n) % n] ?? null;
  return null;
}

// Segmented is the choice between a few options of DESIGN.md §4: one bordered strip, the chosen
// option under a block that slides to it. Only the chosen option is in the Tab order.
export function Segmented<T extends string>({
  options,
  value,
  onChange,
  label,
  dense = false,
  disabled = false,
}: {
  options: readonly SegmentedOption<T>[];
  value: T;
  onChange: (v: T) => void;
  label: string;
  dense?: boolean; // 28 px, mono small: for a period beside a chart (DESIGN.md §4)
  disabled?: boolean; // shown, but not applying here (the screen says why)
}) {
  const refs = useRef<Partial<Record<T, HTMLButtonElement | null>>>({});
  const index = Math.max(0, options.findIndex((o) => o.value === value));
  const onKeyDown = (e: KeyboardEvent) => {
    const next = nextValue(
      options.map((o) => o.value),
      value,
      e.key,
    );
    if (!next) return;
    e.preventDefault();
    onChange(next);
    refs.current[next]?.focus();
  };
  return (
    <div role="radiogroup" aria-label={label} aria-disabled={disabled || undefined} className={dense ? `${s.seg} ${s.dense}` : s.seg} onKeyDown={onKeyDown} style={{ gridTemplateColumns: `repeat(${options.length}, 1fr)` }}>
      <span
        className={s.knob}
        aria-hidden="true"
        style={{ width: `${100 / options.length}%`, transform: `translateX(${index * 100}%)` }}
      />
      {options.map((o, i) => {
        const on = o.value === value;
        return (
          <button
            key={o.value}
            ref={(el) => {
              refs.current[o.value] = el;
            }}
            type="button"
            role="radio"
            aria-checked={on}
            tabIndex={i === index ? 0 : -1} // a value that is none of the options still leaves a way in
            disabled={disabled}
            className={s.option}
            onClick={() => onChange(o.value)}
          >
            {o.label}
          </button>
        );
      })}
    </div>
  );
}
