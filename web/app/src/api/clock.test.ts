// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from "vitest";
import { forgetServerDate, noteServerDate, serverNow } from "./clock";

describe("the server's clock", () => {
  const browser = Date.parse("2026-12-21T10:00:00Z");
  beforeEach(forgetServerDate);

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
  });

  it("ignores an answer from a cache, or one older than the last it took", () => {
    noteServerDate("Mon, 21 Dec 2026 10:02:00 GMT", browser);
    noteServerDate("Mon, 21 Dec 2026 09:40:00 GMT", browser, 0, true); // it has an Age
    noteServerDate("Mon, 21 Dec 2026 09:40:00 GMT", browser); // a Date from an old fill
    expect(serverNow(browser)).toBe(browser + 120_000);
  });

  it("keeps the answer that took the least time, until the window is over", () => {
    noteServerDate("Mon, 21 Dec 2026 10:02:00 GMT", browser, 20);
    noteServerDate("Mon, 21 Dec 2026 10:02:30 GMT", browser + 30_000, 900); // slower: a worse measure
    expect(serverNow(browser + 30_000)).toBe(browser + 30_000 + 120_000 + 10);
    noteServerDate("Mon, 21 Dec 2026 10:02:10 GMT", browser + 10_000, 5); // faster: it replaces it
    expect(serverNow(browser + 10_000)).toBe(browser + 10_000 + 120_002.5);
    noteServerDate("Mon, 21 Dec 2026 10:10:00 GMT", browser + 6 * 60_000, 900); // a new window
    expect(serverNow(browser + 6 * 60_000)).toBe(browser + 6 * 60_000 + 240_000 + 450);
  });
});
