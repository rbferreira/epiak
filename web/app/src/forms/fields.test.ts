// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { formatDuration, parseDuration } from "./fields";

describe("durations", () => {
  it("are written with small units, zero as a dash", () => {
    expect(formatDuration(90)).toBe("1m 30s");
    expect(formatDuration(86400 + 3600)).toBe("1d 1h");
    expect(formatDuration(0)).toBe("—");
  });
  it("are read from seconds or units", () => {
    expect(parseDuration("90")).toBe(90);
    expect(parseDuration("1m 30s")).toBe(90);
    expect(parseDuration("2h")).toBe(7200);
    expect(parseDuration(" 1d2h ")).toBe(93600);
  });
  it("refuse what is not a duration", () => {
    expect(parseDuration("")).toBeNull();
    expect(parseDuration("soon")).toBeNull();
    expect(parseDuration("5x")).toBeNull();
  });
});
