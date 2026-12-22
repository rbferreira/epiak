// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Times in the browser's time zone, or in UTC when the user chose it (FR-026).
import { useTranslation } from "react-i18next";
import { useMe } from "../api/session";

export function useTimeZone(enabled = true): string | undefined {
  return useMe(enabled).data?.utc ? "UTC" : undefined;
}

// usableZone is the time zone when the browser knows it, and undefined (the browser's own) when it
// does not, as while a zone name is being typed.
export function usableZone(timeZone?: string): string | undefined {
  if (!timeZone) return undefined;
  try {
    new Intl.DateTimeFormat("en", { timeZone });
    return timeZone;
  } catch {
    return undefined;
  }
}

// formatTime is a full date and time, as a tooltip or a timeline shows it.
export function formatTime(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, {
    dateStyle: "medium",
    timeStyle: "medium",
    timeZone,
  }).format(new Date(iso)) + (timeZone === "UTC" ? " UTC" : "");
}

// formatDay is the date alone, "Dec 15, 2026", in the zone the screen shows times in.
export function formatDay(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeZone }).format(new Date(iso));
}

// stamp is a full date and time with the zone it is in, "13 Nov 2026, 05:54:10 GMT-3" or "… UTC":
// the absolute side of a "since when".
export function stamp(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "medium", timeZone }).format(new Date(iso)) +
    " " +
    (timeZone === "UTC"
      ? "UTC"
      : (new Intl.DateTimeFormat(lang, { timeZoneName: "short" }).formatToParts(new Date(iso)).find((p) => p.type === "timeZoneName")?.value ?? ""));
}

// shortTime is a day and a time that fit one line: "17/10 06:07:01".
export function shortTime(iso: string, lang: string, timeZone?: string): string {
  const d = new Date(iso);
  const day = new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", timeZone }).format(d);
  const time = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone }).format(d);
  return `${day} ${time}`;
}

function yearOf(d: Date, timeZone?: string): string {
  return new Intl.DateTimeFormat("en-US", { year: "numeric", timeZone }).format(d);
}

// dayTime is a day and a time to the minute: "17/10 06:07", under a relative time; includes the
// year only when `now` is given and the instant falls in a different calendar year.
export function dayTime(iso: string, lang: string, timeZone?: string, now?: number): string {
  const d = new Date(iso);
  const withYear = now !== undefined && yearOf(d, timeZone) !== yearOf(new Date(now), timeZone);
  // Built from the minute up, not by cutting the seconds off a longer text: the separator is the language's.
  const day = new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", ...(withYear ? { year: "numeric" as const } : {}), timeZone }).format(d);
  const time = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(d);
  return `${day} ${time}`;
}

// ago is a short relative time: "3 min", "2 h", "5 d".
// exactTime is the instant to the second, for the page of one thing: "03/12 09:29:07", with the
// year when it is not this one and "UTC" when the times are shown in UTC.
export function exactTime(iso: string, lang: string, timeZone?: string, now?: number): string {
  const d = new Date(iso);
  const withYear = now !== undefined && yearOf(d, timeZone) !== yearOf(new Date(now), timeZone);
  const day = new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", ...(withYear ? { year: "numeric" as const } : {}), timeZone }).format(d);
  const time = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone }).format(d);
  return `${day} ${time}${timeZone === "UTC" ? " UTC" : ""}`;
}

export function ago(iso: string, now: number, lang: string): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "always", style: "short" });
  if (s < 60) return rtf.format(-s, "second");
  if (s < 3600) return rtf.format(-Math.floor(s / 60), "minute");
  if (s < 86400) return rtf.format(-Math.floor(s / 3600), "hour");
  return rtf.format(-Math.floor(s / 86400), "day");
}

// relative is a short relative time for either a past instant (reusing ago) or a future one
// ("in 2 h", "in 3 yr.").
export function relative(iso: string, now: number, lang: string): string {
  const ms = new Date(iso).getTime();
  if (ms <= now) return ago(iso, now, lang);
  const s = Math.max(0, Math.round((ms - now) / 1000));
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "always", style: "short" });
  if (s < 3600) return rtf.format(Math.max(1, Math.ceil(s / 60)), "minute");
  if (s < 86400) return rtf.format(Math.round(s / 3600), "hour");
  const days = Math.round(s / 86400);
  if (days >= 365) return rtf.format(Math.round(days / 365), "year");
  return rtf.format(days, "day");
}

// Since shows how long ago, with the exact time on hover and for screen readers.
export function Since({ iso, now }: { iso: string; now: number }) {
  const { i18n } = useTranslation();
  const tz = useTimeZone();
  const exact = formatTime(iso, i18n.language, tz);
  return (
    <time dateTime={iso} title={exact}>
      {ago(iso, now, i18n.language)}
    </time>
  );
}
