// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { BEATS, forObject, tally, toBeats, type Beats } from "./heartbeatModel";

const answer = (state: string, ms: number[], host?: string): Beats => ({
  host,
  at: state.split("").map((_, i) => 1_000 + i * 60),
  state,
  ms,
});

describe("toBeats", () => {
  it("is as many bars as asked, the last result at the right, unknown before the first", () => {
    const bars = toBeats(answer("udu", [20, 30, 25]), 5);
    expect(bars.map((b) => b.state)).toEqual(["unknown", "unknown", "up", "down", "up"]);
    expect(bars[2]?.at).toBe(1_000);
    expect(bars[0]?.at).toBeNull();
  });

  it("keeps the last n when there are more", () => {
    const bars = toBeats(answer("uuuudu", [1, 1, 1, 1, 1, 1]), 3);
    expect(bars.map((b) => b.state)).toEqual(["up", "down", "up"]);
    expect(bars[0]?.at).toBe(1_000 + 3 * 60);
  });

  it("is all unknown for a check with no answer", () => {
    const bars = toBeats(undefined);
    expect(bars).toHaveLength(BEATS);
    expect(new Set(bars.map((b) => b.state))).toEqual(new Set(["unknown"]));
  });

  it("marks a maintenance result, and a down one has no time taken", () => {
    const bars = toBeats(answer("dm", [5000, 40]), 2);
    expect(bars.map((b) => b.state)).toEqual(["down", "maintenance"]);
    expect(bars[0]?.ms).toBeNull();
  });

  it("calls a result slow only when it is far above the usual and not just a quick check doubling", () => {
    const usual = Array(8).fill(100);
    expect(toBeats(answer("uuuuuuuuu", [...usual, 1250]), 9).at(-1)?.state).toBe("slow");
    expect(toBeats(answer("uuuuuuuuu", [...usual, 250]), 9).at(-1)?.state).toBe("up"); // under 3 x 100
    const quick = Array(8).fill(5);
    expect(toBeats(answer("uuuuuuuuu", [...quick, 40]), 9).at(-1)?.state).toBe("up"); // under the floor
  });
});

describe("tally", () => {
  it("counts every state", () => {
    expect(tally(toBeats(answer("uudmu", [10, 10, 0, 10, 10]), 7))).toEqual({ up: 3, slow: 0, down: 1, maintenance: 1, unknown: 2 });
  });
});

describe("forObject", () => {
  const all = { "12": answer("u", [10]), "13": answer("u", [10], "web1") };
  it("finds a check by its id and a host by its host check", () => {
    expect(forObject(all, "check:12")).toBe(all["12"]);
    expect(forObject(all, "host:web1")).toBe(all["13"]);
  });
  it("finds nothing for what has no strip", () => {
    expect(forObject(all, "host:db1")).toBeUndefined();
    expect(forObject(all, "target:x")).toBeUndefined();
    expect(forObject(undefined, "check:12")).toBeUndefined();
  });
});

describe("toBeats without padding", () => {
  it("is only the results there are, so a young check does not draw a row of empty marks", () => {
    const bars = toBeats(answer("udu", [20, 30, 25]), 30, false);
    expect(bars.map((b) => b.state)).toEqual(["up", "down", "up"]);
    expect(toBeats(undefined, 30, false)).toEqual([]);
    expect(toBeats(answer("u".repeat(40), Array(40).fill(1)), 30, false)).toHaveLength(30);
  });
  it("still pads to n when asked to, as the default", () => {
    expect(toBeats(answer("u", [5]), 4)).toHaveLength(4);
  });
});
