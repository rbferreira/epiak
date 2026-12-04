// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Maintenance as a host's or a check's page sees it (spec 032): what to offer, what the request is,
// and why an object is in maintenance. Apart from the screens so it can be tested.

// The part of a window these screens read, as GET /maintenance sends it.
export interface MaintWindow {
  id: number;
  object: string; // host:<name> or check:<id>
  kind: string;
  starts_at?: string | null;
  ends_at?: string | null;
  note: string;
  version: number;
  active_now: boolean;
}

export type Quick = "1h" | "4h" | "tomorrow" | "open" | "custom";
export const quicks: readonly Quick[] = ["1h", "4h", "tomorrow", "open", "custom"];

// The hour "until tomorrow" means.
export const TOMORROW_HOUR = 8;

// parseCustom reads a datetime-local string in the screen's zone (UTC or browser local);
// a string that already carries a zone (Z or ±HH:MM) is parsed as given.
function parseCustom(custom: string, utc: boolean): Date {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?$/.exec(custom);
  if (m) {
    const y = Number(m[1]);
    const mo = Number(m[2]) - 1;
    const d = Number(m[3]);
    const h = Number(m[4]);
    const mi = Number(m[5]);
    const s = Number(m[6] ?? 0);
    const ms = m[7] ? Number(m[7].padEnd(3, "0")) : 0;
    return utc ? new Date(Date.UTC(y, mo, d, h, mi, s, ms)) : new Date(y, mo, d, h, mi, s, ms);
  }
  return new Date(custom);
}

// endFor is when a quick choice ends, as an instant; null for "no end". The time zone is the
// screens' own: UTC when the person chose UTC, the browser's otherwise.
export function endFor(q: Quick, now: Date, utc: boolean, custom: string | null): Date | null {
  switch (q) {
    case "1h":
      return new Date(now.getTime() + 3600_000);
    case "4h":
      return new Date(now.getTime() + 4 * 3600_000);
    case "tomorrow":
      return utc
        ? new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + 1, TOMORROW_HOUR))
        : new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, TOMORROW_HOUR);
    case "custom":
      return custom ? parseCustom(custom, utc) : null;
    case "open":
      return null;
  }
}

// request is the body of POST /maintenance for a choice: a switch with no end, a one-off window
// from now otherwise. An end that is not after now is a problem for the form to show.
export function request(object: string, q: Quick, now: Date, utc: boolean, custom: string | null, note: string):
  | { body: Record<string, unknown> }
  | { problem: "no_end" | "past" } {
  if (q === "open") return { body: { object, kind: "switch", active: true, note } };
  const end = endFor(q, now, utc, custom);
  if (!end || Number.isNaN(end.getTime())) return { problem: "no_end" };
  if (end.getTime() <= now.getTime()) return { problem: "past" };
  return { body: { object, kind: "once", starts_at: now.toISOString(), ends_at: end.toISOString(), note } };
}

// Why is an object in maintenance, and what can be done about it from where it is seen:
//   window     a one-off window or a switch is running on it: it can be ended
//   recurring  a recurring window is running: the Maintenance screen edits or removes it
//   on_demand  its machine is On demand and stopped: it follows the machine, nothing to end
//   inherited  the window is on something it depends on or runs on
//   null       it is not in maintenance
export type Why = "window" | "recurring" | "on_demand" | "inherited";

export interface Standing {
  why: Why | null;
  endable: MaintWindow[]; // the windows "End maintenance" ends
  until: string | null; // the latest end of those, when they all have one
}

export function standing(windows: readonly MaintWindow[], object: string, state: string, stoppedNormal: boolean): Standing {
  const own = windows.filter((w) => w.object === object && w.active_now);
  const endable = own.filter((w) => w.kind === "switch" || w.kind === "once");
  const ends = endable.map((w) => w.ends_at ?? null);
  const until = ends.length > 0 && ends.every((e) => e) ? ([...ends].sort().at(-1) ?? null) : null;
  let why: Why | null = null;
  if (endable.length > 0) why = "window";
  else if (own.length > 0) why = "recurring";
  else if (state === "maintenance") why = stoppedNormal ? "on_demand" : "inherited";
  return { why, endable, until };
}
