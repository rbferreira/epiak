// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { nextValue } from "./Segmented";

describe("nextValue", () => {
  const order = ["light", "system", "dark"] as const;
  it("moves with the arrow keys and wraps around", () => {
    expect(nextValue(order, "light", "ArrowRight")).toBe("system");
    expect(nextValue(order, "dark", "ArrowRight")).toBe("light");
    expect(nextValue(order, "light", "ArrowLeft")).toBe("dark");
    expect(nextValue(order, "system", "ArrowUp")).toBe("light");
  });
  it("ignores other keys", () => {
    expect(nextValue(order, "light", "Enter")).toBeNull();
  });
});
