// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { noteServerDate, serverNow } from "./clock";

describe("the server's clock", () => {
  const browser = Date.parse("2026-12-21T10:00:00Z");

  it("is the browser's when they agree to the second", () => {
    noteServerDate("Mon, 21 Dec 2026 10:00:01 GMT", browser);
    expect(serverNow(browser)).toBe(browser);
  });

  it("follows the server when the browser is ahead or behind", () => {
    noteServerDate("Mon, 21 Dec 2026 09:58:30 GMT", browser); // the browser is 90 s ahead
    expect(serverNow(browser)).toBe(browser - 90_000);
    noteServerDate("Mon, 21 Dec 2026 10:02:00 GMT", browser); // and now 2 min behind
    expect(serverNow(browser + 5_000)).toBe(browser + 125_000);
  });

  it("keeps what it knew when an answer has no date, or one it cannot read", () => {
    noteServerDate("Mon, 21 Dec 2026 10:02:00 GMT", browser);
    noteServerDate(null, browser);
    noteServerDate("soon", browser);
    expect(serverNow(browser)).toBe(browser + 120_000);
    noteServerDate("Mon, 21 Dec 2026 10:00:00 GMT", browser);
  });
});
