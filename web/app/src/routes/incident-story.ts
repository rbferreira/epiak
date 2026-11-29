// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The lines of an incident's timeline (DESIGN.md §4): each entry on one line, a notice with the
// channels it went to, and a run of reminders as one line, so an incident open for a day reads in
// a few lines instead of fifty.

export interface StoryEvent {
  id?: number; // the event's row: "event:<id>" is its fact id (spec 090)
  at: string;
  kind: string;
  actor: string;
  detail: Record<string, unknown>;
}

export interface StoryNotice {
  channel: string;
  channel_kind: string;
  event: string;
  state: "pending" | "sent" | "failed" | "held" | "digested"; // held and digested: quiet hours (spec 080)
  created_at: string;
}

export interface StoryLine {
  event: StoryEvent;
  until?: string; // the last of a run of reminders
  count: number; // how many entries the line stands for
  notices: StoryNotice[]; // for a notice: the channels it went to, each once
  names: string[]; // for objects impacted or recovered together: each machine once
}

// A notice is written in the same transaction as its timeline entry; a few seconds of slack
// covers a slow write.
const SLACK_MS = 5000;

// noticesOf finds the deliveries of one notice: the same event, written at the same moment.
export function noticesOf(ev: StoryEvent, all: StoryNotice[]): StoryNotice[] {
  const event = String(ev.detail?.event ?? "opened");
  const at = Date.parse(ev.at);
  return all.filter((n) => n.event === event && Math.abs(Date.parse(n.created_at) - at) <= SLACK_MS);
}

// worse keeps, per channel, the state that matters most: failed, then pending, then held by quiet
// hours, then sent in the digest, then sent.
function merge(into: StoryNotice[], more: StoryNotice[]): StoryNotice[] {
  const rank = { failed: 4, pending: 3, held: 2, digested: 1, sent: 0 } as const;
  const out = [...into];
  for (const n of more) {
    const i = out.findIndex((x) => x.channel === n.channel);
    if (i < 0) out.push(n);
    else if (rank[n.state] > rank[(out[i] as StoryNotice).state]) out[i] = n;
  }
  return out;
}

const isReminder = (e: StoryEvent) => e.kind === "notified" && e.detail?.event === "reminder";
const isImpact = (e: StoryEvent) => e.kind === "impacted" || e.kind === "impact_recovered";
const nameOf = (e: StoryEvent) => String(e.detail?.object ?? "").replace(/^[a-z]+:/, "");

// story turns the timeline into its lines. The engine's own "reminder" entries are left out: the
// notice that follows each says the same, with its channels. Objects impacted or recovered within a
// few seconds are one line naming each machine once (a host and its agent are one), and the
// incident's own object is not among them.
export function story(timeline: StoryEvent[], notices: StoryNotice[], root = ""): StoryLine[] {
  const out: StoryLine[] = [];
  for (const ev of timeline) {
    if (ev.kind === "reminder") continue;
    if (isImpact(ev)) {
      const name = nameOf(ev);
      const last = out[out.length - 1];
      if (last && last.event.kind === ev.kind && Date.parse(ev.at) - Date.parse(last.until ?? last.event.at) <= SLACK_MS) {
        if (name !== root && !last.names.includes(name)) last.names.push(name);
        last.until = ev.at;
        last.count++;
        continue;
      }
      out.push({ event: ev, count: 1, notices: [], names: name === root ? [] : [name] });
      continue;
    }
    const mine = ev.kind === "notified" ? noticesOf(ev, notices) : [];
    const last = out[out.length - 1];
    if (last && isReminder(ev) && isReminder(last.event)) {
      last.count++;
      last.until = ev.at;
      last.notices = merge(last.notices, mine);
      continue;
    }
    out.push({ event: ev, count: 1, notices: merge([], mine), names: [] });
  }
  return out.filter((l) => !isImpact(l.event) || l.names.length > 0);
}

export interface StoryImpact {
  object: string; // host:coolify, agent:coolify, check:7
  name: string;
  since: string;
  recovered_at: string | null;
}

export interface Affected {
  name: string;
  since: string;
  recovered: boolean;
}

// affected lists the machines an incident reached, once each: a host and its agent are one
// machine, and the incident's own object is not among what it affects.
export function affected(impacts: StoryImpact[], root: string): Affected[] {
  const byName = new Map<string, Affected>();
  for (const i of impacts) {
    if (i.name === root) continue;
    const cur = byName.get(i.name);
    if (!cur) {
      byName.set(i.name, { name: i.name, since: i.since, recovered: !!i.recovered_at });
      continue;
    }
    if (i.since < cur.since) cur.since = i.since;
    cur.recovered = cur.recovered && !!i.recovered_at;
  }
  return [...byName.values()].sort((a, b) => Number(a.recovered) - Number(b.recovered) || a.name.localeCompare(b.name));
}
