// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { batchKeys, planEventId } from "./live";

describe("batchKeys", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("flushes the keys of every change in the burst, once, without repeats", () => {
    const flush = vi.fn();
    const b = batchKeys(flush, 300);
    b.add([["overview"], ["check"]]);
    vi.advanceTimersByTime(100);
    b.add([["overview"], ["incident"]]);
    vi.advanceTimersByTime(299);
    expect(flush).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(flush).toHaveBeenCalledTimes(1);
    expect(flush.mock.calls[0]?.[0]).toEqual([["overview"], ["check"], ["incident"]]);
  });

  it("starts empty after a flush, and cancel drops what is waiting", () => {
    const flush = vi.fn();
    const b = batchKeys(flush, 300);
    b.add([["a"]]);
    vi.advanceTimersByTime(300);
    b.add([["b"]]);
    vi.advanceTimersByTime(300);
    expect(flush.mock.calls.map((c) => c[0])).toEqual([[["a"]], [["b"]]]);
    b.add([["c"]]);
    b.cancel();
    vi.advanceTimersByTime(1000);
    expect(flush).toHaveBeenCalledTimes(2);
  });
});

describe("planEventId", () => {
  it("reads a positive integer id and ignores anything else", () => {
    expect(planEventId('{"id":42}')).toBe(42);
    expect(planEventId('{"id":0}')).toBeNull();
    expect(planEventId('{"id":"bad"}')).toBeNull();
    expect(planEventId("not json")).toBeNull();
  });
});
