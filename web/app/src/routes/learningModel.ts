// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Pure rules and formatting helpers for Epibot's learning mode (spec 115, ADR-0024): kept apart
// from React components so Vitest tests every rule directly.
import type { LearningSettings, LearningSettingsBody, Night, NightCounts, Note, NoteCounts, NoteSource, NoteState } from "../api/learning";
import { formatDuration } from "../forms/fields";

export const NOTE_MAX_CHARS = 300;
export const GUIDANCE_MAX_CHARS = 2000;
export const MIN_NIGHT_TOKENS = 10_000;
export const MAX_NIGHT_TOKENS = 2_000_000;

export const noteViews = ["all", "settled", "tentative", "archived"] as const;
export type NoteView = (typeof noteViews)[number];

// queryStateForView maps a counter tab to the API's ?state= filter. Omitting state returns both
// settled and tentative notes (contracts/rest-api.yaml).
export function queryStateForView(view: NoteView): NoteState | undefined {
  return view === "all" ? undefined : view;
}

export function noteViewCounts(c: NoteCounts): Record<NoteView, number> {
  return {
    all: c.settled + c.tentative,
    settled: c.settled,
    tentative: c.tentative,
    archived: c.archived,
  };
}

export interface SubjectDisplay {
  kind: "installation" | "host" | "check" | "label" | "other";
  name: string;
  to: string | null;
  gone: boolean;
}

// describeSubject turns a note's subject key and optional subject_name into a display name, link
// target, and whether the underlying host or check has been removed.
export function describeSubject(subject: string, subjectName?: string): SubjectDisplay {
  if (subject === "installation") {
    return { kind: "installation", name: "", to: null, gone: false };
  }
  if (subject.startsWith("host:")) {
    const raw = subject.slice("host:".length);
    const name = (subjectName ?? "").trim();
    const gone = name === "";
    return {
      kind: "host",
      name: gone ? raw : name,
      to: gone ? null : `/hosts/${encodeURIComponent(raw)}`,
      gone,
    };
  }
  if (subject.startsWith("check:")) {
    const raw = subject.slice("check:".length);
    const name = (subjectName ?? "").trim();
    const gone = name === "";
    return {
      kind: "check",
      name: gone ? raw : name,
      to: gone ? null : `/checks/${encodeURIComponent(raw)}`,
      gone,
    };
  }
  if (subject.startsWith("label:")) {
    const raw = subject.slice("label:".length);
    const name = (subjectName ?? "").trim() || raw;
    return { kind: "label", name, to: null, gone: false };
  }
  const name = (subjectName ?? "").trim();
  return { kind: "other", name: name || subject, to: null, gone: name === "" };
}

export interface NoteGroup {
  subject: string;
  display: SubjectDisplay;
  notes: Note[];
}

// groupNotes groups notes by subject with "installation" first and the rest sorted alphabetically
// by their display name. Inside each group: pinned first, then most recently updated.
export function groupNotes(notes: readonly Note[]): NoteGroup[] {
  const bySubject = new Map<string, NoteGroup>();
  for (const n of notes) {
    let g = bySubject.get(n.subject);
    if (!g) {
      g = { subject: n.subject, display: describeSubject(n.subject, n.subject_name), notes: [] };
      bySubject.set(n.subject, g);
    } else if (g.display.gone && n.subject_name) {
      g.display = describeSubject(n.subject, n.subject_name);
    }
    g.notes.push(n);
  }
  const groups = [...bySubject.values()];
  for (const g of groups) {
    g.notes.sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      const t = Date.parse(b.updated_at) - Date.parse(a.updated_at);
      if (Number.isFinite(t) && t !== 0) return t;
      return b.id - a.id;
    });
  }
  groups.sort((a, b) => {
    if (a.subject === "installation" && b.subject !== "installation") return -1;
    if (b.subject === "installation" && a.subject !== "installation") return 1;
    return a.display.name.localeCompare(b.display.name) || a.subject.localeCompare(b.subject);
  });
  return groups;
}

// filterNotes searches across note text, subject keys and names, authors, and source names/refs.
export function filterNotes(notes: readonly Note[], query: string, installationLabel = ""): Note[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...notes];
  const inst = installationLabel.toLowerCase();
  return notes.filter((n) => {
    if (n.text.toLowerCase().includes(q)) return true;
    if (n.subject.toLowerCase().includes(q)) return true;
    if (n.subject_name && n.subject_name.toLowerCase().includes(q)) return true;
    if (n.subject === "installation" && inst && inst.includes(q)) return true;
    if (n.confirmed_by && n.confirmed_by.toLowerCase().includes(q)) return true;
    if (n.sources?.some((s) => s.ref.toLowerCase().includes(q) || (s.name && s.name.toLowerCase().includes(q)))) return true;
    return false;
  });
}

// sourceRefId strips an optional "<kind>:" prefix from a source's ref so both "42" and "incident:42"
// build the right route.
export function sourceRefId(src: Pick<NoteSource, "kind" | "ref">): string {
  const prefix = `${src.kind}:`;
  return src.ref.startsWith(prefix) ? src.ref.slice(prefix.length) : src.ref;
}

export function sourceLink(src: NoteSource): { to: string | null; id: string; gone: boolean } {
  const id = sourceRefId(src);
  switch (src.kind) {
    case "incident":
      return { to: id ? `/incidents/${encodeURIComponent(id)}` : null, id, gone: false };
    case "knowledge":
      return { to: id ? `/knowledge/${encodeURIComponent(id)}` : null, id, gone: false };
    case "host": {
      const gone = !(src.name ?? "").trim();
      return { to: !gone && id ? `/hosts/${encodeURIComponent(id)}` : null, id, gone };
    }
    case "check": {
      const gone = !(src.name ?? "").trim();
      return { to: !gone && id ? `/checks/${encodeURIComponent(id)}` : null, id, gone };
    }
  }
}

const DATE_ONLY = /^(\d{4})-(\d{2})-(\d{2})$/;

// formatShortDay writes a date such as "13 Dec" (or "13 de dez."), adding the year only when it
// differs from `now`. Bare YYYY-MM-DD dates are read at noon UTC so time zones never shift the day.
export function formatShortDay(raw: string, lang: string, timeZone?: string, now?: number): string {
  const match = DATE_ONLY.exec(raw.trim());
  let date: Date;
  let tz = timeZone;
  if (match) {
    date = new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]), 12, 0, 0));
    tz = "UTC";
  } else {
    date = new Date(raw);
    if (Number.isNaN(date.getTime())) return raw;
  }
  const refYear = now !== undefined ? new Date(now).getUTCFullYear() : new Date().getUTCFullYear();
  const dateYear = match ? Number(match[1]) : date.getUTCFullYear();
  const opts: Intl.DateTimeFormatOptions = {
    day: "numeric",
    month: "short",
    ...(dateYear !== refYear ? { year: "numeric" } : {}),
    timeZone: tz,
  };
  return new Intl.DateTimeFormat(lang, opts).format(date);
}

// formatClockHour writes an instant's hour and minute in 24-hour HH:MM form, e.g. "03:00".
export function formatClockHour(iso: string, timeZone?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(d);
}

// formatEvery maps a pattern's period in seconds to a plain-language catalog key.
export function formatEvery(everyS: number | undefined): { key: string; count?: number; duration?: string } | null {
  if (!everyS || everyS <= 0) return null;
  if (Math.abs(everyS - 3600) <= 360) return { key: "learning.every_hour" };
  if (Math.abs(everyS - 86_400) <= 7200) return { key: "learning.every_day" };
  if (Math.abs(everyS - 604_800) <= 43_200) return { key: "learning.every_week" };
  if (everyS >= 27 * 86_400 && everyS <= 32 * 86_400) return { key: "learning.every_month" };
  if (everyS >= 86_400) return { key: "learning.every_days", count: Math.round(everyS / 86_400) };
  if (everyS >= 3600) return { key: "learning.every_hours", count: Math.round(everyS / 3600) };
  return { key: "learning.every_duration", duration: formatDuration(everyS) };
}

export interface CountPart {
  key: string;
  count: number;
}

export function nightCountParts(counts: NightCounts | undefined): CountPart[] {
  if (!counts) return [];
  const entries: [string, number][] = [
    ["learning.night_added", counts.added ?? 0],
    ["learning.night_joined", counts.joined ?? 0],
    ["learning.night_corrected", counts.corrected ?? 0],
    ["learning.night_archived", counts.archived ?? 0],
    ["learning.night_refused", counts.refused ?? 0],
    ["learning.night_skipped", counts.skipped ?? 0],
  ];
  return entries.filter(([, n]) => n > 0).map(([key, count]) => ({ key, count }));
}

export function lastCompletedNight(nights: readonly Night[]): Night | null {
  return nights.find((n) => n.state === "done" || n.state === "partial") ?? null;
}

export function formatBytes(bytes: number, lang: string): string {
  const fmt = new Intl.NumberFormat(lang, { maximumFractionDigits: 1 });
  if (bytes < 1024) return `${fmt.format(bytes)} B`;
  if (bytes < 1024 * 1024) return `${fmt.format(bytes / 1024)} KB`;
  return `${fmt.format(bytes / (1024 * 1024))} MB`;
}

export function prettyMaterial(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

// What the form holds: the night's token limit is null while its field is empty.
export type LearningDraft = Omit<LearningSettings, "max_tokens"> & { max_tokens: number | null };

export function toLearningDraft(s: Partial<LearningSettings> | undefined): LearningDraft {
  return {
    enabled: Boolean(s?.enabled),
    hour: typeof s?.hour === "number" && Number.isInteger(s.hour) ? s.hour : 3,
    weekday: typeof s?.weekday === "number" && Number.isInteger(s.weekday) ? s.weekday : 0,
    max_tokens: typeof s?.max_tokens === "number" && Number.isFinite(s.max_tokens) ? s.max_tokens : 200_000,
    guidance: typeof s?.guidance === "string" ? s.guidance : "",
    version: typeof s?.version === "number" ? s.version : 0,
  };
}

export function learningBody(d: LearningDraft): LearningSettingsBody {
  return {
    enabled: d.enabled,
    hour: d.hour,
    weekday: d.weekday,
    max_tokens: d.max_tokens as number, // a null is refused by validateLearningDraft before anything is sent
    guidance: d.guidance,
  };
}

export function validateLearningDraft(d: Pick<LearningDraft, "hour" | "weekday" | "max_tokens" | "guidance">): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!Number.isInteger(d.hour) || d.hour < 0 || d.hour > 23) errors.hour = "learning.err_hour";
  if (!Number.isInteger(d.weekday) || d.weekday < 0 || d.weekday > 6) errors.weekday = "learning.err_weekday";
  if (d.max_tokens === null) errors.max_tokens = "form.required";
  else if (!Number.isInteger(d.max_tokens) || d.max_tokens < MIN_NIGHT_TOKENS || d.max_tokens > MAX_NIGHT_TOKENS) {
    errors.max_tokens = "learning.err_max_tokens";
  }
  if (d.guidance.length > GUIDANCE_MAX_CHARS) errors.guidance = "learning.err_guidance";
  return errors;
}

export const HOURS = Array.from({ length: 24 }, (_, h) => h);
export const WEEKDAYS = [0, 1, 2, 3, 4, 5, 6] as const;

export function hourLabel(h: number): string {
  return `${String(h).padStart(2, "0")}:00`;
}
