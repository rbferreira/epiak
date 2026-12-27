// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { byMachine, matchesOutage, outageSentences, whenBack, type Outage, type OutageHost } from "./outageModel";

const host = (name: string, more: Partial<OutageHost> = {}): OutageHost => ({ host: name, unclean: true, back_at: "2026-12-26T20:44:00Z", state: "back", ...more });
const cut: Outage = {
  id: 1,
  started_at: "2026-12-26T20:38:33Z",
  ended_at: "2026-12-26T20:48:22Z",
  settling: false,
  hosts: [
    host("pve1"),
    host("desk", { back_at: "2026-12-26T21:07:00Z" }),
    host("nas2", { back_at: null, state: "out" }),
    host("ct1", { machine: "pve1", back_at: "2026-12-26T20:46:00Z" }),
    host("lab1", { machine: "pve1", back_at: null, state: "off" }),
  ],
};
const t = (key: string, o?: Record<string, unknown>) => `${key}:${String(o?.count)}`;

describe("outageSentences", () => {
  it("says who came back, who did not, and who is off on purpose", () => {
    expect(outageSentences(cut, "en", t)).toEqual([
      { key: "outage.back", params: { count: 3 } },
      { key: "outage.out", params: { count: 1, hosts: "nas2" } },
      { key: "outage.off", params: { count: 1, hosts: "lab1" } },
    ]);
  });

  it("does not call anything missing while Epiak settles", () => {
    expect(outageSentences({ ...cut, settling: true }, "en", t)).toEqual([{ key: "outage.settling", params: { count: 5, back: 3 } }]);
  });

  it("names five hosts and counts the rest, but never only one more", () => {
    const out = (n: number) => ({ ...cut, hosts: Array.from({ length: n }, (_, i) => host(`h${i + 1}`, { back_at: null, state: "out" })) });
    expect(outageSentences(out(6), "pt-BR", t)[1]?.params.hosts).toBe("h1, h2, h3, h4, h5 e h6");
    expect(outageSentences(out(8), "pt-BR", t)[1]?.params.hosts).toBe("h1, h2, h3, h4, h5 e outage.more:3");
  });
});

describe("byMachine", () => {
  it("puts each guest under its machine", () => {
    expect(byMachine(cut).map((m) => [m.name, m.self?.host, m.guests.map((h) => h.host)])).toEqual([
      ["pve1", "pve1", ["ct1", "lab1"]],
      ["desk", "desk", []],
      ["nas2", "nas2", []],
    ]);
  });

  it("keeps a guest whose machine did not go down as a host", () => {
    expect(byMachine({ ...cut, hosts: [host("ct9", { machine: "pve9" })] })).toEqual([{ name: "pve9", guests: [host("ct9", { machine: "pve9" })] }]);
  });
});

describe("whenBack", () => {
  const say = (name: string, o = cut) => o.hosts.filter((h) => h.host === name).map((h) => whenBack(o, h, "pt-BR", "America/Sao_Paulo"))[0];
  it("says a machine's time, and nothing for a guest that came with the others", () => {
    expect(say("pve1")).toEqual({ key: "outage.back_at", params: { at: "17:44" } });
    expect(say("ct1")).toBeNull();
  });
  it("says why there is no time", () => {
    expect(say("nas2")?.key).toBe("outage.is_out");
    expect(say("nas2", { ...cut, settling: true })?.key).toBe("outage.is_coming");
    expect(say("lab1")?.key).toBe("outage.is_off");
  });
  it("adds the day of a later return, a late guest's too", () => {
    const late = { ...cut, hosts: [host("ct1", { machine: "pve1", back_at: "2026-12-28T12:00:00Z" })] };
    expect(say("ct1", late)).toEqual({ key: "outage.back_on", params: { day: "28/12", at: "09:00" } });
  });
});

describe("matchesOutage", () => {
  it("is found by its title or a host, and stands with the critical ones", () => {
    const title = "Possible power cut";
    expect(matchesOutage(cut, "", "", title)).toBe(true);
    expect(matchesOutage(cut, "power", "critical", title)).toBe(true);
    expect(matchesOutage(cut, "CT1", "", title)).toBe(true);
    expect(matchesOutage(cut, "web9", "", title)).toBe(false);
    expect(matchesOutage(cut, "", "low", title)).toBe(false);
  });
});
