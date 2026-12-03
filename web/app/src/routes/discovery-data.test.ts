// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { absent, adoptSummary, asView, canAdd, describeEntry, displayName, grouped, isBusy, isNew, labelsText, matching, parseLabels, parsePorts, percent, portsShort, portsText, runningOn, scanErrorCode, scanFromBody, scanFromChoice, sharedZone, shortVendor, shownState, viewCounts, type Device } from "./discovery-data";

const dev = (over: Partial<Device>): Device => ({
  id: 1,
  address: "192.0.2.1",
  range_id: 1,
  range: "lab",
  names: [],
  ports: [],
  pingable: true,
  first_seen: "2026-11-15T12:00:00Z",
  last_seen: "2026-11-15T12:00:00Z",
  state: "",
  suggested: { checks: [], packages: [] },
  ...over,
});

describe("parsePorts", () => {
  it("reads commas and spaces, sorted and without repeats", () => {
    expect(parsePorts("8080, 22 2222,22")).toEqual({ ports: [22, 2222, 8080], bad: false });
    expect(portsText([22, 80])).toBe("22, 80");
  });
  it("says when something is not a port", () => {
    expect(parsePorts("22, ssh").bad).toBe(true);
    expect(parsePorts("0").bad).toBe(true);
    expect(parsePorts("70000").bad).toBe(true);
    expect(parsePorts("")).toEqual({ ports: [], bad: false });
  });
});

describe("shownState", () => {
  it("puts a host before the marks, then ignored, known, new", () => {
    expect(shownState(dev({ host: "nas", state: "known" }))).toBe("host");
    expect(shownState(dev({ state: "ignored" }))).toBe("ignored");
    expect(shownState(dev({ state: "known" }))).toBe("known");
    expect(shownState(dev({}))).toBe("new");
    expect(canAdd(dev({ host: "nas" }))).toBe(false);
    expect(canAdd(dev({}))).toBe(true);
  });
});

describe("matching", () => {
  const list = [dev({ id: 1, address: "192.0.2.1", names: ["nas.example.com"], ports: [22, 445] }), dev({ id: 2, address: "192.0.2.2", mac: "aa:bb:cc:00:00:02", ports: [80] })];
  it("matches every word against address, names, MAC and ports", () => {
    expect(matching(list, "").length).toBe(2);
    expect(matching(list, "NAS").map((d) => d.id)).toEqual([1]);
    expect(matching(list, "aa:bb").map((d) => d.id)).toEqual([2]);
    expect(matching(list, "192.0.2 445").map((d) => d.id)).toEqual([1]);
    expect(matching(list, "nothing")).toEqual([]);
  });
});

describe("percent and adoptSummary", () => {
  it("is the share of addresses done", () => {
    expect(percent(null)).toBe(0);
    expect(percent({ total: 0, done: 0 })).toBe(0);
    expect(percent({ total: 254, done: 127 })).toBe(50);
    expect(percent({ total: 10, done: 99 })).toBe(100);
  });
  it("splits what was made from what failed", () => {
    expect(adoptSummary([{ id: 1, host: "nas" }, { id: 2, error: "not_found" }, { id: 3 }])).toEqual({
      made: [{ id: 1, host: "nas" }],
      failed: [
        { id: 2, error: "not_found" },
        { id: 3, error: "" },
      ],
    });
  });
});

describe("labels of a rule", () => {
  it("reads key=value lines", () => {
    expect(parseLabels("role=server\n owner = lab team \n")).toEqual({ labels: { role: "server", owner: "lab team" }, bad: false });
    expect(labelsText({ role: "server", a: "1" })).toBe("a=1\nrole=server");
    expect(parseLabels("")).toEqual({ labels: {}, bad: false });
  });
  it("says when a line is not one", () => {
    for (const bad of ["role", "=x", "role=", "a b=c", "1a=b", "__x=y"]) expect(parseLabels(bad).bad).toBe(true);
  });
});

describe("new devices and identification", () => {
  it("highlights only what the server says is new", () => {
    expect(isNew(dev({ new: true }))).toBe(true);
    expect(isNew(dev({}))).toBe(false);
  });
  it("finds a device by vendor, type or the name that was written", () => {
    const d = dev({ vendor: "Brother Industries", type: "printer", name: "Front desk printer" });
    expect(matching([d], "brother")).toHaveLength(1);
    expect(matching([d], "printer desk")).toHaveLength(1);
    expect(matching([d], "camera")).toHaveLength(0);
  });
});

describe("who scans a range (spec 070)", () => {
  it("turns the field's choice into the API's words and back", () => {
    expect(scanFromBody("server")).toEqual({ scan_from: "server" });
    expect(scanFromBody("agent:edge")).toEqual({ scan_from: "agent", agent: "edge" });
    expect(scanFromChoice(null)).toBe("server");
    expect(scanFromChoice({ scan_from: "server" })).toBe("server");
    expect(scanFromChoice({ scan_from: "agent", agent: "edge" })).toBe("agent:edge");
  });
  it("finds a scan running on the server or on an agent, or waiting", () => {
    const run = (range_id: number, agent?: string) => ({ range_id, name: "r" + range_id, total: 10, done: 5, started_at: "2026-11-16T12:00:00Z", agent });
    const status = { running: run(1), queue: [{ range_id: 3, name: "c", agent: "edge" }], agents: [run(2, "edge")] };
    expect(runningOn(status, 1)?.agent).toBeUndefined();
    expect(runningOn(status, 2)?.agent).toBe("edge");
    expect(runningOn(status, 3)).toBeUndefined();
    expect([1, 2, 3, 4].map((id) => isBusy(status, id))).toEqual([true, true, true, false]);
    expect(isBusy(undefined, 1)).toBe(false);
  });
  it("reads a coded scan error", () => {
    expect(scanErrorCode("@scan_outside_segment")).toEqual({ code: "scan_outside_segment", param: "" });
    expect(scanErrorCode("@scan_failed|a|b")).toEqual({ code: "scan_failed", param: "a|b" });
    expect(scanErrorCode("dial tcp: refused")).toBeNull();
  });
});

describe("spec 077: views, groups and short forms", () => {
  const list = [
    dev({ id: 1, address: "10.0.0.5", type: "server", exposed: ["telnet"] }),
    dev({ id: 2, address: "10.0.0.2", type: "server", host: "web" }),
    dev({ id: 3, address: "10.0.0.9", type: "iot", state: "known" }),
    dev({ id: 4, address: "10.0.0.10", type: "server", new: true }),
    dev({ id: 5, address: "10.0.0.3", type: "phone", state: "ignored", exposed: ["ftp"] }),
    dev({ id: 6, address: "10.0.0.4", type: "server" }),
  ];
  it("counts each view; an ignored device is not exposed; a host is only monitored", () => {
    expect(viewCounts(list)).toEqual({ review: 3, exposed: 1, monitored: 1, known: 1, ignored: 1, all: 6 });
    expect(viewCounts([dev({ host: "h", state: "ignored" })])).toEqual({ review: 0, exposed: 0, monitored: 1, known: 0, ignored: 0, all: 1 });
    expect(matching([dev({ address: "10.0.0.87", previous: [{ address: "10.0.0.86", last_seen: "2026-11-22T00:00:00Z" }] })], "10.0.0.86")).toHaveLength(1);
    expect(asView("monitored")).toBe("monitored");
    expect(asView("nope")).toBe("review");
    expect(asView(null)).toBe("review");
  });
  it("groups by kind in a fixed order, exposed then new then by address", () => {
    const g = grouped(list);
    expect(g.map((x) => x.kind)).toEqual(["server", "phone", "iot"]);
    expect(g[0]?.devices.map((d) => d.id)).toEqual([1, 4, 2, 6]);
  });
  it("shortens vendors and drops the IEEE's own block", () => {
    expect(shortVendor("Tuya Smart Inc.")).toBe("Tuya Smart");
    expect(shortVendor("Apple, Inc.")).toBe("Apple");
    expect(shortVendor("Samsung Electronics Co.,Ltd")).toBe("Samsung");
    expect(shortVendor("Proxmox Server Solutions GmbH")).toBe("Proxmox Server Solutions");
    expect(shortVendor("Xiaomi Communications Co Ltd")).toBe("Xiaomi");
    expect(shortVendor("IEEE Registration Authority")).toBe("");
    expect(shortVendor("Canon U.S.A., Inc.")).toBe("Canon U.S.A");
    expect(shortVendor("AVM GmbH & Co. KG")).toBe("AVM");
    expect(shortVendor(undefined)).toBe("");
  });
  it("names a device by edit, host, DNS name without the shared zone, then mDNS", () => {
    const named = [
      dev({ names: ["a.lab.example"] }),
      dev({ names: ["b.lab.example", "b.local"] }),
      dev({ names: ["c.other.example"] }),
    ];
    const zone = sharedZone(named);
    expect(zone).toBe("lab.example");
    expect(displayName(named[1] ?? dev({}), zone)).toBe("b");
    expect(displayName(named[2] ?? dev({}), zone)).toBe("c.other.example");
    expect(displayName(dev({ names: ["Pi2.local"] }), zone)).toBe("Pi2");
    expect(displayName(dev({ names: ["PRINTER.LOCAL"] }), zone)).toBe("PRINTER");
    expect(sharedZone([dev({ names: ["A.LOCAL"] }), dev({ names: ["B.LOCAL"] })])).toBe("");
    expect(displayName(dev({ names: ["x.lab.example"], host: "app-node1" }), zone)).toBe("app-node1");
    expect(displayName(dev({ names: ["x.lab.example"], host: "h", name: "Mine", edited: ["name"] }), zone)).toBe("Mine");
    expect(displayName(dev({}), zone)).toBe("");
    expect(sharedZone([dev({ names: ["only.one.example"] })])).toBe("");
  });
  it("shows five ports and how many more; a day without an answer is absent", () => {
    expect(portsShort([21, 22, 23, 25, 80, 445, 8080])).toEqual({ shown: [21, 22, 23, 25, 80], more: 2 });
    const now = new Date("2026-11-27T12:00:00Z").getTime();
    expect(absent(dev({ last_seen: "2026-11-26T11:00:00Z" }), now)).toBe(true);
    expect(absent(dev({ last_seen: "2026-11-27T11:00:00Z" }), now)).toBe(false);
  });
});

describe("describeEntry", () => {
  it("reads the three forms and counts their addresses", () => {
    expect(describeEntry("192.0.2.7")).toEqual({ kind: "address", addresses: 1 });
    expect(describeEntry(" 192.0.2.10 - 192.0.2.20 ")).toEqual({ kind: "range", addresses: 11 });
    expect(describeEntry("192.0.2.0/28")).toEqual({ kind: "network", addresses: 16 });
    expect(describeEntry("192.0.2.7/32")).toEqual({ kind: "network", addresses: 1 });
    expect(describeEntry("10.0.0.0/8")).toEqual({ kind: "network", addresses: 16777216 });
  });
  it("says nothing for what is not one of them, and leaves the sentence to the server", () => {
    for (const bad of ["", "web1", "192.0.2", "192.0.2.256", "192.0.2.20-192.0.2.10", "192.0.2.1-", "192.0.2.0/33", "192.0.2.0/", "2001:db8::1", "192.0.2.1-192.0.2.2-192.0.2.3"]) {
      expect(describeEntry(bad), bad).toBeNull();
    }
  });
});
