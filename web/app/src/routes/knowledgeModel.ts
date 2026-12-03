// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The knowledge screen as a list of things (spec 084): its views, the groups of each, and what a
// row says, apart from the screen so they can be tested.
import { groupDrafts, types, type Entry, type EntryType, type Status } from "../api/knowledge";
import type { MarkTone } from "../components/Mark";

// The views, kept in the address as ?view=: the drafts waiting for a person, the library (what is
// confirmed) and everything, archived entries included.
export const knowledgeViews = ["drafts", "library", "all"] as const;
export type KnowledgeView = (typeof knowledgeViews)[number];

export const isKnowledgeView = (v: string | null): v is KnowledgeView => knowledgeViews.some((x) => x === v);

export interface Summary {
  drafts: number;
  confirmed: number;
  archived: number;
}

export function viewCounts(s: Summary): Record<KnowledgeView, number> {
  return { drafts: s.drafts, library: s.confirmed, all: s.drafts + s.confirmed + s.archived };
}

// openOn is the view without one chosen: the drafts while a person has any to review, the library
// otherwise, and everything when even the library is empty.
export function openOn(s: Summary): KnowledgeView {
  if (s.drafts > 0) return "drafts";
  return s.confirmed > 0 ? "library" : "all";
}

// The status the API is asked for.
export const statusOf = (v: KnowledgeView): Status | "all" => (v === "drafts" ? "draft" : v === "library" ? "confirmed" : "all");

export type GroupKind = "topic" | "type" | "status";

export interface ListGroup {
  key: string;
  kind: GroupKind;
  name: string; // a topic's own name; for the other kinds, the key to translate
  entries: Entry[];
}

const statusOrder: Status[] = ["draft", "confirmed", "archived"];

// groupsFor puts the entries under the headings of the view, in a fixed order: drafts by what they
// are about (oldest first, as the queue was), the library by kind, all by status.
export function groupsFor(view: KnowledgeView, entries: Entry[]): ListGroup[] {
  if (view === "drafts") return groupDrafts(entries).map((g) => ({ key: g.key, kind: "topic", name: g.name, entries: g.entries }));
  const keys: string[] = view === "library" ? [...types] : statusOrder;
  const kind: GroupKind = view === "library" ? "type" : "status";
  const of = (e: Entry): string => (view === "library" ? e.type : e.status);
  return keys
    .map((k) => ({ key: k, kind, name: k, entries: entries.filter((e) => of(e) === k) }))
    .filter((g) => g.entries.length > 0);
}

// When a row was last touched: a draft when it was written, an entry when it was confirmed, an
// archived one when it was archived.
export function whenOf(e: Pick<Entry, "status" | "created_at" | "confirmed_at" | "updated_at">): string {
  if (e.status === "draft") return e.created_at;
  if (e.status === "archived") return e.updated_at;
  return e.confirmed_at ?? e.updated_at;
}

// Who wrote it, as the row says it: a person by name, the model, or Epiak by itself.
export type Author = { kind: "person"; who: string } | { kind: "ai"; model: string } | { kind: "mechanical" };

export function authorOf(e: Pick<Entry, "origin" | "model" | "created_by" | "confirmed_by" | "status">): Author {
  if (e.origin === "ai") return { kind: "ai", model: e.model ?? "" };
  if (e.origin === "mechanical") return { kind: "mechanical" };
  return { kind: "person", who: e.created_by };
}

// about is what an entry applies to, cut to `max` names with how many more there are.
export function about(subjects: readonly string[], words: (subject: string) => string, max = 2): { shown: string[]; more: number } {
  const names = [...new Set(subjects.map(words))];
  return { shown: names.slice(0, max), more: Math.max(0, names.length - max) };
}


// toggle returns the selection with one id flipped.
export function toggle(picked: ReadonlySet<number>, id: number): Set<number> {
  const next = new Set(picked);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  return next;
}

// pickAll selects every draft in the list, or none when they all are already.
export function pickAll(picked: ReadonlySet<number>, ids: readonly number[]): Set<number> {
  return ids.length > 0 && ids.every((id) => picked.has(id)) ? new Set() : new Set(ids);
}

// stripGroupName removes the group's object name from an entry title when the title repeats it at
// the start ("web1: High load") or end ("Incident #153: web1"), keeping the original title if
// nothing meaningful would remain (spec 105, US1.1).
export function stripGroupName(title: string, groupName: string): string {
  const cleanTitle = title.trim();
  const cleanName = groupName.trim();
  if (!cleanTitle || !cleanName) return title;
  const lowerTitle = cleanTitle.toLowerCase();
  const lowerName = cleanName.toLowerCase();
  if (lowerTitle.startsWith(lowerName)) {
    const after = cleanTitle.slice(cleanName.length);
    const sep = /^\s*[:—–\-·]\s+/.exec(after);
    if (sep) {
      const rest = after.slice(sep[0].length).trim();
      if (rest) return rest;
    }
  }
  if (lowerTitle.endsWith(lowerName)) {
    const before = cleanTitle.slice(0, cleanTitle.length - cleanName.length);
    const sep = /\s*[:—–\-·]\s+$/.exec(before);
    if (sep) {
      const rest = before.slice(0, before.length - sep[0].length).trim();
      if (rest) return rest;
    }
  }
  return title;
}

export type GroupItem =
  | { kind: "entry"; entry: Entry }
  | {
      kind: "run";
      key: string;
      type: EntryType;
      status: Status;
      entries: Entry[];
      newestAt: string;
      range: { from: number; to: number } | null;
    };

function incidentNumberOf(e: Pick<Entry, "incidents" | "title">): number | null {
  const first = e.incidents[0];
  if (first !== undefined) return first;
  const m = /#(\d+)\b/.exec(e.title);
  return m?.[1] ? Number(m[1]) : null;
}

// foldRuns folds three or more consecutive entries with the same kind and status into one summary
// item carrying their incident range (when present) and the newest entry's timestamp (spec 105, US1.3).
export function foldRuns(entries: readonly Entry[], minRun = 3): GroupItem[] {
  const out: GroupItem[] = [];
  let i = 0;
  while (i < entries.length) {
    const start = entries[i];
    if (!start) break;
    let end = i + 1;
    while (end < entries.length) {
      const next = entries[end];
      if (!next || next.type !== start.type || next.status !== start.status) break;
      end++;
    }
    const span = end - i;
    if (span >= minRun) {
      const slice = entries.slice(i, end);
      let newestAt = whenOf(start);
      let newestMs = Date.parse(newestAt);
      const nums: number[] = [];
      for (const e of slice) {
        const at = whenOf(e);
        const ms = Date.parse(at);
        if (Number.isFinite(ms) && (!Number.isFinite(newestMs) || ms > newestMs)) {
          newestMs = ms;
          newestAt = at;
        } else if (!Number.isFinite(newestMs) && at > newestAt) {
          newestAt = at;
        }
        const n = incidentNumberOf(e);
        if (n !== null) nums.push(n);
      }
      const range =
        nums.length >= 2
          ? (() => {
              const from = Math.min(...nums);
              const to = Math.max(...nums);
              return from < to ? { from, to } : null;
            })()
          : null;
      out.push({
        kind: "run",
        key: `${start.type}:${start.status}:${start.id}:${span}`,
        type: start.type,
        status: start.status,
        entries: slice,
        newestAt,
        range,
      });
    } else {
      for (let j = i; j < end; j++) {
        const e = entries[j];
        if (e) out.push({ kind: "entry", entry: e });
      }
    }
    i = end;
  }
  return out;
}

// isPersonKind marks kinds written by a person (or team guidance) that carry a coloured label,
// separating them from automatic incident reports (spec 105, US1.4).
export function isPersonKind(type: EntryType): boolean {
  return type !== "postmortem";
}

// kindTone maps a knowledge entry kind to its mark tone (DESIGN.md §4, "Mark").
export function kindTone(kind: string): MarkTone {
  switch (kind) {
    case "resolution":
      return "s6";
    case "note":
      return "s1";
    case "runbook":
      return "s4";
    case "known_issue":
      return "s2";
    default:
      return "plain";
  }
}

// groupDraftCount returns how many drafts sit in a group, for its header badge.
export function groupDraftCount(entries: readonly Pick<Entry, "status">[]): number {
  let n = 0;
  for (const e of entries) if (e.status === "draft") n++;
  return n;
}

// groupUniformState returns the shared status when every entry in a group is in the same state,
// or null when the group mixes states (or is empty). Used so the state word sits in the group's
// header instead of repeating on every row (DESIGN.md §4, "Mark what differs, say once what repeats").
export function groupUniformState(entries: readonly Pick<Entry, "status">[]): Status | null {
  const first = entries[0]?.status;
  if (!first) return null;
  for (const e of entries) if (e.status !== first) return null;
  return first;
}
