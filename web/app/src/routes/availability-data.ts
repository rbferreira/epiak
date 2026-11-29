// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The availability report's periods, its label choice and its CSV (FR-015). The figures are the
// API's: this file only asks for them and writes them out.

import type { OverviewRow } from "./overview-data";

export interface Report {
  from: string;
  to: string;
  include_maintenance: boolean;
  availability_percent: number | null;
  up_s: number;
  down_s: number;
  maintenance_s: number;
  no_data_s: number;
  incidents: { id: number; opened_at: string; resolved_at: string | null; reason: string }[];
}

// runGate lets only the latest of several overlapping runs deliver its result: begin() ends the
// previous run (its signal aborts, current() turns false) and starts a new one; cancel() ends all.
export function runGate() {
  let n = 0;
  let ctl: AbortController | null = null;
  return {
    begin() {
      ctl?.abort();
      const mine = new AbortController();
      ctl = mine;
      const id = ++n;
      return { signal: mine.signal, current: () => id === n };
    },
    cancel() {
      n++;
      ctl?.abort();
      ctl = null;
    },
  };
}

export type PresetId = "7d" | "30d" | "this_month" | "last_month";

// period returns the start and end of a preset, at whole days in the browser's time zone.
export function period(id: PresetId, now: Date): [Date, Date] {
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate());
  const today = day(now);
  switch (id) {
    case "7d":
      return [new Date(today.getTime() - 7 * 86_400_000), now];
    case "30d":
      return [new Date(today.getTime() - 30 * 86_400_000), now];
    case "this_month":
      return [new Date(now.getFullYear(), now.getMonth(), 1), now];
    case "last_month":
      return [new Date(now.getFullYear(), now.getMonth() - 1, 1), new Date(now.getFullYear(), now.getMonth(), 1)];
  }
}

// duration writes seconds as days, hours and minutes: "2 d 3 h", "45 min", "0 min".
export function duration(s: number): string {
  const m = Math.round(s / 60);
  const d = Math.floor(m / 1440);
  const h = Math.floor((m % 1440) / 60);
  const min = m % 60;
  if (d > 0) return h > 0 ? `${d} d ${h} h` : `${d} d`;
  if (h > 0) return min > 0 ? `${h} h ${min} min` : `${h} h`;
  return `${min} min`;
}

const cell = (v: string | number | null) => {
  const s = v === null ? "" : String(v);
  return /[",\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
};

// csv writes one line per object, with the API's numbers unchanged: seconds and the percentage.
export function csv(rows: { name: string; kind: string; report: Report }[]): string {
  const head = ["object", "kind", "from", "to", "availability_percent", "up_s", "down_s", "maintenance_s", "no_data_s", "incidents"];
  const lines = rows.map(({ name, kind, report: r }) =>
    [name, kind, r.from, r.to, r.availability_percent, r.up_s, r.down_s, r.maintenance_s, r.no_data_s, r.incidents.length]
      .map(cell)
      .join(","),
  );
  return [head.join(","), ...lines].join("\n") + "\n";
}

// ---- Choosing hosts by label (spec 023) ----

// readLabels reads ?label=key=value (repeated) from the URL. A value is any text after the first
// "="; a parameter without a key, without "=" or without a value is ignored, and so is a repeat.
export function readLabels(q: URLSearchParams): string[] {
  const out: string[] = [];
  for (const raw of q.getAll("label")) {
    const l = raw.trim();
    const i = l.indexOf("=");
    if (i > 0 && i < l.length - 1 && !out.includes(l)) out.push(l);
  }
  return out;
}

// withLabels is a copy of the URL with exactly these labels as its label parameters; every other
// parameter is kept.
export function withLabels(q: URLSearchParams, labels: readonly string[]): URLSearchParams {
  const out = new URLSearchParams(q);
  out.delete("label");
  for (const l of labels) out.append("label", l);
  return out;
}

// carries says whether a host has the label "key=value" (the value is compared as it is).
export function carries(r: OverviewRow, label: string): boolean {
  const i = label.indexOf("=");
  return (r.labels ?? {})[label.slice(0, i)] === label.slice(i + 1);
}

// labelled is the hosts that carry at least one of the labels: several labels are a union, so a
// host with two of them is listed once. (Spec 023, assumption 1.)
export function labelled(hosts: readonly OverviewRow[], labels: readonly string[]): OverviewRow[] {
  if (labels.length === 0) return [];
  return hosts.filter((h) => labels.some((l) => carries(h, l)));
}

// choiceBase is what the report covers apart from the labels: the hosts ticked by hand. Until
// someone ticks, it is every host (the default); once a label is chosen and nothing was ticked, it
// is empty, so the first label is the report, not a layer over "every host" (assumption 4).
export function choiceBase(labels: readonly string[], chosen: ReadonlySet<string> | null, everyHost: ReadonlySet<string>): Set<string> {
  return new Set(chosen ?? (labels.length > 0 ? [] : everyHost));
}

// reportObjects is the keys the report covers: the choice base plus every host carrying a chosen
// label, each once.
export function reportObjects(hosts: readonly OverviewRow[], labels: readonly string[], base: ReadonlySet<string>): Set<string> {
  const out = new Set(base);
  for (const h of labelled(hosts, labels)) out.add(h.key);
  return out;
}

// ---- The label toolbar (spec 023, revision 2026-11-14) ----

export interface LabelKey {
  key: string;
  values: { value: string; label: string; count: number }[]; // label is "key=value"
}

// labelKeys groups the labels in use on the hosts by key, each with its values and how many hosts
// carry it: one toolbar control per key. Keys and values are sorted; a host with no labels adds
// nothing.
export function labelKeys(hosts: readonly OverviewRow[]): LabelKey[] {
  const keys = new Map<string, Map<string, number>>();
  for (const h of hosts) {
    for (const [k, v] of Object.entries(h.labels ?? {})) {
      const m = keys.get(k) ?? new Map<string, number>();
      m.set(v, (m.get(v) ?? 0) + 1);
      keys.set(k, m);
    }
  }
  return [...keys.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, m]) => ({
      key,
      values: [...m.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([value, count]) => ({ value, label: `${key}=${value}`, count })),
    }));
}

// chosenIn is how many of the chosen labels are of this key (the badge on its control).
export function chosenIn(labels: readonly string[], key: string): number {
  return labels.filter((l) => l.startsWith(key + "=")).length;
}
