// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The knowledge screen as a list of things (spec 084): its views, the groups of each, and what a
// row says, apart from the screen so they can be tested.
import { groupDrafts, types, type Entry, type Status } from "../api/knowledge";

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
