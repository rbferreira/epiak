// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Services section of a host's page (spec 118): what the server keeps of the host's services,
// worded for the reader, and the views of the list. Which services are left out is the server's;
// nothing is inferred here.
import type { TFunction } from "i18next";
import { ageText } from "./hostHealthModel";

export interface HostService {
  unit: string; // "backup.service" under systemd, "nginx" under OpenRC
  state: string; // as the init system says it; "" when unknown or not in the report
  scheduled: boolean;
  reported: boolean; // in the last report; false for one left out that the report no longer has
  watched: boolean;
  unwatched_by?: string;
  unwatched_at?: string;
  incident?: number; // the open incident of its failure
}

export interface ServicesAnswer {
  has_report: boolean;
  received_at?: string;
  omitted: number;
  services: HostService[];
}

export type ServiceView = "all" | "failed" | "scheduled" | "unwatched";
export const VIEWS: readonly ServiceView[] = ["all", "failed", "scheduled", "unwatched"];

// FOLD is how many rows show before "Show all": a host has a hundred services or more.
export const FOLD = 30;

// serviceName is what a person calls a unit: "backup", not "backup.service".
export function serviceName(unit: string): string {
  return unit.endsWith(".service") ? unit.slice(0, -".service".length) : unit;
}

const failed = (s: HostService) => s.reported && s.state === "failed";

export function inView(s: HostService, v: ServiceView): boolean {
  switch (v) {
    case "failed":
      return failed(s);
    case "scheduled":
      return s.scheduled;
    case "unwatched":
      return !s.watched;
  }
  return true;
}

export function viewCounts(list: HostService[]): Record<ServiceView, number> {
  const out = { all: 0, failed: 0, scheduled: 0, unwatched: 0 };
  for (const s of list) for (const v of VIEWS) if (inView(s, v)) out[v]++;
  return out;
}

// needsSomeone: a failed service that is still monitored. Only that takes a colour.
export function needsSomeone(s: HostService): boolean {
  return failed(s) && s.watched;
}

// openingView is the view that needs someone when there is one (DESIGN.md §4, "Open on the
// question"), else everything.
export function openingView(list: HostService[]): ServiceView {
  return list.some(needsSomeone) ? "failed" : "all";
}

// shown is the rows of a view, or, while something is searched, every service whose name has it.
export function shown(list: HostService[], view: ServiceView, search: string): HostService[] {
  const q = search.trim().toLowerCase();
  if (q) return list.filter((s) => s.unit.toLowerCase().includes(q));
  return list.filter((s) => inView(s, view));
}

const known = new Set(["active", "inactive", "failed", "activating", "deactivating", "reloading"]);

// stateText is a service's state in words.
export function stateText(s: HostService, t: TFunction): string {
  if (!s.reported) return t("services.gone");
  if (known.has(s.state)) return t("services.state_" + s.state);
  return s.state || t("services.state_unknown");
}

// facts is the muted line under a service's name: its state, and who left it out and when.
export function facts(s: HostService, t: TFunction, now: number): string {
  // A failed service's row carries the mark "Failed": the state is said once.
  const parts = s.reported && s.state === "failed" ? [] : [stateText(s, t)];
  if (!s.watched && s.unwatched_at) {
    const age = ageText((now - Date.parse(s.unwatched_at)) / 1000, t);
    parts.push(s.unwatched_by ? t("services.unwatched_by", { who: s.unwatched_by, age }) : t("services.unwatched_at", { age }));
  }
  return parts.join(" · ");
}

// summary is the line above the list (FR-013): how many, how old the report is, and how many the
// agent left out of it.
export function summary(a: ServicesAnswer, t: TFunction, now: number): string {
  if (!a.has_report || !a.received_at) return "";
  const age = ageText((now - Date.parse(a.received_at)) / 1000, t);
  const reported = a.services.filter((s) => s.reported).length;
  const line = t("services.summary", { count: reported, age });
  return a.omitted > 0 ? `${line} · ${t("services.omitted", { count: a.omitted })}` : line;
}

// serviceOfIncident is the host and the unit of an incident of a failed service or scheduled task,
// from its object's name ("@linux_unit_failed|nas1|backup.service"); null for any other incident.
export function serviceOfIncident(rootName: string): { host: string; unit: string; task: boolean } | null {
  const m = /^@linux_(unit|task)_failed\|([^|]+)\|([^|]+)$/.exec(rootName);
  return m ? { host: m[2] ?? "", unit: m[3] ?? "", task: m[1] === "task" } : null;
}
