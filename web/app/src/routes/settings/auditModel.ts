// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { TFunction } from "i18next";

// The audit screen's model (spec 079): its views, the requests, the days, and each entry in words.

export interface Entry {
  id: number;
  at: string;
  actor_kind: string;
  actor_name: string;
  action: string;
  object?: string;
  detail?: Record<string, unknown>;
  source?: string;
}

export interface Counts {
  people: number;
  epiak: number;
  sign_ins: number;
  failed_sign_ins: number;
  all: number;
}

export const auditViews = ["people", "epiak", "sign_ins", "all"] as const;
export type AuditView = (typeof auditViews)[number];

export const periods = [1, 7, 30, 365];

// fold is a text to compare: lower case, without accents.
const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

// matchingActions are the action codes whose words contain the search, so "manutenção" finds
// maintenance.create; under two letters, none.
export function matchingActions(q: string, words: Record<string, string>): string[] {
  const f = fold(q.trim());
  if (f.length < 2) return [];
  return Object.entries(words)
    .filter(([, w]) => fold(w).includes(f))
    .map(([code]) => code)
    .sort();
}

function filters(q: string, actions: string[], days: number, now: Date): URLSearchParams {
  const p = new URLSearchParams({ since: new Date(now.getTime() - days * 86_400_000).toISOString() });
  if (q.trim()) {
    p.set("q", q.trim());
    if (actions.length > 0) p.set("q_actions", actions.join(","));
  }
  return p;
}

// auditQuery is the API's request for a view: the period, the search, newest first.
export function auditQuery(view: AuditView, q: string, actions: string[], days: number, limit: number, now: Date): string {
  const p = filters(q, actions, days, now);
  if (view !== "all") p.set("view", view);
  p.set("limit", String(limit));
  return "/audit?" + p.toString();
}

// countsQuery is the request for the counters, with the same period and search.
export function countsQuery(q: string, actions: string[], days: number, now: Date): string {
  return "/audit/counts?" + filters(q, actions, days, now).toString();
}

// dayOf is the calendar day of an instant where the reader is: "2026-11-27".
export function dayOf(iso: string | Date, timeZone?: string): string {
  return new Intl.DateTimeFormat("en-CA", { year: "numeric", month: "2-digit", day: "2-digit", timeZone }).format(new Date(iso));
}

export interface Day {
  day: string;
  entries: Entry[];
}

// byDay groups entries, newest first, by the day they happened.
export function byDay(entries: readonly Entry[], timeZone?: string): Day[] {
  const out: Day[] = [];
  for (const e of entries) {
    const d = dayOf(e.at, timeZone);
    const last = out[out.length - 1];
    if (last && last.day === d) last.entries.push(e);
    else out.push({ day: d, entries: [e] });
  }
  return out;
}

// dayTitle is a day's heading: "Today", "Yesterday", or the weekday and date.
export function dayTitle(day: string, now: Date, lang: string, t: TFunction, timeZone?: string): string {
  if (day === dayOf(now, timeZone)) return t("audit.today");
  if (day === dayOf(new Date(now.getTime() - 86_400_000), timeZone)) return t("audit.yesterday");
  // Noon UTC of that day, written in UTC: the same day whatever the zone.
  const at = new Date(day + "T12:00:00Z");
  return new Intl.DateTimeFormat(lang, { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" }).format(at);
}

// clock is the time of day an entry happened: "14:32".
export function clock(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(new Date(iso));
}

export const isSignin = (action: string) => action === "login" || action === "login.failed" || action === "logout";

// actorWords is who did it, in words: a person or token as recorded, and Epiak's own parts by name.
export function actorWords(e: Entry, t: TFunction): string {
  const n = e.actor_name;
  if (e.actor_kind !== "system") return n;
  if (n === "" || n === "epiak") return t("audit.system");
  if (n.endsWith(" (Telegram)")) return n;
  const [kind, ...rest] = n.split(":");
  const name = rest.join(":");
  if (name && ["agent", "proxmox", "coolify", "plugin", "panel"].includes(kind ?? "")) return t("audit.by." + kind, { name });
  return t("audit.by." + n.replace(/\W+/g, "_").toLowerCase(), { defaultValue: n });
}

// objectRef is what an entry is about: its kind, its name and, for a host, a check, an incident or
// a knowledge entry, a link to it. A check, an incident and an entry are named by their number.
export function objectRef(object: string | undefined): { kind: string; name: string; to?: string } | null {
  if (!object) return null;
  const m = /^([a-z_]+):(.+)$/.exec(object);
  if (!m) return { kind: "", name: object };
  const kind = m[1] ?? "";
  const id = m[2] ?? "";
  switch (kind) {
    case "host":
      // A move carries where from and to after the name: "ac-pro: ap-lobby → sw-us8".
      return { kind, name: id, to: `/hosts/${encodeURIComponent(id.split(": ")[0] ?? id)}` };
    case "check":
      return { kind, name: id, to: `/checks/${encodeURIComponent(id)}` };
    case "incident":
      return { kind, name: id, to: `/incidents/${encodeURIComponent(id)}` };
    case "knowledge":
      return { kind, name: id, to: `/knowledge/${encodeURIComponent(id)}` };
  }
  return { kind, name: id };
}

const WATCH_KINDS = ["check_passes", "metric_below", "metric_above"];

const shortTime = (iso: string, lang: string, timeZone?: string) =>
  new Intl.DateTimeFormat(lang, { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }).format(new Date(iso));

// detailWords is an entry's detail as words, one fact each, instead of its JSON: the fields that
// changed, a rename's from and to, a scan's range, and the rest as "name value".
export function detailWords(e: Entry, t: TFunction, lang: string, timeZone?: string): string[] {
  const d = e.detail ?? {};
  const out: string[] = [];
  const said = new Set<string>();
  const say = (k: string, s: string) => {
    said.add(k);
    if (s) out.push(s);
  };
  const str = (v: unknown) => (Array.isArray(v) ? v.map(String).join(", ") : String(v));
  if (typeof d.from === "string" && typeof d.to === "string") {
    say("from", t("audit.d.from_to", { from: d.from, to: d.to }));
    said.add("to");
  }
  // A fix watch says what it waits for, in words, instead of its fields.
  if (e.action.startsWith("incident.watch_") && typeof d.kind === "string" && WATCH_KINDS.includes(d.kind)) {
    const ref = objectRef(typeof d.target === "string" ? d.target : "");
    const name = ref?.kind === "check" ? t("audit.o.check", { id: ref.name }) : (ref?.name ?? "");
    say("kind", t("audit.d.watch_" + d.kind, { name, times: Number(d.times ?? 0), value: str(d.value ?? "") }));
    for (const k of ["target", "times", "value", "minutes"]) said.add(k);
    say("source", d.source === "model" ? t("audit.d.watch_by_model") : "");
  }
  for (const [k, v] of Object.entries(d)) {
    if (said.has(k) || v === null || v === undefined || v === "") continue;
    switch (k) {
      case "id":
      case "auto":
      case "reasons":
        said.add(k);
        break;
      case "fields":
        say(k, Array.isArray(v) && v.length > 0 ? t("audit.d.fields", { list: str(v) }) : "");
        break;
      case "name":
      case "cidr":
      case "url":
      case "object":
      case "color":
        say(k, str(v));
        break;
      case "incident":
        say(k, t("audit.d.incident", { id: str(v) }));
        break;
      case "model":
      case "source":
        say(k, t("audit.d.model", { model: str(v) }));
        break;
      case "trigger":
      case "reason":
      case "verdict":
      case "scope":
      case "origin":
      case "status":
        say(k, t(`audit.d.${k}_${str(v)}`, { defaultValue: str(v) }));
        break;
      case "kind":
      case "type":
        say(k, str(v));
        break;
      case "enabled":
        say(k, t(v ? "audit.d.on" : "audit.d.off"));
        break;
      case "bulk":
        say(k, v ? t("audit.d.bulk") : "");
        break;
      case "official":
        say(k, v ? "" : t("audit.d.unofficial"));
        break;
      case "key_changed":
        say(k, v ? t("audit.d.key_changed") : "");
        break;
      case "schedule":
        say(k, v ? t("audit.d.scheduled") : "");
        break;
      case "agents":
      case "held":
      case "incidents":
      case "count":
        say(k, t("audit.d." + k, { count: Number(v) }));
        break;
      case "expires_at":
        say(k, typeof v === "string" ? t("audit.d.expires", { when: shortTime(v, lang, timeZone) }) : "");
        break;
      case "sha256":
        say(k, "sha256 " + str(v).slice(0, 12));
        break;
      case "with":
        say(k, t("audit.d.with", { name: str(v) }));
        break;
      default:
        if (typeof v === "object" && !Array.isArray(v)) said.add(k);
        else if (typeof v === "boolean") say(k, v ? k : "");
        else say(k, `${k} ${str(v)}`);
    }
  }
  return out;
}
