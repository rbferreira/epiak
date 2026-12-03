// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { settlingWords } from "./settlingModel";

describe("settlingWords", () => {
  const v = { settling: true, since: "2026-12-02T16:06:00Z", until: "2026-12-02T16:16:00Z", out: 4 };
  const now = Date.parse("2026-12-02T16:11:00Z");

  it("says when Epiak came back, until when it waits, and how many things are out", () => {
    expect(settlingWords(v, now, "pt-BR", "UTC")).toEqual({ since: "16:06", until: "16:16", count: 4 });
  });

  it("says nothing when not settling, or once the wait is over", () => {
    expect(settlingWords({ settling: false, out: 0 }, now, "en", "UTC")).toBeNull();
    expect(settlingWords(undefined, now, "en", "UTC")).toBeNull();
    expect(settlingWords(v, Date.parse("2026-12-02T16:16:00Z"), "en", "UTC")).toBeNull();
  });
});
