// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Times in the browser's time zone, or in UTC when the user chose it (FR-026).
import { useTranslation } from "react-i18next";
import { useMe } from "../api/session";

export function useTimeZone(): string | undefined {
  return useMe().data?.utc ? "UTC" : undefined;
}

// formatTime is a full date and time, as a tooltip or a timeline shows it.
export function formatTime(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, {
    dateStyle: "medium",
    timeStyle: "medium",
    timeZone,
  }).format(new Date(iso)) + (timeZone === "UTC" ? " UTC" : "");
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

// dayTime is a day and a time to the minute: "17/10 06:07", under a relative time.
export function dayTime(iso: string, lang: string, timeZone?: string): string {
  return shortTime(iso, lang, timeZone).replace(/:\d\d$/, "");
}

// ago is a short relative time: "3 min", "2 h", "5 d".
export function ago(iso: string, now: number, lang: string): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "always", style: "short" });
  if (s < 60) return rtf.format(-s, "second");
  if (s < 3600) return rtf.format(-Math.floor(s / 60), "minute");
  if (s < 86400) return rtf.format(-Math.floor(s / 3600), "hour");
  return rtf.format(-Math.floor(s / 86400), "day");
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
