// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import { actorWords, auditQuery, byDay, countsQuery, dayTitle, detailWords, matchingActions, objectRef, type Entry } from "./auditModel";

// t says the key and its values, so a test reads what the screen would say.
const t = ((k: string, o?: Record<string, unknown>) => {
  if (o && "defaultValue" in o) return o.defaultValue as string;
  const rest = o ? Object.entries(o).filter(([n]) => n !== "defaultValue").map(([n, v]) => `${n}=${String(v)}`) : [];
  return rest.length ? `${k}(${rest.join(",")})` : k;
}) as unknown as TFunction;

const e = (over: Partial<Entry>): Entry => ({ id: 1, at: "2026-11-27T15:00:00Z", actor_kind: "user", actor_name: "admin", action: "host.update", ...over });
const now = new Date("2026-11-28T12:00:00Z");

describe("the requests", () => {
  it("send the view, the search and the actions whose words match it", () => {
    const p = new URL("http://x" + auditQuery("people", " web1 ", ["host.update"], 7, 100, now));
    expect(p.pathname).toBe("/audit");
    expect(p.searchParams.get("view")).toBe("people");
    expect(p.searchParams.get("q")).toBe("web1");
    expect(p.searchParams.get("q_actions")).toBe("host.update");
    expect(p.searchParams.get("since")).toBe("2026-11-21T12:00:00.000Z");
    expect(new URL("http://x" + auditQuery("all", "", [], 1, 100, now)).searchParams.has("view")).toBe(false);
    expect(countsQuery("", ["x"], 1, now)).toBe("/audit/counts?since=2026-11-27T12%3A00%3A00.000Z");
  });
  it("find actions by their words, without accents or case", () => {
    const words = { "maintenance.create": "Janela de manutenção criada", "host.update": "Host alterado" };
    expect(matchingActions("MANUTENCAO", words)).toEqual(["maintenance.create"]);
    expect(matchingActions("h", words)).toEqual([]);
  });
});

describe("the days", () => {
  it("group entries by the day where the reader is", () => {
    const days = byDay([e({ id: 3, at: "2026-11-28T02:00:00Z" }), e({ id: 2, at: "2026-11-27T23:00:00Z" }), e({ id: 1, at: "2026-11-27T10:00:00Z" })], "UTC");
    expect(days.map((d) => [d.day, d.entries.length])).toEqual([["2026-11-28", 1], ["2026-11-27", 2]]);
    // In São Paulo, 02:00 UTC is still the 27th.
    expect(byDay([e({ at: "2026-11-28T02:00:00Z" })], "America/Sao_Paulo")[0]?.day).toBe("2026-11-27");
  });
  it("are named today, yesterday, or by date", () => {
    expect(dayTitle("2026-11-28", now, "en", t, "UTC")).toBe("audit.today");
    expect(dayTitle("2026-11-27", now, "en", t, "UTC")).toBe("audit.yesterday");
    expect(dayTitle("2026-11-20", now, "en", t, "UTC")).toMatch(/20/);
  });
});

describe("an entry in words", () => {
  it("names who did it", () => {
    expect(actorWords(e({}), t)).toBe("admin");
    expect(actorWords(e({ actor_kind: "system", actor_name: "epiak" }), t)).toBe("audit.system");
    expect(actorWords(e({ actor_kind: "system", actor_name: "agent:web1" }), t)).toBe("audit.by.agent(name=web1)");
    expect(actorWords(e({ actor_kind: "system", actor_name: "Epiak AI" }), t)).toBe("Epiak AI");
    expect(actorWords(e({ actor_kind: "system", actor_name: "@ana (Telegram)" }), t)).toBe("@ana (Telegram)");
  });
  it("links what it is about", () => {
    expect(objectRef("host:ac-pro: ap-lobby → sw-us8")).toEqual({ kind: "host", name: "ac-pro: ap-lobby → sw-us8", to: "/hosts/ac-pro" });
    expect(objectRef("incident:375")?.to).toBe("/incidents/375");
    expect(objectRef("label:papel=hypervisor")).toEqual({ kind: "label", name: "papel=hypervisor" });
    expect(objectRef("panel teste2")).toEqual({ kind: "", name: "panel teste2" });
    expect(objectRef(undefined)).toBeNull();
  });
  it("says the detail as facts, not JSON", () => {
    expect(detailWords(e({ detail: { fields: ["name", "interval_s"] } }), t, "en")).toEqual(["audit.d.fields(list=name, interval_s)"]);
    const watch = { kind: "check_passes", target: "check:18", value: 0, minutes: 0, times: 15, source: "person" };
    expect(detailWords(e({ action: "incident.watch_start", detail: watch }), t, "en")).toEqual(["audit.d.watch_check_passes(name=audit.o.check(id=18),times=15,value=0)"]);
    expect(detailWords(e({ action: "incident.watch_accept", detail: { ...watch, source: "model" } }), t, "en")).toEqual([
      "audit.d.watch_check_passes(name=audit.o.check(id=18),times=15,value=0)",
      "audit.d.watch_by_model",
    ]);
    expect(detailWords(e({ detail: { from: "gateway", to: "core-gw" } }), t, "en")).toEqual(["audit.d.from_to(from=gateway,to=core-gw)"]);
    expect(detailWords(e({ detail: { cidr: "10.100.0.0/23", trigger: "schedule" } }), t, "en")).toEqual(["10.100.0.0/23", "schedule"]);
    expect(detailWords(e({ detail: { id: 9, kind: "once" } }), t, "en")).toEqual(["once"]);
    expect(detailWords(e({ detail: { official: false, sha256: "4318644b19f8ee4b27" } }), t, "en")).toEqual(["audit.d.unofficial", "sha256 4318644b19f8"]);
    expect(detailWords(e({ detail: { reasons: [{ kind: "address" }], plugin: "unifi" } }), t, "en")).toEqual(["plugin unifi"]);
  });
});
