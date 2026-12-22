// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The knowledge base of spec 009, as the API serves it (contracts/rest-api.yaml), and the rules the
// entry form shows before the server checks them again.
import { useQuery } from "@tanstack/react-query";
import { get } from "./client";

export const types = ["resolution", "runbook", "known_issue", "postmortem", "note"] as const;
export type EntryType = (typeof types)[number];
export type Status = "draft" | "confirmed" | "archived";

export interface Entry {
  id: number;
  type: EntryType;
  title: string;
  body: string;
  fields: Record<string, string>;
  subjects: string[];
  incidents: number[];
  status: Status;
  origin: "person" | "mechanical" | "ai";
  model?: string;
  created_by: string;
  created_at: string;
  confirmed_by: string | null;
  confirmed_at: string | null;
  updated_by: string | null;
  updated_at: string;
  version: number;
  expired: boolean;
  subjects_gone?: string[];
  incidents_gone?: number[];
}

export interface Retrieved {
  rank: number;
  reason: "subject" | "label" | "neighbour" | "text";
  via: string;
  entry: Entry;
}

export interface Retrieval {
  entries: Retrieved[];
  last_time: number[];
  draft?: Entry;
}

export interface EntryInput {
  type: EntryType;
  title: string;
  body: string;
  fields: Record<string, string>;
  subjects: string[];
  incidents: number[];
  status?: "draft" | "confirmed";
}

// fieldsOf are each type's own fields, in order (data-model.md).
export const fieldsOf: Record<EntryType, string[]> = {
  resolution: ["symptom", "cause", "fix"],
  runbook: ["when", "steps", "url"],
  known_issue: ["symptom", "workaround", "until"],
  postmortem: ["summary", "impact", "cause", "fix", "follow_ups"],
  note: [],
};

// long fields take several lines.
export const longFields = new Set(["steps", "cause", "fix", "workaround", "summary", "impact", "follow_ups"]);

// missing lists the fields a person still has to fill, in order: the type's required ones, the
// fix to confirm a resolution, steps or a link for a runbook.
export function missing(input: EntryInput, confirming: boolean): string[] {
  const out: string[] = [];
  const has = (k: string) => (input.fields[k] ?? "").trim() !== "";
  if (!input.title.trim()) out.push("title");
  const required: Record<EntryType, string[]> = { resolution: ["symptom"], runbook: ["when"], known_issue: ["symptom"], postmortem: ["summary"], note: [] };
  for (const k of required[input.type]) if (!has(k)) out.push(k);
  if (input.type === "resolution" && confirming && !has("fix")) out.push("fix");
  if (input.type === "runbook" && !has("steps") && !has("url")) out.push("steps");
  if (input.subjects.length === 0) out.push("subjects");
  return out;
}

// gist is the line an entry shows in a list: the fix, the steps' trigger, the symptom, the summary,
// or the start of its text.
export function gist(e: Pick<Entry, "type" | "fields" | "body">): string {
  const f = e.fields;
  const first = (v: string | undefined) => (v ?? "").split("\n")[0]?.trim() ?? "";
  const pick =
    e.type === "resolution" ? f.fix || f.symptom : e.type === "runbook" ? f.when : e.type === "known_issue" ? f.workaround || f.symptom : e.type === "postmortem" ? f.summary : "";
  const line = first(pick) || first(e.body);
  return line.length > 200 ? line.slice(0, 199) + "…" : line;
}

// toInput is what the form edits of an entry, keeping only the fields of its type.
export function toInput(e: Entry): EntryInput {
  return { type: e.type, title: e.title, body: e.body, fields: { ...e.fields }, subjects: [...e.subjects], incidents: [...e.incidents] };
}

// withType changes an input's type and drops the fields the new type does not have, so the server
// does not refuse them as unknown.
export function withType(input: EntryInput, type: EntryType): EntryInput {
  const fields: Record<string, string> = {};
  for (const k of fieldsOf[type]) if (input.fields[k]) fields[k] = input.fields[k];
  return { ...input, type, fields };
}

// subjectParts splits a subject key into its kind and value: "host:web-01" is host and web-01.
export function subjectParts(subject: string): { kind: string; value: string } {
  if (subject === "epiak:any") return { kind: "any", value: "" };
  const i = subject.indexOf(":");
  if (i < 0) return { kind: subject, value: "" };
  return { kind: subject.slice(0, i), value: subject.slice(i + 1) };
}

// subjectLink is the page of a subject, when it has one.
export function subjectLink(subject: string): string | null {
  const { kind, value } = subjectParts(subject);
  if (kind === "host" || kind === "agent") return "/hosts/" + encodeURIComponent(value);
  if (kind === "check") return "/checks/" + value.split("/")[0];
  return null;
}

// proposals are the subjects offered for a new entry from an object page: the object itself, its
// host, the host's labels and its checks.
export function proposals(object: string, host?: { name: string; labels?: Record<string, string> }, checks: { id: number }[] = []): string[] {
  const out: string[] = [object];
  const add = (s: string) => {
    if (!out.includes(s)) out.push(s);
  };
  if (host) {
    add("host:" + host.name);
    for (const [k, v] of Object.entries(host.labels ?? {})) add(`label:${k}=${v}`);
  }
  for (const c of checks) add("check:" + c.id);
  return out;
}

export function useRetrieval(params: { object?: string; incident?: number }) {
  const q = params.incident !== undefined ? `incident=${params.incident}` : `object=${encodeURIComponent(params.object ?? "")}`;
  return useQuery({
    queryKey: ["knowledge", "retrieve", q],
    queryFn: () => get<Retrieval>(`/knowledge/retrieve?${q}`),
    enabled: params.incident !== undefined || !!params.object,
  });
}

export function useSummary(enabled: boolean) {
  return useQuery({ queryKey: ["knowledge", "summary"], queryFn: () => get<{ drafts: number; confirmed: number; archived: number }>("/knowledge/summary"), enabled });
}

type Words = (key: string, opts?: Record<string, unknown>) => string;

// subjectWords is a subject as a person reads it: "web-01", "check 48", "every host with role=db",
// not the key the server keeps ("threshold:1/a210ffee15af6551").
export function subjectWords(t: Words, subject: string): string {
  const { kind, value } = subjectParts(subject);
  switch (kind) {
    case "any":
      return t("knowledge.subject.any");
    case "host":
      return value;
    case "agent":
      return t("knowledge.subject.agent", { name: value });
    case "check":
      return t("knowledge.subject.check", { id: value.split("/")[0] });
    case "label":
      return t("knowledge.subject.label", { label: value });
    case "threshold":
      return t("knowledge.subject.threshold");
    case "epiak":
      return value.startsWith("channel/") ? t("knowledge.subject.channel", { name: value.slice(8) }) : value;
    default:
      return subject;
  }
}

// topic is what a draft is about, for grouping the review queue: the subject's key and a name a
// person knows. A host is its name; a check or a threshold has no name of its own, so it is the
// start of the draft's title ("app-node1/gateway", "@linux_swap_used|app-node3"), which Epiak
// wrote from the object.
export function topic(e: Pick<Entry, "title" | "subjects">): { key: string; name: string } {
  const first = e.subjects[0] ?? "";
  const { kind, value } = subjectParts(first);
  if (kind === "host" || kind === "agent" || kind === "label") return { key: first, name: value };
  const stripped = e.title.replace(/^[^:#]{2,24}#\d+:\s*/, "");
  const cut = stripped.indexOf(": ");
  const name = (cut > 0 ? stripped.slice(0, cut) : stripped).trim();
  return { key: first, name: kind === "epiak" ? value.replace(/^channel\//, "") : name || e.title };
}

export interface Group {
  key: string;
  name: string;
  entries: Entry[];
}

// groupDrafts puts the drafts about the same thing together, oldest first inside each group, the
// group with the oldest draft first.
export function groupDrafts(entries: Entry[]): Group[] {
  const sorted = [...entries].sort((a, b) => a.created_at.localeCompare(b.created_at));
  const groups = new Map<string, Group>();
  for (const e of sorted) {
    const tp = topic(e);
    const g = groups.get(tp.key);
    if (g) g.entries.push(e);
    else groups.set(tp.key, { key: tp.key, name: tp.name, entries: [e] });
  }
  return [...groups.values()];
}
