// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { lossText, minus } from "./health-score";

// A stand-in for t(): the key and the values it was given, so the test sees what would be written.
const t = (key: string, o?: Record<string, unknown>) => key + (o ? " " + JSON.stringify(o) : "");

describe("health score words", () => {
  it("names the figure each loss came from", () => {
    expect(lossText(t, { kind: "down", points: 100 })).toBe("healthscore.loss_down");
    expect(lossText(t, { kind: "availability", points: 19, value: 98.1 })).toBe('healthscore.loss_availability {"value":"98.1%"}');
    expect(lossText(t, { kind: "temperature", points: 14, value: 84 })).toBe('healthscore.loss_temperature {"value":"84 °C"}');
    expect(lossText(t, { kind: "latency", points: 12, value: 0.03, usual: 0.01, ratio: 3 })).toBe(
      'healthscore.loss_latency {"ratio":"3","now":"30 ms","usual":"10 ms"}',
    );
  });
  it("says when the usual latency is the minimum it was counted from", () => {
    expect(lossText(t, { kind: "latency", points: 20, value: 0.03, usual: 0.005, ratio: 6, floor: true })).toBe(
      'healthscore.loss_latency_floor {"ratio":"6","now":"30 ms","usual":"5 ms"}',
    );
  });
  it("writes points with a minus sign", () => {
    expect(minus(12)).toBe("−12");
    expect(minus(12.5)).toBe("−12.5");
    expect(minus(0.047)).toBe("−0.047");
  });
});
