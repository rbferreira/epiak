// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import en from "../locales/en.json";
import pt from "../locales/pt-BR.json";

// docs/design/MESSAGES.md, checked on the catalogs of the timelines and the incident page.
const catalogs: Record<string, Record<string, string>> = { en, "pt-BR": pt };
// The occurrence's sentence is the document's own (rule 5); the duration example shows what a
// person types in a form, not what Epiak writes.
const exempt = new Set(["timeline.closed_noted", "form.duration_example"]);
const lines = (c: Record<string, string>) => Object.entries(c).filter(([k]) => (k.startsWith("timeline.") || k.startsWith("timeline24.")) && !exempt.has(k));

describe("the messages' pattern", () => {
  it.each(Object.entries(catalogs))("%s: no ':' right after a name or a word that opens a sentence", (_, c) => {
    for (const [k, v] of lines(c)) {
      // "Notificado: resolvido", "{{name}}: …": a separator doing the work of a sentence
      expect([k, /^\p{Lu}[\p{Ll} ]*: /u.test(v) || /\}\}: /.test(v)]).toEqual([k, false]);
    }
  });

  it.each(Object.entries(catalogs))("%s: durations written with a space before the unit", (_, c) => {
    for (const [k, v] of Object.entries(c).filter(([k]) => !exempt.has(k))) {
      expect([k, /\b\d+(?:h|m|d|s|min)\b/.test(v)]).toEqual([k, false]);
    }
  });

  it.each(Object.entries(catalogs))("%s: a line that talks about the incident's object has its subject", (_, c) => {
    for (const k of ["timeline.unstable", "timeline.still_down", "timeline.changes", "timeline.change"]) {
      expect([k, (c[k] ?? "").startsWith("{{subject}}")]).toEqual([k, true]);
    }
  });
});
