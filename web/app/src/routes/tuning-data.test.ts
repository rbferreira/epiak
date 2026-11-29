// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { ruleValues, tuningLine, type Rules, type Suggestion } from "./tuning-data";

const base: Suggestion = {
  kind: "confirmation",
  object: { key: "check:1", name: "web · http" },
  current: 60,
  proposed: 120,
  unit: "s",
  incidents: 5,
  flapping: 1,
  short: 3,
  avoided: 2,
  link: "/checks/1",
};

const rules: Rules = {
  window_s: 2_592_000,
  short_s: 600,
  min_incidents: 3,
  confirm_min_s: 120,
  confirm_max_s: 600,
  for_short_s: 900,
  for_max_s: 900,
  value_step: 0.1,
};

describe("tuningLine", () => {
  it("words each kind with its own sentence", () => {
    expect(tuningLine(base, "en").key).toBe("tuning.confirmation");
    expect(tuningLine({ ...base, kind: "threshold_duration", unit: "s" }, "en").key).toBe("tuning.duration");
    expect(tuningLine({ ...base, kind: "threshold_value", unit: "value", avoided: null }, "en").key).toBe("tuning.value");
  });

  it("carries the counts and the object name", () => {
    expect(tuningLine(base, "en").values).toEqual({
      object: "web · http",
      current: "60",
      proposed: "120",
      incidents: 5,
      flapping: 1,
      avoided: 2,
    });
  });

  it("counts zero avoided for a value suggestion, which has none", () => {
    expect(tuningLine({ ...base, kind: "threshold_value", unit: "value", avoided: null }, "en").values.avoided).toBe(0);
  });

  it("formats a fractional value in the reader's language", () => {
    const v = tuningLine({ ...base, kind: "threshold_value", unit: "value", current: 80, proposed: 88.5, avoided: null }, "pt-BR");
    expect(v.values.proposed).toBe("88,5");
  });
});

describe("ruleValues", () => {
  it("states the constants in the units people read them in", () => {
    expect(ruleValues(rules)).toEqual({ days: 30, short: 10, min: 3, confirm: 600, forMax: 900, step: 10 });
  });
});
