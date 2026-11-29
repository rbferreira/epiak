// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The logic behind Settings › Routing (spec 060): what the API sends, the draft the form edits, and
// the body it saves.
export const severities = ["critical", "high", "medium", "info"] as const;

// 0 is Sunday, as the API counts; the catalog's weekday.* keys.
export const weekdayKeys = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"] as const;

export interface Member {
  user?: string;
  channels: string[];
}

export interface Schedule {
  name: string;
  timezone: string;
  weekday: number;
  handover: string;
  starts_on: string;
  members: Member[];
}

export interface Rule {
  severities: string[];
  labels: Record<string, string>;
  channels: string[];
  on_call: string[];
}

export interface Routing {
  rules: Rule[];
  schedules: Schedule[];
}

export interface Shift {
  member: Member;
  start: string;
  end: string;
}

export interface OnCall {
  schedule: string;
  now: Shift | null;
  next: Shift | null;
}

export interface RoutingView extends Routing {
  on_call: OnCall[];
}

// A rule as the form holds it: the labels are the text being typed.
export interface RuleDraft extends Omit<Rule, "labels"> {
  labels: string;
}

export interface Draft {
  rules: RuleDraft[];
  schedules: Schedule[];
}

// parseLabels reads "env=prod, tier" into {env: "prod", tier: ""}: a bare key means the label exists.
export function parseLabels(text: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const part of text.split(/[,\n]/)) {
    const p = part.trim();
    if (p === "") continue;
    const i = p.indexOf("=");
    if (i < 0) out[p] = "";
    else out[p.slice(0, i).trim()] = p.slice(i + 1).trim();
  }
  return out;
}

export function formatLabels(labels: Record<string, string>): string {
  return Object.entries(labels)
    .map(([k, v]) => (v === "" ? k : `${k}=${v}`))
    .join(", ");
}

export function toDraft(r: Routing): Draft {
  return {
    rules: r.rules.map((x) => ({ ...x, labels: formatLabels(x.labels) })),
    schedules: r.schedules.map((s) => ({ ...s, members: s.members.map((m) => ({ ...m })) })),
  };
}

// toBody is what PUT /routing takes. A member with no user sends none.
export function toBody(d: Draft): Routing {
  return {
    rules: d.rules.map((x) => ({ severities: x.severities, labels: parseLabels(x.labels), channels: x.channels, on_call: x.on_call })),
    schedules: d.schedules.map((s) => ({
      ...s,
      members: s.members.map((m) => (m.user ? { user: m.user, channels: m.channels } : { channels: m.channels })),
    })),
  };
}

// move swaps the item at i with its neighbour; out of range, nothing moves.
export function move<T>(list: T[], i: number, delta: -1 | 1): T[] {
  const j = i + delta;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j] as T, out[i] as T];
  return out;
}

// toggle adds the value to the list, or takes it out when it is there.
export function toggle(list: string[], v: string): string[] {
  return list.includes(v) ? list.filter((x) => x !== v) : [...list, v];
}

export const blankRule = (): RuleDraft => ({ severities: [], labels: "", channels: [], on_call: [] });

export const blankSchedule = (name: string, timezone: string): Schedule => ({
  name,
  timezone,
  weekday: 1,
  handover: "09:00",
  starts_on: "",
  members: [{ channels: [] }],
});

// renameSchedule keeps the rules that use a schedule pointing at it when it is renamed.
export function renameSchedule(d: Draft, i: number, name: string): Draft {
  const old = d.schedules[i]?.name ?? "";
  return {
    schedules: d.schedules.map((s, j) => (j === i ? { ...s, name } : s)),
    rules: d.rules.map((r) => ({ ...r, on_call: r.on_call.map((n) => (n === old ? name : n)) })),
  };
}

// removeSchedule drops a schedule and what the rules said about it.
export function removeSchedule(d: Draft, i: number): Draft {
  const old = d.schedules[i]?.name ?? "";
  return {
    schedules: d.schedules.filter((_, j) => j !== i),
    rules: d.rules.map((r) => ({ ...r, on_call: r.on_call.filter((n) => n !== old) })),
  };
}

export const memberLabel = (m: Member): string => m.user || m.channels[0] || "";
