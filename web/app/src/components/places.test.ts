// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { places } from "./places";

describe("places", () => {
  it("leaves room for the More tab: at most four tabs on a phone, the rest are in its menu", () => {
    const tabs = places.filter((p) => p.phone);
    const more = places.filter((p) => !p.phone);
    expect(tabs.length).toBeLessThanOrEqual(4);
    expect(tabs.length + more.length).toBe(places.length);
    expect(more.map((p) => p.to)).toContain("/insights");
  });

  it("has no place of its own for Containers: it is a view of Hosts (spec 107)", () => {
    expect(places.map((p) => p.to)).not.toContain("/containers");
    expect(places.map((p) => p.to)).toContain("/hosts");
  });
});
