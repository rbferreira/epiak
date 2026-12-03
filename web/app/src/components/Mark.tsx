// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes, ReactNode } from "react";
import { useTranslation } from "react-i18next";
import s from "./Mark.module.css";

export type MarkTone =
  | "plain"
  | "critical"
  | "high"
  | "medium"
  | "low"
  | "up"
  | "maintenance"
  | "s1"
  | "s2"
  | "s4"
  | "s6";

export type MarkProps = {
  tone?: MarkTone;
  dot?: boolean;
  pulse?: boolean;
  mono?: boolean;
  upper?: boolean;
  // The text exactly as given: a name, an address or an identifier never gains a capital.
  verbatim?: boolean;
  className?: string;
  children: ReactNode;
  [data: `data-${string}`]: string | number | boolean | undefined;
} & Omit<HTMLAttributes<HTMLSpanElement>, "children" | "className">;

// In the interface's language, not the browser's: a Turkish browser showing English must not
// write "İnfo".
export function capitalizeFirst(text: string, lang?: string): string {
  const [first, ...rest] = Array.from(text);
  return first ? first.toLocaleUpperCase(lang) + rest.join("") : text;
}

// Mark is the one definition of a small Epiak label (DESIGN.md §4, "Mark"): a severity, a state,
// a kind, a count or a time. A screen's stylesheet never draws a mark of its own.
export function Mark({ tone = "plain", dot = false, pulse = false, mono = false, upper = false, verbatim = false, className, children, ...rest }: MarkProps) {
  const cls = [s.mark, mono && s.mono, upper && s.upper, className].filter(Boolean).join(" ");
  const { i18n } = useTranslation();
  const content = typeof children === "string" && !verbatim ? capitalizeFirst(children, i18n?.language || "en") : children;
  const showDot = dot || pulse;
  const dotCls = [s.dot, pulse && s.pulse].filter(Boolean).join(" ");
  return (
    <span {...rest} className={cls} data-tone={tone} data-upper={upper ? "" : undefined}>
      {showDot && <span className={dotCls} data-pulse={pulse ? "" : undefined} aria-hidden="true" />}
      <span className={s.text}>{content}</span>
    </span>
  );
}
