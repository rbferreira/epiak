// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetServerDate, noteServerDate } from "../api/clock";
import { useNow } from "./useNow";

beforeEach(() => {
  vi.useFakeTimers();
  forgetServerDate();
});
afterEach(() => {
  vi.useRealTimers();
  forgetServerDate();
});

describe("useNow", () => {
  it("is the present by the server's clock, at first and at every tick", () => {
    const browser = Date.parse("2026-12-21T10:00:00Z");
    vi.setSystemTime(browser);
    noteServerDate("Mon, 21 Dec 2026 10:03:00 GMT", browser); // the browser is 3 min behind
    const { result } = renderHook(() => useNow());
    expect(result.current).toBe(browser + 180_000);
    act(() => {
      vi.advanceTimersByTime(30_000);
    });
    expect(result.current).toBe(browser + 30_000 + 180_000);
  });
});
