// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it } from "vitest";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import { KNOWN_FIELDS } from "./planWords";

// What an agent may ask for is the server's catalogue (internal/actions, spec 114). A person reads
// each of its arguments on a card, so each has a name in both languages: a new field fails here.
it("every argument of an action a card can show has a name", () => {
  const read = (name: string) => JSON.parse(readFileSync(join(process.cwd(), "../../internal/actions", name), "utf8")) as unknown;
  const written = read("written.json") as { actions: { action: string; risk: string }[] };
  const sources = read("sources.json") as { method: string; path: string; query?: string[]; fields?: { name: string }[] }[];
  const shown = new Set(written.actions.filter((a) => a.risk !== "read").map((a) => a.action));
  const nameless = new Set<string>();
  for (const s of sources) {
    if (!shown.has(`${s.method} ${s.path}`)) continue;
    const inPath = [...s.path.matchAll(/\{(\w+)/g)].map((m) => m[1] ?? "");
    for (const f of [...inPath, ...(s.query ?? []), ...(s.fields ?? []).map((x) => x.name)]) {
      const key = `plan.field.${f}`;
      if (!KNOWN_FIELDS.has(f) || !(key in en) || !(key in ptBR)) nameless.add(f);
    }
  }
  expect([...nameless]).toEqual([]);
});

// The server writes some of these names itself (a card in Telegram): its copy is this one.
it("the server calls the fields as the card does", () => {
  const labels = JSON.parse(readFileSync(join(process.cwd(), "../../internal/actions/labels.json"), "utf8")) as Record<string, { en: string; pt: string }>;
  const here: Record<string, { en: string; pt: string }> = {};
  for (const [key, text] of Object.entries(en)) {
    const field = key.startsWith("plan.field.") ? key.slice(11) : key.startsWith("knowledge.field.") ? "fields." + key.slice(16) : "";
    if (field) here[field] = { en: text, pt: (ptBR as Record<string, string>)[key] ?? "" };
  }
  expect(labels).toEqual(here);
});
