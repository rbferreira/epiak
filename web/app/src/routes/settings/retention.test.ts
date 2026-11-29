// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { retentionLoss, type Retention } from "./retention";

const now = new Date("2026-10-26T12:00:00Z");
const cur: Retention = { raw_retention_days: 30, total_retention_days: 1825, history_retention_days: null };
const storage = { raw_oldest: "2026-10-01T00:00:00Z", levels: [{ resolution: "1h", oldest: "2025-01-01T00:00:00Z" }] };

describe("retentionLoss", () => {
  it("says nothing for a longer retention", () => {
    expect(retentionLoss(cur, { ...cur, raw_retention_days: 60 }, storage, now)).toEqual([]);
  });
  it("names the date before which metrics go, when data that old exists", () => {
    expect(retentionLoss(cur, { ...cur, raw_retention_days: 7 }, storage, now)).toEqual([{ what: "raw", before: new Date("2026-10-19T12:00:00Z") }]);
    expect(retentionLoss(cur, { ...cur, raw_retention_days: 28 }, storage, now)).toEqual([]); // nothing that old yet
  });
  it("counts history from the total while it follows it", () => {
    const out = retentionLoss(cur, { ...cur, total_retention_days: 365 }, storage, now);
    expect(out.map((l) => l.what)).toEqual(["total", "history"]);
    expect(retentionLoss(cur, { ...cur, total_retention_days: 365, history_retention_days: 1825 }, storage, now).map((l) => l.what)).toEqual(["total"]);
  });
});
