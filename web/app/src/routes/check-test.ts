// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the check editor sends, and what it says after a test (spec 088): the body of a save and
// of a test, and the line that words one run.

import type { CheckDraft } from "./CheckForm";
import { cleanJson, jsonErrors } from "./jsonExpect";
import { canChooseVantage } from "./checkVantagesModel";

// checkBody is what is sent: the draft without the fields the API owns, the secret only when changed.
export function checkBody(d: CheckDraft, creating: boolean): Record<string, unknown> {
  const out: Record<string, unknown> = {
    name: d.name.trim(),
    type: d.type,
    params: d.type === "http" ? cleanJson(d.params) : d.params,
    interval_s: d.interval_s,
    timeout_s: d.timeout_s,
    confirm_s: d.confirm_s,
    recover_s: d.recover_s,
    severity: d.severity,
    flapping: d.flapping,
    micro_outages: d.micro_outages,
    reminders: d.reminders,
    enabled: d.enabled,
    depends_on: d.depends_on ?? [],
  };
  if (d.vantages && canChooseVantage(d.type)) {
    out.vantages = d.vantages; // spec 092
    out.vantage_rule = d.vantage_rule ?? "all";
  }
  if (creating && d.host) out.host = d.host;
  if (d.secret !== undefined) out.secret = d.secret;
  return out;
}

// testBody is the same body and the id of the check being edited, whose stored secret the server
// opens only while the address is the stored one.
export function testBody(d: CheckDraft): Record<string, unknown> {
  const out = checkBody(d, d.id === undefined);
  if (d.id !== undefined) out.id = d.id;
  return out;
}

// canTest says the form is worth running: a name, no field the server refused, and a JSON
// expectation that parses. A speed check is never tested: its measurement outlasts a test.
export function canTest(d: CheckDraft, errors: Record<string, string>): boolean {
  const json = d.type === "http" ? jsonErrors(d.params) : {};
  return d.type !== "speed" && d.name.trim() !== "" && Object.keys(errors).length === 0 && Object.keys(json).length === 0;
}

// testScope is the note shown beside Test when the check runs from agents (spec 092): a test
// always runs from the Epiak server alone, so it says what it tests. Null for a check that runs
// from the server alone, where the test is the check.
export function testScope(d: CheckDraft): string | null {
  const vs = d.vantages ?? [];
  if (!canChooseVantage(d.type) || !vs.some((v) => v.startsWith("agent:"))) return null;
  return vs.includes("server") ? "checkform.test_scope_server_too" : "checkform.test_scope_server_not";
}

export interface TestResult {
  state: "up" | "down";
  latency_ms: number;
  reason: { code: string; params: string[] } | null;
  detail: { reason_text?: string; json_found?: string };
}

// maxFound is how much of a value found is shown: the server cuts at 100 characters and adds an
// ellipsis, and the editor holds to the same bound whatever arrives.
export const maxFound = 100;

const BACKSLASH = String.fromCharCode(92);

// hidden says a code point cannot be seen or moves the text around: controls, line and paragraph
// separators, zero-width and direction marks, the byte-order mark.
function hidden(cp: number): boolean {
  return cp < 0x20 || (cp >= 0x7f && cp <= 0x9f) || cp === 0x2028 || cp === 0x2029 || cp === 0xfeff ||
    (cp >= 0x200b && cp <= 0x200f) || (cp >= 0x202a && cp <= 0x202e) || (cp >= 0x2066 && cp <= 0x2069);
}

// foundText is a value found as it is shown: cut at maxFound characters, with the characters that
// cannot be seen (a new line, a control, a separator) written out so they cannot move the line or
// hide anything. It is plain text: React escapes it as it renders.
export function foundText(v: string): string {
  const chars = Array.from(v);
  const kept = chars.length > maxFound + 1 ? [...chars.slice(0, maxFound), "…"] : chars;
  return kept
    .map((c) => {
      const cp = c.codePointAt(0) ?? 0;
      if (!hidden(cp)) return c;
      const named: Record<number, string> = { 10: "n", 13: "r", 9: "t" };
      return BACKSLASH + (named[cp] ?? "u" + cp.toString(16).padStart(4, "0"));
    })
    .join("");
}

// foundLine is the catalog key and parameters of "Value found", or null when the path found
// nothing. An empty text is a value found, and is said so: it is not "no value".
export function foundLine(r: TestResult): TestLine | null {
  const v = r.detail.json_found;
  if (typeof v !== "string") return null;
  return v === "" ? { key: "checkform.test_found_empty", params: {} } : { key: "checkform.test_found", params: { value: foundText(v) } };
}

export interface TestLine {
  key: string;
  params: Record<string, string | number>;
}

// testLine is the catalog key and the parameters of the result line. The reason arrives in words
// from the server, which words every coded failure in the reader's language (spec 088).
export function testLine(r: TestResult): TestLine {
  if (r.state === "up") return { key: "checkform.test_up", params: { ms: Math.round(r.latency_ms) } };
  return { key: "checkform.test_down", params: { reason: r.detail.reason_text ?? r.reason?.code ?? "" } };
}

export interface TestOutcome {
  draft: string; // the form as it was when Test was pressed
  result?: TestResult;
  error?: string;
}

// shownTest keeps an outcome only while the form is exactly what was tested: changing any field
// clears the result.
export function shownTest(o: TestOutcome | null, d: CheckDraft): TestOutcome | null {
  return o !== null && o.draft === JSON.stringify(d) ? o : null;
}
