// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { cleanJson, jsonErrors, pathSteps } from "./jsonExpect";

describe("a path into a JSON answer", () => {
  it("counts the steps of the paths the server accepts", () => {
    expect(pathSteps("status")).toBe(1);
    expect(pathSteps("data.items[0].state")).toBe(4);
    expect(pathSteps("[0].id")).toBe(2);
    expect(pathSteps("a[1][2]")).toBe(3);
    expect(pathSteps('"build.number"')).toBe(1);
    expect(pathSteps('meta."a.b".c')).toBe(3);
    expect(pathSteps('"say \\"hi\\""')).toBe(1);
    expect(pathSteps("ключ.значение")).toBe(2);
    expect(pathSteps(Array(16).fill("a").join("."))).toBe(16);
  });
  it("refuses the rest", () => {
    for (const bad of ["", ".a", "a.", "a..b", "a[", "a[x]", "a[-1]", "a[]", "a]b", '"open', '""', "a b", "a.[0]", "[0]b", Array(17).fill("a").join("."), "a".repeat(257)]) {
      expect(pathSteps(bad), bad).toBeNull();
    }
  });
});

describe("the expectation", () => {
  it("is no expectation without a path", () => {
    expect(jsonErrors({})).toEqual({});
    expect(jsonErrors({ json_op: "equals" })).toEqual({});
    // A path emptied after a comparison was set leaves nothing to fix: the leftovers are dropped on save.
    expect(jsonErrors({ json_value: "x" })).toEqual({});
    expect(jsonErrors({ json_path: "  ", json_op: "less_than", json_value: "100" })).toEqual({});
    expect(cleanJson({ json_path: "", json_op: "less_than", json_value: "100" })).toEqual({});
  });
  it("wants a value for a comparison, a number for greater or less than", () => {
    expect(jsonErrors({ json_path: "a" })).toEqual({});
    expect(jsonErrors({ json_path: "a", json_op: "exists" })).toEqual({});
    expect(jsonErrors({ json_path: "a", json_op: "equals" })).toEqual({ json_value: "checkform.json_value_needed" });
    expect(jsonErrors({ json_path: "a", json_op: "equals", json_value: "ok" })).toEqual({});
    expect(jsonErrors({ json_path: "a", json_op: "greater_than", json_value: "many" })).toEqual({ json_value: "checkform.json_value_number" });
    expect(jsonErrors({ json_path: "a", json_op: "less_than", json_value: " 2.5 " })).toEqual({});
    // What the server refuses is refused here: a blank, hex, digit groups, a length in characters.
    for (const bad of ["   ", "0x10", "1_000", "Infinity", "1,5"]) {
      expect(jsonErrors({ json_path: "a", json_op: "greater_than", json_value: bad })).toEqual({ json_value: "checkform.json_value_number" });
    }
    expect(jsonErrors({ json_path: "a", json_op: "less_than", json_value: "1e3" })).toEqual({});
    expect(jsonErrors({ json_path: "a", json_op: "equals", json_value: "😀".repeat(200) })).toEqual({});
    expect(jsonErrors({ json_path: "a", json_op: "equals", json_value: "😀".repeat(201) })).toEqual({ json_value: "checkform.json_value_needed" });
    expect(jsonErrors({ json_path: "😀".repeat(257) })).toEqual({ json_path: "checkform.json_path_invalid" });
    expect(jsonErrors({ json_path: "a..b" })).toEqual({ json_path: "checkform.json_path_invalid" });
  });
  it("sends only what the server accepts", () => {
    expect(cleanJson({ url: "x", json_op: "equals", json_value: "1" })).toEqual({ url: "x" });
    expect(cleanJson({ json_path: "a", json_op: "exists", json_value: "stale" })).toEqual({ json_path: "a", json_op: "exists" });
    expect(cleanJson({ json_path: "a", json_op: "equals", json_value: "1" })).toEqual({ json_path: "a", json_op: "equals", json_value: "1" });
  });
});
