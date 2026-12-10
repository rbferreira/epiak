// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the status page screens (spec 055) compute without drawing: the shape of the API's answers,
// how a strip block is classified and dated, and whether a form is complete.

export type EntryKind = "host" | "check" | "label";
export type PageState = "operational" | "degraded" | "down" | "maintenance" | "unknown";

export interface PageEntry {
  kind: EntryKind;
  ref: string;
  display_name: string;
}

export interface StatusPage {
  id: number;
  name: string;
  open: boolean;
  linked: boolean;
  entries: PageEntry[];
  revoked_at: string | null;
}

export interface PublicIncident {
  title: string;
  opened_at: string;
}

export interface PublicEntry {
  name: string;
  state: PageState;
  uptime_percent: number | null;
  days: (number | null)[];
  incidents: PublicIncident[];
}

export interface PublicPage {
  name: string;
  generated_at: string;
  entries: PublicEntry[];
}

export type Level = "ok" | "partial" | "bad" | "none";

// level classifies one day of the strip: the share of observed time the object was up.
export function level(pct: number | null): Level {
  if (pct === null) return "none";
  if (pct >= 99.9) return "ok";
  if (pct >= 95) return "partial";
  return "bad";
}

// blockDay is the UTC day (YYYY-MM-DD) of block i of n, the last block being the day of generated.
export function blockDay(generated: string, i: number, n: number): string {
  const d = new Date(generated);
  d.setUTCDate(d.getUTCDate() - (n - 1 - i));
  return d.toISOString().slice(0, 10);
}

// percent writes an uptime: two decimals below 100, none at 100, a dash when nothing was observed.
export function percent(p: number | null, lang = "en"): string {
  if (p === null) return "–";
  if (p >= 100) return "100%";
  const n = new Intl.NumberFormat(lang, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(Math.floor(p * 100) / 100);
  return `${n}%`;
}

export const maxEntries = 30;

export function blankEntry(kind: EntryKind = "host"): PageEntry {
  return { kind, ref: "", display_name: "" };
}

// complete says whether a form can be sent: a name, and every entry with what it shows and its name.
export function complete(name: string, entries: PageEntry[]): boolean {
  return (
    name.trim() !== "" &&
    entries.length > 0 &&
    entries.length <= maxEntries &&
    entries.every((e) => e.ref.trim() !== "" && e.display_name.trim() !== "")
  );
}

// splitPages separates the pages in use from the revoked ones.
export function splitPages(all: StatusPage[]): { live: StatusPage[]; revoked: StatusPage[] } {
  return { live: all.filter((p) => !p.revoked_at), revoked: all.filter((p) => p.revoked_at) };
}
