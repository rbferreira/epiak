// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { stamp } from "./Time";

describe("stamp", () => {
  it("names UTC when the user chose it", () => {
    expect(stamp("2026-11-13T08:54:10Z", "en", "UTC")).toBe("Nov 13, 2026, 8:54:10 AM UTC");
  });
  it("names the browser's zone otherwise, never leaving the time bare", () => {
    expect(stamp("2026-11-13T08:54:10Z", "en").trim()).toMatch(/\d:\d\d:\d\d.* \S+$/);
  });
});
