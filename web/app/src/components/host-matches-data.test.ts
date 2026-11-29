// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { reasonKey, relevant, type Matches } from "./host-matches-data";

const m: Matches = {
  suggestions: [
    { host: "db", with: "vm-104", plugin: "pve", object: "q/104", reasons: [{ kind: "machine-id", value: "abc" }] },
    { host: "cache", with: "cache-guest", plugin: "pve", object: "q/105", reasons: [{ kind: "name", value: "cache" }] },
  ],
  links: [
    { id: 1, host: "db", plugin: "pve", object: "q/104", absorbed: "vm-104", auto: true, reasons: [], at: "" },
    { id: 2, host: "web", plugin: "pve", object: "q/1", absorbed: "web-guest", auto: false, reasons: [], at: "" },
  ],
};

describe("relevant", () => {
  it("shows every suggestion and no link on the Hosts screen", () => {
    const r = relevant(m);
    expect(r.suggestions).toHaveLength(2);
    expect(r.links).toHaveLength(0);
  });
  it("keeps what concerns one host, on either side of a suggestion", () => {
    expect(relevant(m, "db").suggestions.map((g) => g.with)).toEqual(["vm-104"]);
    expect(relevant(m, "vm-104").suggestions).toHaveLength(1);
    expect(relevant(m, "db").links.map((l) => l.id)).toEqual([1]);
    expect(relevant(m, "other")).toEqual({ suggestions: [], links: [] });
  });
  it("is empty before the data arrives", () => {
    expect(relevant(undefined, "db")).toEqual({ suggestions: [], links: [] });
  });
});

describe("reasonKey", () => {
  it("names the kinds the matching knows and falls back for a plugin's own", () => {
    expect(reasonKey("machine-id")).toBe("matches.reason_machine_id");
    expect(reasonKey("mac")).toBe("matches.reason_mac");
    expect(reasonKey("proxmox.vmid")).toBe("matches.reason_other");
  });
});
