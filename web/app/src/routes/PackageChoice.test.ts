// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { choices, gigabytes } from "./PackageChoice";

describe("package choice", () => {
  it("offers Epiak's choice, Linux, Windows and none", () => {
    expect([...choices]).toEqual(["auto", "linux", "windows", "none"]);
  });
  it("writes disk in gigabytes, finer under one", () => {
    expect(gigabytes(152_000_000)).toBe("0.15");
    expect(gigabytes(16_500_000_000)).toBe("16.5");
  });
});
