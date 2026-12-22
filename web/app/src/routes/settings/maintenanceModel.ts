// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The maintenance screen's views (spec 079): what runs now and what is planned, apart from the
// windows that are over.

export interface Listed {
  id?: number;
  object: string;
  kind: string;
  ends_at?: string | null;
  active_now?: boolean;
  next_start?: string | null;
}

// toLocalInput writes an instant for a datetime-local field, in the zone the screen shows times in
// ("UTC", or the browser's own); fromLocalInput reads what was typed back in that zone.
export function toLocalInput(iso?: string | null, tz?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (tz === "UTC") return d.toISOString().slice(0, 16);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}
export function fromLocalInput(v: string, tz?: string): string | null {
  if (!v) return null;
  return new Date(tz === "UTC" ? `${v}:00Z` : v).toISOString();
}

export const maintenanceViews = ["current", "ended", "all"] as const;
export type MaintenanceView = (typeof maintenanceViews)[number];

// A window's place: running now, planned (it runs again), or over.
export type Phase = "now" | "next" | "ended";
export const phases: readonly Phase[] = ["now", "next", "ended"];

export const phaseOf = (w: Listed): Phase => (w.active_now ? "now" : w.next_start ? "next" : "ended");

export const inView = (w: Listed, v: MaintenanceView) => v === "all" || (v === "ended") === (phaseOf(w) === "ended");

export function viewCounts(ws: readonly Listed[]): Record<MaintenanceView, number> & Record<Phase, number> {
  const out = { current: 0, ended: 0, all: ws.length, now: 0, next: 0 };
  for (const w of ws) {
    const p = phaseOf(w);
    out[p]++;
    if (p !== "ended") out.current++;
  }
  return out;
}

// openOn is the view without one chosen: what runs and is planned when there is any, all otherwise.
export const openOn = (ws: readonly Listed[]): MaintenanceView => (viewCounts(ws).current > 0 ? "current" : "all");

const time = (s?: string | null) => (s ? new Date(s).getTime() : 0);

// phaseGroups are a view's windows in the fixed order now, next, ended: what ends first, what starts
// first, what ended last on top.
export function phaseGroups<W extends Listed>(ws: readonly W[], v: MaintenanceView, name: (object: string) => string): { phase: Phase; windows: W[] }[] {
  const out: { phase: Phase; windows: W[] }[] = [];
  for (const p of phases) {
    const these = ws.filter((w) => inView(w, v) && phaseOf(w) === p);
    if (these.length === 0) continue;
    these.sort((a, b) => {
      const d =
        p === "now" ? (time(a.ends_at) || Infinity) - (time(b.ends_at) || Infinity) : p === "next" ? time(a.next_start) - time(b.next_start) : time(b.ends_at) - time(a.ends_at);
      return (Number.isNaN(d) ? 0 : d) || name(a.object).localeCompare(name(b.object));
    });
    out.push({ phase: p, windows: these });
  }
  return out;
}

// objectLink is the page of what a window is for.
export function objectLink(object: string): string | undefined {
  const [kind, ...rest] = object.split(":");
  const id = rest.join(":");
  if (!id) return undefined;
  if (kind === "host") return `/hosts/${encodeURIComponent(id)}`;
  if (kind === "check") return `/checks/${encodeURIComponent(id)}`;
  return undefined;
}

// until is a short relative time ahead: "in 3 d", "in 2 h".
export function until(iso: string, now: number, lang: string): string {
  const s = Math.max(0, Math.round((new Date(iso).getTime() - now) / 1000));
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "always", style: "short" });
  if (s < 3600) return rtf.format(Math.max(1, Math.ceil(s / 60)), "minute");
  if (s < 86400) return rtf.format(Math.round(s / 3600), "hour");
  return rtf.format(Math.round(s / 86400), "day");
}

// dayKey is the calendar day "YYYY-MM-DD" of an instant in UTC or in the browser's zone.
export function dayKey(d: Date, timeZone?: string): string {
  const p = (n: number) => String(n).padStart(2, "0");
  if (timeZone === "UTC") return `${d.getUTCFullYear()}-${p(d.getUTCMonth() + 1)}-${p(d.getUTCDate())}`;
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

export interface CalendarDay {
  key: string;
  day: number;
  date: Date;
}

// calendarDays lists the next `count` calendar days from `now`, using calendar arithmetic in the
// screen's zone so DST transitions never skip or repeat a day.
export function calendarDays(now: Date, count: number, timeZone?: string): CalendarDay[] {
  const utc = timeZone === "UTC";
  const y = utc ? now.getUTCFullYear() : now.getFullYear();
  const m = utc ? now.getUTCMonth() : now.getMonth();
  const d0 = utc ? now.getUTCDate() : now.getDate();
  return Array.from({ length: count }, (_, i) => {
    const date = utc ? new Date(Date.UTC(y, m, d0 + i)) : new Date(y, m, d0 + i);
    return {
      key: dayKey(date, timeZone),
      day: utc ? date.getUTCDate() : date.getDate(),
      date,
    };
  });
}
