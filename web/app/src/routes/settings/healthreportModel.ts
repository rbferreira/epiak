// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The pure rules of Settings › Health report (spec 044), kept apart from the screen so Vitest can
// check them.

export type Period = "daily" | "weekly" | "monthly";

export interface ReportSettings {
  enabled: boolean;
  period: Period;
  time: string;
  weekday: number;
  month_day: number | null; // null while the field is empty
  channel: string;
  exclude_hosts: string[];
  exclude_labels: string[];
  include_checkup: boolean;
}

export interface CheckupSettings {
  enabled: boolean;
  time: string;
  channel: string;
}

export interface HealthReportSettings {
  report: ReportSettings;
  checkup: CheckupSettings;
  version: number;
}

// linesToList reads one entry per line: trimmed, no empty lines, no repeats.
export function linesToList(text: string): string[] {
  return [...new Set(text.split("\n").map((l) => l.trim()).filter((l) => l !== ""))];
}

export function listToLines(list: string[]): string {
  return list.join("\n");
}

export const validTime = (s: string): boolean => /^([01]\d|2[0-3]):[0-5]\d$/.test(s);

// validLabel is key=value with a key.
export const validLabel = (s: string): boolean => {
  const i = s.indexOf("=");
  return i > 0 && s.slice(0, i).trim() !== "";
};

// problem names the first field a draft cannot be saved with, or null.
export function problem(d: HealthReportSettings): "report.time" | "checkup.time" | "report.month_day" | "report.exclude_labels" | null {
  if (!validTime(d.report.time)) return "report.time";
  if (!validTime(d.checkup.time)) return "checkup.time";
  if (d.report.month_day === null || d.report.month_day < 1 || d.report.month_day > 28 || !Number.isInteger(d.report.month_day)) return "report.month_day";
  if (d.report.exclude_labels.some((l) => !validLabel(l))) return "report.exclude_labels";
  return null;
}

// same says whether two drafts hold the same settings.
export function same(a: HealthReportSettings, b: HealthReportSettings): boolean {
  return JSON.stringify([a.report, a.checkup]) === JSON.stringify([b.report, b.checkup]);
}

export const weekdays = [0, 1, 2, 3, 4, 5, 6] as const;

// The kept pages (spec 044, contracts/rest-api.yaml).
export interface PageItem {
  id: number;
  kind: "report" | "checkup";
  from: string;
  to: string;
  created_at: string;
  manual: boolean;
  sent_to: string;
  has_summary: boolean;
  failed?: boolean; // the page only says it could not be made
  opened: number;
  attention: number;
}

export interface Checkup {
  certificates?: { host: string; check: string; expires: string }[];
  disks?: { host: string; mount: string; percent: number; full_in_days?: number }[];
  backups?: { host: string; id: string; last: string }[];
  disabled?: { host: string; check: string }[];
  maintenance?: { object: string; since: string; note?: string }[];
  agents?: { host: string; version: string }[];
}

export interface Body {
  opened: number;
  down_s: number;
  by_severity: { severity: string; count: number }[];
  objects: { object: string; name: string; incidents: number; down_s: number; open_now: boolean }[];
  open: { id: number; severity: string; object: string; name: string; since: string }[];
  taken_by: { by: string; count: number }[];
  not_taken: number;
  intermittent: { object: string; name: string; incidents: number; share: number }[];
  unstable?: number;
  availability: { host: string; percent: number; down_s: number }[];
  availability_hosts: number;
  away_s?: number; // spec 111: Epiak itself was away, not measured
  open_total?: number; // how many are open when `open` holds fewer
}

export interface Page extends Omit<PageItem, "has_summary" | "opened" | "attention" | "failed"> {
  summary: string;
  summary_model?: string;
  content: { kind: string; from: string; to: string; tz: string; report?: Body; checkup?: Checkup; excluded?: boolean; failed?: boolean };
}

// checkupCount is how many things a check-up lists.
export function checkupCount(c: Checkup | undefined): number {
  if (!c) return 0;
  return [c.certificates, c.disks, c.backups, c.disabled, c.maintenance, c.agents].reduce((n, l) => n + (l?.length ?? 0), 0);
}
