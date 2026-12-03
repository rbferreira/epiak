// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { asRuleSeverity, worstSeverity } from "./problemRule";

describe("problemRule", () => {
  it("narrows open problem severities and ignores info or unknown values", () => {
    expect(asRuleSeverity("critical")).toBe("critical");
    expect(asRuleSeverity("high")).toBe("high");
    expect(asRuleSeverity("medium")).toBe("medium");
    expect(asRuleSeverity("low")).toBe("low");
    expect(asRuleSeverity("info")).toBeUndefined();
    expect(asRuleSeverity("resolved")).toBeUndefined();
    expect(asRuleSeverity(null)).toBeUndefined();
    expect(asRuleSeverity(undefined)).toBeUndefined();
  });

  it("picks the worst open severity across candidates", () => {
    expect(worstSeverity([])).toBeUndefined();
    expect(worstSeverity(["info", undefined, null])).toBeUndefined();
    expect(worstSeverity(["low", "medium"])).toBe("medium");
    expect(worstSeverity(["medium", "high", "low"])).toBe("high");
    expect(worstSeverity(["high", "critical", "medium"])).toBe("critical");
  });
});
