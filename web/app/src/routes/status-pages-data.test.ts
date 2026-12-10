// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { blankEntry, blockDay, complete, level, percent, splitPages, type StatusPage } from "./status-pages-data";

describe("level", () => {
  it("classifies a day", () => {
    expect(level(null)).toBe("none");
    expect(level(100)).toBe("ok");
    expect(level(99.9)).toBe("ok");
    expect(level(99)).toBe("partial");
    expect(level(94.9)).toBe("bad");
    expect(level(0)).toBe("bad");
  });
});

describe("blockDay", () => {
  it("counts back from the day of the answer", () => {
    expect(blockDay("2026-11-15T10:00:00Z", 89, 90)).toBe("2026-11-15");
    expect(blockDay("2026-11-15T10:00:00Z", 88, 90)).toBe("2026-11-14");
    expect(blockDay("2026-11-02T10:00:00Z", 87, 90)).toBe("2026-10-31");
  });
});

describe("percent", () => {
  it("never rounds a failure up to 100", () => {
    expect(percent(null)).toBe("–");
    expect(percent(100)).toBe("100%");
    expect(percent(99.999)).toBe("99.99%");
    expect(percent(99.396, "pt-BR")).toBe("99,39%");
    expect(percent(95)).toBe("95.00%");
  });
});

describe("complete", () => {
  const ok = { ...blankEntry(), ref: "web1", display_name: "Site" };
  it("needs a name and named entries", () => {
    expect(complete("Services", [ok])).toBe(true);
    expect(complete(" ", [ok])).toBe(false);
    expect(complete("Services", [])).toBe(false);
    expect(complete("Services", [{ ...ok, display_name: "" }])).toBe(false);
    expect(complete("Services", [{ ...ok, ref: "" }])).toBe(false);
  });
});

describe("splitPages", () => {
  it("keeps revoked pages apart", () => {
    const p = (id: number, revoked: string | null): StatusPage => ({ id, name: "n", open: false, linked: true, entries: [], revoked_at: revoked });
    const r = splitPages([p(1, null), p(2, "2026-11-01T00:00:00Z")]);
    expect(r.live.map((x) => x.id)).toEqual([1]);
    expect(r.revoked.map((x) => x.id)).toEqual([2]);
  });
});
