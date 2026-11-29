// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 051: an entry of depends_on is a reference to any object: a bare name is a host,
// "check:<id>" a check and "target:<name>" a target.

export interface Candidate {
  ref: string;
  kind: "host" | "check" | "target";
  label: string;
}

/** The id of the check a reference points to, or null for another kind. */
export function checkIdOf(ref: string): number | null {
  const m = /^check:(\d+)$/.exec(ref);
  return m ? Number(m[1]) : null;
}

/** The text a candidate is typed and shown as; a target says what it is, as its name may be a host's. */
export function optionText(c: Candidate): string {
  return c.kind === "target" ? `target:${c.label}` : c.label;
}

/** The candidate that the typed text names exactly, if any. */
export function pick(options: Candidate[], typed: string): Candidate | undefined {
  const text = typed.trim();
  return options.find((c) => optionText(c) === text);
}

/** Where a reference's page is, or null (a target has no page of its own). */
export function refPath(ref: string): string | null {
  const id = checkIdOf(ref);
  if (id !== null) return `/checks/${id}`;
  if (ref.startsWith("target:")) return null;
  return `/hosts/${encodeURIComponent(ref)}`;
}
