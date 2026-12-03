// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// While Epiak settles after an outage (spec 101, FR-005) the Overview and the Incidents screen say,
// in one line, when it came back, until when it waits before opening alerts, and how many things
// are still out. Kept apart from the component so it is tested without a browser.

// What GET /settling sends.
export interface Settling {
  settling: boolean;
  since?: string;
  until?: string;
  out: number;
}

// While settling the line is asked again every so often: the count changes and the line goes
// when the wait ends.
export const SETTLING_REFRESH_MS = 15_000;

// hourMinute is a time of day to the minute, "16:06", in the reader's zone or UTC.
export function hourMinute(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(new Date(iso));
}

// settlingWords are the parameters of the line, or null when there is nothing to say: not settling,
// or past its end (an answer kept from before).
export function settlingWords(v: Settling | undefined, now: number, lang: string, timeZone?: string): { since: string; until: string; count: number } | null {
  if (!v?.settling || !v.since || !v.until || Date.parse(v.until) <= now) return null;
  return { since: hourMinute(v.since, lang, timeZone), until: hourMinute(v.until, lang, timeZone), count: v.out };
}
