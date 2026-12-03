// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 090: the model's cited answer on the incident page. Every claim rests on facts of the
// context document; the page shows each fact in Epiak's words, linked to where it lives.

export interface Fact {
  id: string;
  kind: "incident" | "event" | "host_event" | "object" | "impact" | "audit" | "chart" | "knowledge" | string;
  at: string | null;
  text: string;
}

export interface Claim {
  text: string;
  facts: Fact[];
}

export interface ModelAnswer {
  summary: string;
  check_first?: string | null;
  confidence: "high" | "medium" | "low";
  claims: Claim[];
  dropped: number;
  structured: boolean;
  model: string;
  at: string;
}

// objectPath is the screen of an object key, when it has one.
export function objectPath(key: string): string | null {
  if (key.startsWith("host:")) return "/hosts/" + encodeURIComponent(key.slice(5));
  if (key.startsWith("check:")) return "/checks/" + key.slice(6);
  if (key.startsWith("agent:")) return "/hosts/" + encodeURIComponent(key.slice(6));
  return null;
}

// factLink is where a fact lives: an incident, the audit log (for those who may read it), the host
// whose chart moved, a knowledge entry, an object's screen, or the event on this page's timeline.
export function factLink(id: string, admin: boolean): string | null {
  const at = id.indexOf(":");
  if (at <= 0) return null;
  const kind = id.slice(0, at);
  const rest = id.slice(at + 1);
  switch (kind) {
    case "incident":
      return /^\d+$/.test(rest) ? "/incidents/" + rest : null;
    case "audit":
      return admin ? "/settings/audit" : null;
    case "chart": {
      const slash = rest.indexOf("/");
      return slash > 0 ? "/hosts/" + encodeURIComponent(rest.slice(0, slash)) : null;
    }
    case "knowledge":
      return /^\d+$/.test(rest) ? "/knowledge/" + rest : null;
    case "object":
    case "impact":
      return objectPath(rest);
    case "event":
      return /^\d+$/.test(rest) ? "#event-" + rest : null;
    case "host_event": {
      // "<host>/<id>": a reboot, an OOM kill or a container event; the host's page has it on its charts.
      const slash = rest.lastIndexOf("/");
      return slash > 0 ? "/hosts/" + encodeURIComponent(rest.slice(0, slash)) : null;
    }
  }
  return null;
}

// factWords is a fact as the reader should read it: a rule candidate in the reader's own language
// when the page has it, the stored words otherwise. Never the model's words.
export function factWords(f: Fact, candidates: { ref: string; text: string }[]): string {
  const c = candidates.find((x) => x.ref === f.id);
  return c ? c.text : f.text;
}

// answerNotes are the lines under the model's answer that qualify it, as catalog keys.
export function answerNotes(a: ModelAnswer): { key: string; count?: number }[] {
  const out: { key: string; count?: number }[] = [];
  if (!a.structured) out.push({ key: "cause.unstructured" });
  else if (a.claims.length === 0) out.push({ key: "cause.no_claims" });
  if (a.dropped > 0) out.push({ key: "cause.dropped", count: a.dropped });
  return out;
}

// reasoningCounts returns how many claims and how many cited facts sit inside the folded reasoning
// block (spec 105, US3.3).
export function reasoningCounts(claims: readonly Claim[]): { claims: number; facts: number } {
  let facts = 0;
  for (const c of claims) facts += c.facts.length;
  return { claims: claims.length, facts };
}

// checkFirstText trims the optional check_first field, returning null when absent or blank (spec 105, US3.2).
export function checkFirstText(a: Pick<ModelAnswer, "check_first">): string | null {
  const text = (a.check_first ?? "").trim();
  return text ? text : null;
}

// formatClaimIndex numbers each claim as "01", "02", ... for clean tabular alignment.
export function formatClaimIndex(index: number): string {
  return String(index + 1).padStart(2, "0");
}
