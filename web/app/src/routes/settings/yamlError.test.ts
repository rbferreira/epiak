// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { lineOf, offsetOfLine } from "./yamlError";

describe("lineOf", () => {
  it("reads the line yaml reports, syntax or unknown field", () => {
    expect(lineOf("yaml: line 3: did not find expected key")).toBe(3);
    expect(lineOf("yaml: unmarshal errors:\n  line 12: field uri not found in type configio.Target")).toBe(12);
  });
  it("names no line for an object error, nor for a missing detail", () => {
    expect(lineOf("target bad: url must be http or https")).toBeNull();
    expect(lineOf(undefined)).toBeNull();
    expect(lineOf(42)).toBeNull();
  });
  it("ignores a line 0", () => {
    expect(lineOf("line 0: nothing")).toBeNull();
  });
});

describe("offsetOfLine", () => {
  const text = "a: 1\nb: 2\nc: 3";
  it("starts line 1 at 0 and each next line after its newline", () => {
    expect(offsetOfLine(text, 1)).toBe(0);
    expect(offsetOfLine(text, 2)).toBe(5);
    expect(text.slice(offsetOfLine(text, 3))).toBe("c: 3");
  });
  it("falls back to the end for a line past the text", () => {
    expect(offsetOfLine(text, 9)).toBe(text.length);
  });
});
