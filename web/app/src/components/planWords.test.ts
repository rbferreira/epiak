// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import i18next from "i18next";
import { beforeAll, describe, expect, it } from "vitest";
import type { PlanChange, PlanDetail, PlanItem } from "../api/plans";
import en from "../locales/en.json";
import ptBR from "../locales/pt-BR.json";
import {
  ACTION_KEYS,
  KNOWN_FIELDS,
  deepEqual,
  detailText,
  diffFlatTextMaps,
  extraArgs,
  fieldName,
  formatMapDiff,
  formatSeconds,
  formatValue,
  isFlatTextMap,
  isLongValue,
  itemLink,
  madeEntries,
  planTitle,
  splitCommon,
  type Translate,
} from "./planWords";

const i18nEn = i18next.createInstance();
const i18nPt = i18next.createInstance();

beforeAll(async () => {
  await i18nEn.init({ lng: "en", resources: { en: { translation: en } }, keySeparator: false, nsSeparator: false, interpolation: { escapeValue: false } });
  await i18nPt.init({ lng: "pt-BR", resources: { "pt-BR": { translation: ptBR } }, keySeparator: false, nsSeparator: false, interpolation: { escapeValue: false } });
});

describe("planTitle", () => {
  it("writes Epiak's heading for known actions in both languages", () => {
    const pt = planTitle("accept_rewrites", 247, (k, o) => i18nPt.t(k, o));
    expect(pt).toEqual({ text: "Aceitar e confirmar 247 rascunhos reescritos", address: null, known: true });

    const enOne = planTitle("DELETE /hosts/{name}", 1, (k, o) => i18nEn.t(k, o));
    expect(enOne).toEqual({ text: "Delete 1 host", address: null, known: true });

    const ptMany = planTitle("DELETE /hosts/{name}", 3, (k, o) => i18nPt.t(k, o));
    expect(ptMany).toEqual({ text: "Remover 3 hosts", address: null, known: true });
  });

  it("has catalog keys for every listed action in both languages", () => {
    for (const [action, key] of Object.entries(ACTION_KEYS)) {
      for (const suffix of ["_zero", "_one", "_other"]) {
        expect(key + suffix in en, `en lacks ${key}${suffix} for ${action}`).toBe(true);
        expect(key + suffix in ptBR, `pt-BR lacks ${key}${suffix} for ${action}`).toBe(true);
      }
    }
  });

  it("falls back to a sentence from the HTTP method and exposes the address for an unknown action", () => {
    const patch = planTitle("PATCH /custom/{id}", 3, (k, o) => i18nPt.t(k, o));
    expect(patch).toEqual({ text: "Alterar 3 objetos", address: "/custom/{id}", known: false });

    const del = planTitle("DELETE /custom/{id}", 1, (k, o) => i18nPt.t(k, o));
    expect(del).toEqual({ text: "Remover 1 objeto", address: "/custom/{id}", known: false });

    const enPost = planTitle("POST /plugins/rescan", 2, (k, o) => i18nEn.t(k, o));
    expect(enPost.known).toBe(false);
    expect(enPost.address).toBe("/plugins/rescan");
    expect(enPost.text).toContain("2");
  });
});

describe("fieldName", () => {
  it("maps known fields (including nested knowledge fields) to catalog names", () => {
    expect(fieldName("interval_s", (k, o) => i18nPt.t(k, o))).toEqual({ label: "Intervalo", mono: false });
    expect(fieldName("stopped_normal", (k, o) => i18nPt.t(k, o))).toEqual({ label: "Sob demanda", mono: false });
    expect(fieldName("fields.fix", (k, o) => i18nPt.t(k, o))).toEqual({ label: "Correção", mono: false });
    expect(fieldName("fields.fix", (k, o) => i18nEn.t(k, o))).toEqual({ label: "Fix", mono: false });
  });

  it("has at least thirty known fields, every one present in both catalogs", () => {
    expect(KNOWN_FIELDS.size).toBeGreaterThanOrEqual(30);
    for (const field of KNOWN_FIELDS) {
      expect(`plan.field.${field}` in en, `en lacks plan.field.${field}`).toBe(true);
      expect(`plan.field.${field}` in ptBR, `pt-BR lacks plan.field.${field}`).toBe(true);
    }
  });

  it("marks an unknown field as monospace and keeps its raw name", () => {
    expect(fieldName("obscure_flag", (k, o) => i18nPt.t(k, o))).toEqual({ label: "obscure_flag", mono: true });
    expect(fieldName("fields.unknown_sub", (k, o) => i18nEn.t(k, o))).toEqual({ label: "fields.unknown_sub", mono: true });
  });
});

describe("formatSeconds and formatValue", () => {
  it("formats seconds as a duration with space before the unit", () => {
    expect(formatSeconds(0)).toBe("0 s");
    expect(formatSeconds(30)).toBe("30 s");
    expect(formatSeconds(60)).toBe("1 min");
    expect(formatSeconds(90)).toBe("1 min 30 s");
    expect(formatSeconds(4740)).toBe("1 h 19 min");
    expect(formatSeconds(183600)).toBe("2 d 3 h");
  });

  it("formats booleans, durations, lists and objects", () => {
    const tPt = (k: string, o?: Record<string, unknown>) => i18nPt.t(k, o);
    const tEn = (k: string, o?: Record<string, unknown>) => i18nEn.t(k, o);
    expect(formatValue("enabled", true, tPt)).toEqual({ text: "sim", block: false, mono: false, empty: false });
    expect(formatValue("enabled", false, tPt)).toEqual({ text: "não", block: false, mono: false, empty: false });
    expect(formatValue("enabled", true, tEn)).toEqual({ text: "yes", block: false, mono: false, empty: false });
    expect(formatValue("interval_s", 30, tPt)).toEqual({ text: "30 s", block: false, mono: true, empty: false });
    expect(formatValue("depends_on", ["pve1", "pve2"], tPt)).toEqual({ text: "pve1, pve2", block: false, mono: false, empty: false });
    expect(formatValue("labels", { tier: "core" }, tPt)).toEqual({ text: "tier = core", block: false, mono: false, empty: false });
    expect(formatValue("labels", { tier: "core", env: "prod" }, tPt)).toEqual({ text: "env = prod, tier = core", block: false, mono: false, empty: false });
    expect(formatValue("params", { port: 8080, nested: { ok: true } }, tPt)).toEqual({
      text: '{\n  "port": 8080,\n  "nested": {\n    "ok": true\n  }\n}',
      block: true,
      mono: true,
      empty: false,
    });
    expect(formatValue("note", null, tPt)).toEqual({ text: "—", block: false, mono: false, empty: true });
  });

  it("diffs flat string maps showing only added and removed entries", () => {
    expect(isFlatTextMap({ tier: "core" })).toBe(true);
    expect(isFlatTextMap({ count: 3 })).toBe(false);
    const added = diffFlatTextMaps({ env: "prod" }, { env: "prod", tier: "core" });
    expect(added).toEqual([{ kind: "added", key: "tier", value: "core" }]);
    expect(formatMapDiff(added ?? [])).toBe("+ tier = core");

    const mixed = diffFlatTextMaps({ env: "prod", keep: "yes" }, { tier: "core", keep: "yes" });
    expect(formatMapDiff(mixed ?? [])).toBe("− env = prod, + tier = core");

    expect(diffFlatTextMaps({ a: 1 }, { a: 2 })).toBeNull();
  });

  it("distinguishes short values from long text", () => {
    expect(isLongValue("short")).toBe(false);
    expect(isLongValue("line 1\nline 2")).toBe(true);
    expect(isLongValue("x".repeat(65))).toBe(true);
    expect(isLongValue({ tier: "core" })).toBe(false);
    expect(isLongValue({ a: 1 })).toBe(true);
  });
});

describe("extraArgs, detailText, itemLink and madeEntries", () => {
  it("lists every argument in args that is not among the changes", () => {
    const extra = extraArgs({ id: 7, interval_s: 30, host: "web1" }, [{ field: "interval_s", before: 60, after: 30 }]);
    expect(extra).toEqual([
      ["id", 7],
      ["host", "web1"],
    ]);
  });

  it("words every item and plan detail code in both languages", () => {
    const tPt = (k: string, o?: Record<string, unknown>) => i18nPt.t(k, o);
    const tEn = (k: string, o?: Record<string, unknown>) => i18nEn.t(k, o);
    const codes: PlanDetail[] = [
      { code: "changed" },
      { code: "gone" },
      { code: "refused", params: { status: "409", code: "name_taken" } },
      { code: "call_failed", params: { error: "timeout" } },
      { code: "read_failed", params: { error: "io" } },
      { code: "rewritten_not_confirmed" },
      { code: "missing_field", params: { field: "fix" } },
      { code: "stopped_by", params: { person: "alex" } },
      { code: "person_gone" },
      { code: "person_disabled", params: { person: "alex" } },
      { code: "role_lowered", params: { person: "alex", role: "viewer" } },
      { code: "store_failed" },
      { code: "restarted" },
    ];
    for (const d of codes) {
      expect(detailText(d, tPt)).not.toBe(d.code);
      expect(detailText(d, tEn)).not.toBe(d.code);
    }
    expect(detailText({ code: "missing_field", params: { field: "fix" } }, tPt)).toContain("Correção");
    expect(detailText({ code: "stopped_by", params: { person: "alex" } }, tPt)).toContain("alex");
  });

  it("never shows a machine code: a refusal says it was refused, and a code not known says nothing", () => {
    const tEn = (k: string, o?: Record<string, unknown>) => i18nEn.t(k, o);
    const refused = detailText({ code: "refused", params: { status: "409", code: "name_taken" } }, tEn);
    expect(refused).not.toMatch(/name_taken|409|HTTP/);
    expect(refused).not.toBe("");
    expect(detailText({ code: "something_new" }, tEn)).toBe("");
  });

  it("builds a link to a knowledge note and extracts made secrets", () => {
    expect(itemLink("accept_rewrites", { id: 42 })).toBe("/knowledge/42");
    expect(itemLink("PATCH /hosts/{name}", { name: "web1" })).toBe("/hosts/web1");
    expect(madeEntries("epk_secret_123")).toEqual([{ key: null, value: "epk_secret_123" }]);
    expect(madeEntries({ token: "abc" })).toEqual([{ key: "token", value: "abc" }]);
    expect(madeEntries("")).toEqual([]);
  });
});

describe("splitCommon", () => {
  it("factors shared changes (with same or differing before) and shared extra args across two or more items", () => {
    const items: PlanItem[] = [
      {
        n: 1,
        name: "c1",
        args: { id: 1, interval_s: 30, timeout_s: 10, host: "web1" },
        changes: [
          { field: "interval_s", before: 60, after: 30 },
          { field: "timeout_s", before: 5, after: 10 },
        ],
        chosen: true,
        state: "waiting",
      },
      {
        n: 2,
        name: "c2",
        args: { id: 2, interval_s: 30, timeout_s: 10, host: "web1" },
        changes: [
          { field: "interval_s", before: 45, after: 30 },
          { field: "timeout_s", before: 5, after: 10 },
        ],
        chosen: true,
        state: "waiting",
      },
    ];
    const res = splitCommon(items);
    expect(res.common.changes).toEqual([
      { field: "interval_s", after: 30, sameBefore: false },
      { field: "timeout_s", after: 10, sameBefore: true, before: 5 },
    ]);
    expect(res.common.args).toEqual([["host", "web1"]]);
    expect(res.byItem.get(1)).toEqual({
      n: 1,
      changes: [],
      befores: [{ field: "interval_s", before: 60 }],
      args: [["id", 1]],
    });
    expect(res.byItem.get(2)).toEqual({
      n: 2,
      changes: [],
      befores: [{ field: "interval_s", before: 45 }],
      args: [["id", 2]],
    });
  });

  it("never loses any entry of args or changes across random plans", () => {
    // Deterministic LCG so the property check covers 60 varied plans reproducibly.
    let seed = 0x51a7c0de;
    const next = () => {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      return seed / 0x100000000;
    };
    const pick = <T,>(xs: readonly T[]): T => xs[Math.floor(next() * xs.length)] as T;
    const fields = ["interval_s", "timeout_s", "enabled", "labels", "note", "severity"] as const;
    const argPool = ["id", "host", "dry_run", "vantage_rule", "extra_tag"] as const;
    const valFor = (k: string): unknown => {
      if (k === "labels") return pick([{ tier: "core" }, { env: "prod" }, { tier: "core", env: "prod" }]);
      if (k === "enabled" || k === "dry_run") return pick([true, false]);
      if (k.endsWith("_s") || k === "id") return pick([10, 30, 60, 120]);
      return pick(["alpha", "beta", "gamma"]);
    };

    for (let trial = 0; trial < 60; trial++) {
      const count = 1 + Math.floor(next() * 7);
      const sharedField = pick(fields);
      const sharedAfter = valFor(sharedField);
      const sharedBefore = valFor(sharedField);
      const sameBefore = next() < 0.5;
      const sharedArgKey = pick(argPool);
      const sharedArgVal = valFor(sharedArgKey);
      const useSharedChange = next() < 0.8;
      const useSharedArg = next() < 0.8;

      const items: PlanItem[] = [];
      for (let i = 1; i <= count; i++) {
        const args: Record<string, unknown> = { id: i };
        const changes: PlanChange[] = [];
        const seen = new Set<string>();
        if (useSharedChange) {
          seen.add(sharedField);
          const before = sameBefore ? sharedBefore : valFor(sharedField);
          changes.push({ field: sharedField, before, after: sharedAfter });
          args[sharedField] = sharedAfter;
        }
        for (const f of fields) {
          if (seen.has(f) || next() >= 0.35) continue;
          seen.add(f);
          const after = valFor(f);
          changes.push({ field: f, before: valFor(f), after });
          args[f] = after;
        }
        if (useSharedArg && !seen.has(sharedArgKey)) {
          args[sharedArgKey] = sharedArgVal;
        }
        for (const a of argPool) {
          if (a === "id" || seen.has(a) || a in args || next() >= 0.4) continue;
          args[a] = valFor(a);
        }
        items.push({ n: i, name: `obj-${i}`, args, changes, chosen: true, state: "waiting" });
      }

      const split = splitCommon(items);
      for (const it of items) {
        const own = split.byItem.get(it.n);
        expect(own).toBeDefined();
        if (!own) continue;

        // Reconstruct every change from common + own.befores + own.changes.
        const beforeMap = new Map(own.befores.map((b) => [b.field, b.before]));
        const reconstructedChanges = new Map<string, PlanChange>();
        for (const c of split.common.changes) {
          const before = c.sameBefore ? c.before : beforeMap.get(c.field);
          expect(reconstructedChanges.has(c.field)).toBe(false);
          reconstructedChanges.set(c.field, { field: c.field, before, after: c.after });
        }
        for (const c of own.changes) {
          expect(reconstructedChanges.has(c.field)).toBe(false);
          reconstructedChanges.set(c.field, c);
        }
        expect(reconstructedChanges.size).toBe(it.changes.length);
        for (const orig of it.changes) {
          const got = reconstructedChanges.get(orig.field);
          expect(got).toBeDefined();
          expect(deepEqual(got?.before, orig.before)).toBe(true);
          expect(deepEqual(got?.after, orig.after)).toBe(true);
        }

        // Reconstruct every arg from changes + common.args + own.args.
        const reconstructedArgs = new Map<string, unknown>();
        for (const [f, ch] of reconstructedChanges) {
          if (f in it.args) reconstructedArgs.set(f, ch.after);
        }
        for (const [k, v] of split.common.args) {
          expect(reconstructedArgs.has(k)).toBe(false);
          reconstructedArgs.set(k, v);
        }
        for (const [k, v] of own.args) {
          expect(reconstructedArgs.has(k)).toBe(false);
          reconstructedArgs.set(k, v);
        }
        expect(reconstructedArgs.size).toBe(Object.keys(it.args).length);
        for (const [k, v] of Object.entries(it.args)) {
          expect(reconstructedArgs.has(k)).toBe(true);
          expect(deepEqual(reconstructedArgs.get(k), v)).toBe(true);
        }
      }
    }
  });

  it("calls a field of an entry as the knowledge screens do", () => {
    const tPt: Translate = (key, opts) => i18nPt.t(key, opts);
    expect(fieldName("fields.follow_ups", tPt)).toEqual({ label: "Próximos passos", mono: false });
    expect(fieldName("fields.url", tPt).label).toBe("Link");
    expect(fieldName("url", tPt).label).toBe("Endereço"); // a channel's
  });
});
