// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { dayTime, formatDay, formatTime, relative, stamp, usableZone } from "./Time";

describe("stamp", () => {
  it("names UTC when the user chose it", () => {
    expect(stamp("2026-11-13T08:54:10Z", "en", "UTC")).toBe("Nov 13, 2026, 8:54:10 AM UTC");
  });
  it("names the browser's zone otherwise, never leaving the time bare", () => {
    expect(stamp("2026-11-13T08:54:10Z", "en").trim()).toMatch(/\d:\d\d:\d\d.* \S+$/);
  });
});

describe("dayTime", () => {
  it("leaves no seconds behind in a language that does not separate the time with a colon", () => {
    expect(dayTime("2026-12-03T07:37:59Z", "fi", "UTC", Date.parse("2026-12-10T00:00:00Z"))).not.toContain("59");
  });

  const now = Date.parse("2026-12-03T08:16:00Z");

  it("omits seconds and the year within the same calendar year", () => {
    expect(dayTime("2026-12-03T07:37:59Z", "pt-BR", "UTC", now)).toBe("03/12 07:37");
  });

  it("includes the year when the instant is in another calendar year, still without seconds", () => {
    expect(dayTime("2029-03-07T08:15:54Z", "pt-BR", "UTC", now)).toBe("07/03/2029 08:15");
    expect(dayTime("2027-01-01T00:00:00Z", "pt-BR", "UTC", now)).toBe("01/01/2027 00:00");
  });
});

describe("relative", () => {
  const now = Date.parse("2026-12-03T08:16:00Z");

  it("formats past and future instants", () => {
    expect(relative("2026-12-03T07:37:00Z", now, "en")).toMatch(/39 min\. ago/i);
    expect(relative("2026-12-03T10:16:00Z", now, "en")).toMatch(/in 2 hr/i);
    expect(relative("2029-12-03T08:16:00Z", now, "en")).toMatch(/in 3 yr/i);
  });
});

describe("usableZone", () => {
  it("keeps a real zone and drops a half-typed one, so formatting never throws", () => {
    expect(usableZone("America/Sao_Paulo")).toBe("America/Sao_Paulo");
    expect(usableZone("America/Sao_Paul")).toBeUndefined();
    expect(() => formatTime("2026-11-13T08:54:10Z", "en", usableZone("America/Sao_Paul"))).not.toThrow();
  });
});

describe("formatDay", () => {
  it("is the whole date, not its first word", () => {
    expect(formatDay("2026-12-15T08:54:10Z", "en", "UTC")).toBe("Dec 15, 2026");
    expect(formatDay("2026-12-15T08:54:10Z", "pt-BR", "UTC")).toBe("15 de dez. de 2026");
  });
});
