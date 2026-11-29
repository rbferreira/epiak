// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The logic behind a channel's quiet hours (spec 080): the block the API sends, what the form checks
// before it saves, and the sentence that says in words what it does.
import type { TFunction } from "i18next";
import { weekdayKeys } from "./routingModel";

// The lowest severity that still goes through during the window. Info is never announced, so a
// line at medium would hold nothing.
export const quietLines = ["critical", "high"] as const;

export interface Quiet {
  from: string;
  to: string;
  days: number[]; // 0 Sunday to 6: the day the window starts on; none is every day
  always_from: string;
}

export const blankQuiet = (): Quiet => ({ from: "23:00", to: "07:00", days: [], always_from: "critical" });

const clock = /^([01]\d|2[0-3]):[0-5]\d$/;

export interface QuietErrors {
  from?: string;
  to?: string;
}

// quietErrors checks the two times; the values are catalog keys.
export function quietErrors(q: Quiet): QuietErrors {
  const out: QuietErrors = {};
  if (!clock.test(q.from)) out.from = "quiet.err_time";
  if (!clock.test(q.to)) out.to = "quiet.err_time";
  else if (!out.from && q.from === q.to) out.to = "quiet.err_same";
  return out;
}

export const quietValid = (q: Quiet) => Object.keys(quietErrors(q)).length === 0;

// normalizeClock writes what a person typed as the 24-hour HH:MM the rest of Epiak shows: "9:30" and
// "930" are 09:30, "22" is 22:00. What cannot be read is left as it was, for the form to name.
export function normalizeClock(v: string): string {
  const s = v.trim();
  const m = /^(\d{1,2})(?::?(\d{2}))?$/.exec(s) ?? /^(\d)(\d{2})$/.exec(s);
  if (!m) return v;
  const h = Number(m[1]);
  const min = Number(m[2] ?? "0");
  if (h > 23 || min > 59) return v;
  return `${String(h).padStart(2, "0")}:${String(min).padStart(2, "0")}`;
}

// toggleDay adds or removes a day, keeping them in order.
export function toggleDay(days: number[], day: number, on: boolean): number[] {
  const rest = days.filter((d) => d !== day);
  return (on ? [...rest, day] : rest).sort((a, b) => a - b);
}

// quietBody is what the API takes: the block, or null to remove it. Seven days are every day.
export function quietBody(q: Quiet | null): Quiet | null {
  if (!q) return null;
  return { from: q.from, to: q.to, days: q.days.length === 7 ? [] : [...q.days].sort((a, b) => a - b), always_from: q.always_from };
}

// quietFrom reads the block the API sent.
export function quietFrom(q: Partial<Quiet> | null | undefined): Quiet | null {
  if (!q) return null;
  return { from: q.from ?? "", to: q.to ?? "", days: q.days ?? [], always_from: q.always_from || "critical" };
}

// quietSentence says what the quiet hours do, for the preview and the channels list.
export function quietSentence(q: Quiet, t: TFunction): string {
  const days = q.days.length === 0 || q.days.length === 7 ? t("quiet.days_every") : t("quiet.days_on", { list: q.days.map((d) => t("weekday." + weekdayKeys[d])).join(", ") });
  return t("quiet.preview", { from: q.from, to: q.to, days, line: t("quiet.line_" + q.always_from) });
}
