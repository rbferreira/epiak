// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Grouping and featured-entry logic for the "What we know" panel (spec 105, US4), kept apart from
// the component so it can be tested without a browser.
import type { Entry, Retrieval, Retrieved } from "../api/knowledge";

export interface TargetInfo {
  kind: "host" | "check" | "other";
  name: string | null;
}

// targetOf extracts the readable host name or target kind from an object key ("host:web1",
// "agent:web1", "check:42").
export function targetOf(object: string): TargetInfo {
  if (object.startsWith("host:")) return { kind: "host", name: object.slice(5) || null };
  if (object.startsWith("agent:")) return { kind: "host", name: object.slice(6) || null };
  if (object.startsWith("check:")) return { kind: "check", name: null };
  return { kind: "other", name: null };
}

// webUrl is the address when it is an http or https one with a host, else null: a runbook's link
// is only ever a link to the web (the server refuses the rest; this is the second line).
export function webUrl(value: string | undefined): string | null {
  try {
    const u = new URL(value ?? "");
    return (u.protocol === "http:" || u.protocol === "https:") && u.hostname !== "" ? u.href : null;
  } catch {
    return null;
  }
}

export type SectionGroupKind = "direct" | "related" | "similar";

export interface SectionGroup {
  key: string;
  kind: SectionGroupKind;
  reason?: "label" | "neighbour";
  via?: string;
  entries: Retrieved[];
}

export interface OrganizedKnowledge {
  featured: { item: Retrieved; sameObject: boolean } | null;
  runbook: Entry | null;
  groups: SectionGroup[];
}

// readableVia strips the internal object/label prefix ("host:pve1" -> "pve1", "label:role=db" -> "role=db")
// so group headings read as plain words instead of key:value code.
export function readableVia(via: string): string {
  if (via.startsWith("host:")) return via.slice(5);
  if (via.startsWith("agent:")) return via.slice(6);
  if (via.startsWith("label:")) return via.slice(6);
  return via;
}

function matchesObject(item: Retrieved, object: string): boolean {
  if (item.reason === "subject") return true;
  if (item.entry.subjects.includes(object)) return true;
  if (object.startsWith("agent:")) return item.entry.subjects.includes("host:" + object.slice(6));
  if (object.startsWith("host:")) return item.entry.subjects.includes("agent:" + object.slice(5));
  return false;
}

// organizeRetrieval splits retrieved entries into:
// - the featured "Last time" entry (excluded from the groups below so it is never repeated),
// - the runbook shortcut (also excluded from the groups below so it is never repeated),
// - named groups: direct matches for this host/target, one group per shared label/neighbour reason,
//   and word matches; empty groups are omitted (spec 105, US4).
export function organizeRetrieval(r: Retrieval | undefined, object: string): OrganizedKnowledge {
  if (!r) return { featured: null, runbook: null, groups: [] };
  const byId = new Map(r.entries.map((item) => [item.entry.id, item]));
  const lastItem = (r.last_time ?? []).map((id) => byId.get(id)).find((x): x is Retrieved => !!x) ?? null;
  const featured = lastItem ? { item: lastItem, sameObject: matchesObject(lastItem, object) } : null;
  const featuredId = featured?.item.entry.id ?? null;
  const runbook = r.entries.find((e) => e.entry.type === "runbook" && e.entry.id !== featuredId)?.entry ?? null;
  const runbookId = runbook?.id ?? null;

  const direct: Retrieved[] = [];
  const relatedByKey = new Map<string, { reason: "label" | "neighbour"; via: string; entries: Retrieved[] }>();
  const similar: Retrieved[] = [];

  for (const item of r.entries) {
    if (featuredId !== null && item.entry.id === featuredId) continue;
    if (runbookId !== null && item.entry.id === runbookId) continue;
    if (item.reason === "subject") {
      direct.push(item);
    } else if (item.reason === "text") {
      similar.push(item);
    } else {
      const key = `${item.reason}:${item.via}`;
      const bucket = relatedByKey.get(key);
      if (bucket) bucket.entries.push(item);
      else relatedByKey.set(key, { reason: item.reason, via: item.via, entries: [item] });
    }
  }

  const groups: SectionGroup[] = [];
  if (direct.length > 0) groups.push({ key: "direct", kind: "direct", entries: direct });
  for (const [key, bucket] of relatedByKey) {
    groups.push({
      key: `related:${key}`,
      kind: "related",
      reason: bucket.reason,
      via: readableVia(bucket.via),
      entries: bucket.entries,
    });
  }
  if (similar.length > 0) groups.push({ key: "similar", kind: "similar", entries: similar });

  return { featured, runbook, groups };
}
