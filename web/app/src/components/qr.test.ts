// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { encodeQR, formatBits, rsDivisor, rsRemainder, versionBits } from "./qr";

describe("qr", () => {
  it("computes Reed-Solomon codewords as the standard's worked example (HELLO WORLD, 1-M)", () => {
    const data = [32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17];
    expect(rsRemainder(data, rsDivisor(10))).toEqual([196, 35, 39, 119, 235, 215, 231, 226, 93, 23]);
  });

  it("writes the format and version bits of the tables", () => {
    expect(formatBits(0)).toBe(0b101010000010010);
    expect(formatBits(7)).toBe(0b100101010100000);
    expect(versionBits(7)).toBe(0b000111110010010100);
    expect(versionBits(40)).toBe(0b101000110001101001);
  });

  const readFormat = (m: boolean[][]) => {
    // The first copy, around the top-left finder, in the order it was written.
    const cells: [number, number][] = [];
    for (let i = 0; i <= 5; i++) cells.push([8, i]);
    cells.push([8, 7], [8, 8], [7, 8]);
    for (let i = 9; i < 15; i++) cells.push([14 - i, 8]);
    return cells.reduce((acc, [x, y], i) => acc | ((m[y]?.[x] ? 1 : 0) << i), 0);
  };

  it.each([
    ["short", "otpauth://totp/Epiak:ana?secret=JBSWY3DPEHPK3PXP&issuer=Epiak"],
    ["a real link", "otpauth://totp/Epiak%3Aadmin?algorithm=SHA1&digits=6&issuer=Epiak&period=30&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"],
    ["a long user name", "otpauth://totp/Epiak%3A" + "a".repeat(64) + "?algorithm=SHA1&digits=6&issuer=Epiak&period=30&secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"],
  ])("draws a well-formed symbol: %s", (_name, text) => {
    const m = encodeQR(text);
    const size = m.length;
    expect((size - 17) % 4).toBe(0);
    expect(m.every((row) => row.length === size)).toBe(true);
    // Finders: dark corners, a light ring, a dark centre.
    for (const [x, y] of [[0, 0], [size - 7, 0], [0, size - 7]] as const) {
      expect(m[y]?.[x]).toBe(true);
      expect(m[y + 1]?.[x + 1]).toBe(false);
      expect(m[y + 3]?.[x + 3]).toBe(true);
    }
    // Timing pattern and the dark module.
    for (let i = 8; i < size - 8; i++) expect(m[6]?.[i]).toBe(i % 2 === 0);
    expect(m[size - 8]?.[8]).toBe(true);
    // The format bits name level M and one of the eight masks, as written.
    const f = readFormat(m);
    expect([0, 1, 2, 3, 4, 5, 6, 7].map(formatBits)).toContain(f);
    // Roughly half the data is dark: a mask was applied.
    const dark = m.flat().filter(Boolean).length / (size * size);
    expect(dark).toBeGreaterThan(0.35);
    expect(dark).toBeLessThan(0.65);
  });

  it("picks the smallest version that holds the text", () => {
    expect(encodeQR("a".repeat(14)).length).toBe(21); // version 1-M holds 14 bytes
    expect(encodeQR("a".repeat(15)).length).toBe(25);
  });
});
