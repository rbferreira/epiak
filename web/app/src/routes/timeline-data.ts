// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The events of the overview's timeline, built from the incident list: no other request is needed.
import type { ContainerLine } from "./containersModel";
import type { Outage } from "./outageModel";

export interface IncidentSnapshot {
  id: number;
  root: string;
  root_name: string;
  severity: string;
  state: string;
  reason: string;
  acknowledged_by: string | null;
  acknowledged_at: string | null;
  opened_at: string;
  resolved_at: string | null;
  merged_into: number | null;
  resolution?: string | null; // why it closed: recovered, on_demand, noted… (spec 099)
  // MESSAGES.md, from the server in the reader's language: the situation as a sentence, and how it
  // ended in two sentences. Absent from an older server: the name and the catalog's words stand in.
  title?: string;
  closing?: string;
  closing_tail?: string;
}

// titleOf is what an incident is called: its situation as a sentence, or its name.
export const titleOf = (i: { title?: string; root_name: string }) => i.title || i.root_name;

type Translate = (key: string, opts?: Record<string, unknown>) => string;

// Why an incident closed, in the words of resolution.*: an unknown or missing value reads as a
// recovery, as rows written before a resolution was stored do.
const closings = new Set(["recovered", "on_demand", "disabled", "maintenance", "removed", "no_data", "noted", "merged", "accepted"]);
export function closingKey(resolution: string | null | undefined): string {
  return "resolution." + (resolution && closings.has(resolution) ? resolution : "recovered");
}

// lineName is the linked part of a timeline line (MESSAGES.md): the situation for an opening, the
// closing's first sentence for a closing, the person for someone taking it.
export function lineName(e: TimelineEvent, t?: Translate): string {
  const i = e.incident;
  if (e.kind === "acknowledged") return i.acknowledged_by || (t ? t("timeline24.someone") : "");
  if (e.kind === "resolved" && i.closing) return i.closing;
  return titleOf(i);
}

// afterName is what a timeline line says after its linked part: the opening's reason as a loose
// fact after "·", who took what, and for a closing nothing more (its sentence is the line) unless
// an older server gave no sentence.
export function afterName(e: TimelineEvent, t: Translate): string {
  const i = e.incident;
  switch (e.kind) {
    case "opened":
      return i.reason ? " · " + i.reason : "";
    case "acknowledged":
      return " " + t(i.severity === "info" ? "timeline24.saw" : "timeline24.took", { name: titleOf(i) });
    default:
      return i.closing ? "" : " · " + t(closingKey(i.resolution));
  }
}

// noted says the incident stood for something that happened, closed as noted: it did not "last".
export const noted = (i: Pick<IncidentSnapshot, "resolution">) => i.resolution === "noted";

// stateKey is an incident's state in one word: what came back was resolved, what only informs is a
// notice, and the rest was closed.
export function stateKey(i: { state: string; resolution?: string | null }): string {
  if (i.state !== "resolved") return "incident.state." + i.state;
  if (i.resolution === "noted") return "timeline24.noted";
  return !i.resolution || i.resolution === "recovered" ? "incident.state.resolved" : "incident.state.closed";
}

export type EventKind = "opened" | "acknowledged" | "resolved";

export interface TimelineEvent {
  at: Date;
  kind: EventKind;
  incident: IncidentSnapshot;
}

// lastDay lists the openings, acknowledgements and resolutions that happened since `since`,
// newest first. An incident merged into another is left out: its events belong to the other. The
// closing of something that happened (noted, spec 099) is left out too: its opening said it all.
export function lastDay(incidents: IncidentSnapshot[], since: Date): TimelineEvent[] {
  const out: TimelineEvent[] = [];
  const add = (iso: string | null, kind: EventKind, incident: IncidentSnapshot) => {
    if (!iso) return;
    const at = new Date(iso);
    if (at >= since) out.push({ at, kind, incident });
  };
  for (const i of incidents) {
    if (i.merged_into) continue;
    add(i.opened_at, "opened", i);
    if (i.acknowledged_by) add(i.acknowledged_at, "acknowledged", i);
    if (!noted(i)) add(i.resolved_at, "resolved", i);
  }
  const weight: Record<EventKind, number> = { resolved: 0, acknowledged: 1, opened: 2 };
  return out.sort((a, b) => b.at.getTime() - a.at.getTime() || weight[a.kind] - weight[b.kind]);
}

// duration writes how long something lasted: "45 s", "11 min", "12 h 25 min", "3 d 4 h".
export function duration(from: Date, to: Date): string {
  const s = Math.max(0, Math.round((to.getTime() - from.getTime()) / 1000));
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${d} d ${h % 24} h` : `${d} d`;
}

// A group is the events of one kind that read the same and happened in the same minute: what an
// outage of many parts looks like ("8 × back to normal"), listed once with its members behind it.
export interface TimelineGroup {
  key: string;
  at: Date; // the newest member
  kind: EventKind;
  events: TimelineEvent[]; // newest first, never empty but for an outage
  outage?: Outage; // a possible power cut (spec 119), in place of an incident for each machine
}

// withOutages puts the possible power cuts among the groups, each at the time it began.
export function withOutages(groups: TimelineGroup[], outages: Outage[]): TimelineGroup[] {
  if (outages.length === 0) return groups;
  const own = outages.map((o): TimelineGroup => ({ key: `outage-${o.id}`, at: new Date(o.started_at), kind: "opened", events: [], outage: o }));
  return [...groups, ...own].sort((a, b) => b.at.getTime() - a.at.getTime());
}

const minuteOf = (d: Date) => Math.floor(d.getTime() / 60_000);

// sameLine is what makes two events read the same: the kind, the severity and the name, and for an
// opening the reason too. Acknowledgements are never merged: each is somebody taking something.
// A threshold's incidents ("threshold:<id>/<series>") are one rule over many series, each with its
// own name ("win11 · service Spooler", "win11 · service W32Time"): they group by the rule, and
// their values may differ.
function sameLine(e: TimelineEvent): string | null {
  if (e.kind === "acknowledged") return null;
  const i = e.incident;
  const rule = i.root.startsWith("threshold:") ? i.root.split("/")[0] : "";
  if (rule) return [e.kind, i.severity, rule].join("\u0000");
  return [e.kind, i.severity, i.root_name, e.kind === "opened" ? i.reason : ""].join("\u0000");
}

// groupEvents merges events that read the same inside one minute, even when another line falls
// between them in the list (two incidents opened at the same second sort arbitrarily). The groups
// keep the order of their newest member, so the list is still newest first.
export function groupEvents(events: TimelineEvent[]): TimelineGroup[] {
  const out: TimelineGroup[] = [];
  let minute = NaN;
  let open = new Map<string, TimelineGroup>();
  for (const e of events) {
    const m = minuteOf(e.at);
    if (m !== minute) {
      minute = m;
      open = new Map();
    }
    const line = sameLine(e);
    const into = line === null ? undefined : open.get(line);
    if (into) {
      into.events.push(e);
      continue;
    }
    const g: TimelineGroup = { key: `${e.incident.id}-${e.kind}`, at: e.at, kind: e.kind, events: [e] };
    out.push(g);
    if (line !== null) open.set(line, g);
  }
  return out;
}

// periodEvents is lastDay for a period with an end: the events from `from` to `to`, newest first.
// A period that runs up to now has no end (`to` null): what happened a second ago is in it, however
// the screen rounds its clock.
export function periodEvents(incidents: IncidentSnapshot[], from: Date, to: Date | null): TimelineEvent[] {
  return lastDay(incidents, from).filter((e) => to === null || e.at <= to);
}

export type Side = "left" | "right";

// DaySection is the lines of one calendar day, each with the side of the line it stands on.
export interface DaySection {
  day: string;
  at: Date; // the newest line of the day
  lines: { group: TimelineGroup; side: Side }[];
}

// byDay cuts the groups (newest first) into calendar days, `dayOf` naming the day of a date in the
// reader's time zone, and gives each line its side of the central line: they alternate, starting on
// the right, and keep alternating across the days so the two columns stay balanced.
export function byDay(groups: TimelineGroup[], dayOf: (d: Date) => string): DaySection[] {
  const out: DaySection[] = [];
  groups.forEach((group, n) => {
    const day = dayOf(group.at);
    let section = out[out.length - 1];
    if (!section || section.day !== day) {
      section = { day, at: group.at, lines: [] };
      out.push(section);
    }
    section.lines.push({ group, side: n % 2 === 0 ? "right" : "left" });
  });
  return out;
}

// A device discovery found for the first time (spec 066, issue #125): the second kind of entry of the
// overview's timeline. It is not an incident and nobody is notified.
export interface NewDeviceEntry {
  id: number;
  address: string;
  name?: string;
  mac?: string;
  vendor?: string;
  new_at?: string;
}

export type TimelineEntry =
  | { at: Date; group: TimelineGroup; device?: undefined; containers?: undefined }
  | { at: Date; device: NewDeviceEntry; group?: undefined; containers?: undefined }
  | { at: Date; containers: ContainerLine; group?: undefined; device?: undefined };

// withNewDevices puts the new devices among the incident lines by time, newest first, keeping the
// order of the lines that share a moment: the incidents first.
export function withNewDevices(groups: TimelineGroup[], devices: NewDeviceEntry[], since: Date, containers: ContainerLine[] = []): TimelineEntry[] {
  const out: TimelineEntry[] = groups.map((group) => ({ at: group.at, group }));
  for (const device of devices) {
    if (!device.new_at) continue;
    const at = new Date(device.new_at);
    if (at >= since) out.push({ at, device });
  }
  // Spec 081: what containers did is a third kind, information only, already cut to a few lines.
  for (const line of containers) out.push({ at: line.at, containers: line });
  return out.sort((a, b) => b.at.getTime() - a.at.getTime());
}
