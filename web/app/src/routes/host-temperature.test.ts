// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { pickReading, temperatureQuery } from "./host-temperature";

const s = (host: string, chip_name: string, value: number) => ({ metric: { host, chip_name }, value });

describe("pickReading", () => {
  it("prefers the CPU's chip over a hotter disk", () => {
    expect(pickReading(["pve"], [s("pve", "nvme", 71), s("pve", "coretemp", 58)])).toEqual({ host: "pve", chip: "coretemp", value: 58 });
  });

  it("falls back to the hottest sensor when no chip is the CPU's", () => {
    expect(pickReading(["pi"], [s("pi", "nvme", 41), s("pi", "acpitz", 47)])).toEqual({ host: "pi", chip: "acpitz", value: 47 });
  });

  it("knows a Raspberry Pi's CPU", () => {
    expect(pickReading(["pi"], [s("pi", "cpu_thermal", 52), s("pi", "rpi_volt", 60)])?.chip).toBe("cpu_thermal");
  });

  it("walks up the chain to the first machine with sensors", () => {
    const samples = [s("node", "coretemp", 54)];
    expect(pickReading(["app", "vm", "node"], samples)).toEqual({ host: "node", chip: "coretemp", value: 54 });
    // The nearest machine with sensors wins, even when a farther one is hotter.
    expect(pickReading(["app", "vm", "node"], [s("vm", "acpitz", 30), ...samples])?.host).toBe("vm");
    // A host's own sensors come first.
    expect(pickReading(["node"], samples)?.host).toBe("node");
  });

  it("shows nothing when no machine in the chain has sensors, or only bogus readings", () => {
    expect(pickReading(["app", "vm"], [s("other", "coretemp", 50)])).toBeUndefined();
    expect(pickReading(["app"], [s("app", "dell_smm", 0), s("app", "dell_smm", 255)])).toBeUndefined();
    expect(pickReading(["app"], [])).toBeUndefined();
  });
});

describe("temperatureQuery", () => {
  it("names the hosts, quoted for a regular expression", () => {
    const q = temperatureQuery(["a.b", "c"]);
    expect(q).toContain(String.raw`host=~"a\\.b|c"`);
    expect(q).toContain("> 0 < 150");
  });
});
