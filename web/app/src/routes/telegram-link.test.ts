// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { linkOpen } from "./telegram-link";

describe("linkOpen", () => {
  const issued = { url: "https://t.me/epiak_bot?start=abc", expires_at: "2026-11-15T12:15:00Z" };
  const at = (iso: string) => Date.parse(iso);

  it("is closed when nothing was issued", () => {
    expect(linkOpen(null, at("2026-11-15T12:00:00Z"))).toBe(false);
  });

  it("is open until the expiry and closed from it on", () => {
    expect(linkOpen(issued, at("2026-11-15T12:14:59Z"))).toBe(true);
    expect(linkOpen(issued, at("2026-11-15T12:15:00Z"))).toBe(false);
    expect(linkOpen(issued, at("2026-11-15T12:30:00Z"))).toBe(false);
  });

  it("is closed for a time that does not parse", () => {
    expect(linkOpen({ url: issued.url, expires_at: "soon" }, at("2026-11-15T12:00:00Z"))).toBe(false);
  });
});
