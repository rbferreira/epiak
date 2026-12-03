// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { dayTime, exactTime, relative, stamp, useTimeZone } from "./Time";
import { useNow } from "./useNow";
import s from "./When.module.css";

export interface WhenProps {
  at: string;
  now?: number;
  since?: boolean;
  // The page of one thing: the second line is the instant to the second, in plain sight.
  exact?: boolean;
  inline?: boolean;
  align?: "right" | "left";
  primary?: ReactNode;
  timeZone?: string | null;
  lang?: string;
  className?: string;
}

// When is the one way to write a time outside a log (DESIGN.md §4, "Lines and blocks with room"):
// how long ago (or a supplied duration) in mono 600, optionally the short date ("03/12 07:37",
// never seconds, the year only when it differs from this year) in --muted under or beside it, and
// the full date with time zone in `title` on a `<time dateTime>`.
export function When({ at, now, since = false, exact = false, inline = false, align = "right", primary, timeZone, lang, className }: WhenProps) {
  const { i18n } = useTranslation();
  const userTz = useTimeZone(timeZone === undefined);
  const liveNow = useNow(now === undefined);
  const tz = timeZone === undefined ? userTz : (timeZone ?? undefined);
  const refNow = now ?? liveNow;
  const locale = lang ?? (i18n?.language || "en");
  const full = stamp(at, locale, tz);
  const main = primary ?? relative(at, refNow, locale);
  const cls = [s.when, align === "left" && s.left, inline && s.inline, className].filter(Boolean).join(" ");
  return (
    <time dateTime={at} title={full} className={cls}>
      <span className={s.main}>{main}</span>
      {exact ? <span className={s.sub}>{exactTime(at, locale, tz, refNow)}</span> : since && <span className={s.sub}>{dayTime(at, locale, tz, refNow)}</span>}
    </time>
  );
}
