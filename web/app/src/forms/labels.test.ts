// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { colorOf, filterOptions, keyProblem, keysIn, labelsOf, reservedForTargets, valuesOf, type LabelPair } from "./labels";

const pair = (key: string, value: string, count: number, color = ""): LabelPair => ({ key, value, count, color });
const pairs = [
  pair("env", "prod", 5, "violet"),
  pair("env", "dev", 2),
  pair("env", "stage", 2),
  pair("projeto", "shop", 3),
  pair("projeto", "lab", 1),
  pair("host", "x", 9), // not a key a person may use
];

describe("keyProblem", () => {
  it("accepts what the server accepts", () => {
    for (const k of ["projeto", "_x", "Env2", "a_b_c"]) expect(keyProblem(k)).toBeNull();
  });
  it("refuses what the server refuses, with the reason", () => {
    for (const k of ["my-key", "2fast", "__name", "with space", "café"]) expect(keyProblem(k)).toBe("invalid");
    for (const k of ["host", "check", "type", "state", "maintenance"]) expect(keyProblem(k)).toBe("reserved");
  });
  it("is not a problem while still empty", () => {
    expect(keyProblem("")).toBeNull();
  });
  it("knows the reserved keys of a target", () => {
    expect(keyProblem("job", reservedForTargets)).toBe("reserved");
    expect(keyProblem("job")).toBeNull();
    expect(keyProblem("check", reservedForTargets)).toBeNull();
  });
});

describe("filterOptions", () => {
  const all = ["projeto", "env", "produto", "site"];
  it("offers everything when nothing is typed", () => {
    expect(filterOptions(all, "")).toEqual(["projeto", "env", "produto", "site"]); // in the order given
  });
  it("puts the options that start with the text before those that contain it", () => {
    expect(filterOptions(all, "pro")).toEqual(["projeto", "produto"]);
    expect(filterOptions(all, "e")).toEqual(["env", "projeto", "site"]); // "env" starts with it, the others contain it
  });
  it("ignores case and offers nothing for a new word", () => {
    expect(filterOptions(all, "ENV")).toEqual(["env"]);
    expect(filterOptions(all, "zzz")).toEqual([]);
  });
  it("offers nothing when the only match is exactly what is typed", () => {
    expect(filterOptions(["env"], "env")).toEqual([]);
    expect(filterOptions(["env", "envx"], "env")).toEqual(["env", "envx"]);
  });
  it("lists a repeated option once and stops at the limit", () => {
    expect(filterOptions(["a", "a", "b"], "")).toEqual(["a", "b"]);
    expect(filterOptions(["a", "b", "c"], "", 2)).toEqual(["a", "b"]);
  });
});

describe("keysIn and valuesOf", () => {
  it("lists the keys most used first and never a reserved one", () => {
    expect(keysIn(pairs)).toEqual(["env", "projeto"]);
    expect(keysIn(pairs, [])).toEqual(["env", "host", "projeto"]); // env and host are tied at 9
  });
  it("lists the values of a key most used first, then alphabetical", () => {
    expect(valuesOf(pairs, "env")).toEqual(["prod", "dev", "stage"]);
    expect(valuesOf(pairs, "projeto")).toEqual(["shop", "lab"]);
  });
  it("has no value for a key that is new", () => {
    expect(valuesOf(pairs, "novo")).toEqual([]);
  });
});

describe("labelsOf", () => {
  it("trims, drops rows without a key or a value, and the last repeated key wins", () => {
    expect(
      labelsOf([
        [" site ", " rio "],
        ["", "x"],
        ["empty", ""],
        ["role", "db"],
        ["role", "web"],
      ]),
    ).toEqual({ site: "rio", role: "web" });
  });
});

describe("colorOf", () => {
  it("is the pair's colour, or none while the list loads or for a colour outside the palette", () => {
    expect(colorOf(pairs, "env", "prod")).toBe("violet");
    expect(colorOf(pairs, "env", "dev")).toBe("");
    expect(colorOf(undefined, "env", "prod")).toBe("");
    expect(colorOf([pair("env", "x", 1, "red")], "env", "x")).toBe("");
  });
});
