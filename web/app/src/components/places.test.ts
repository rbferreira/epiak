// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { placeText, places, shownPlaces } from "./places";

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

describe("shownPlaces", () => {
  it("has no place for the agent while none is on", () => {
    expect(shownPlaces(false).map((p) => p.to)).not.toContain("/conversations");
    expect(shownPlaces(true).map((p) => p.to)).not.toContain("/conversations");
  });
  it("adds the agent, named as the plugin names it, just before Settings", () => {
    const shown = shownPlaces(false, "Epibot");
    const at = shown.findIndex((p) => p.to === "/conversations");
    expect(shown[at + 1]?.to).toBe("/settings");
    const p = shown[at];
    if (!p) throw new Error("no agent place");
    expect(placeText(p, p.label, (k) => "catalog:" + k)).toBe("Epibot");
    const first = places.find((x) => x.to === "/");
    if (!first) throw new Error("no overview");
    expect(placeText(first, first.label, (k) => "catalog:" + k)).toBe("catalog:rail.overview");
  });
  it("keeps the agent off the phone's tabs, in its More menu", () => {
    expect(shownPlaces(false, "Epibot").find((p) => p.to === "/conversations")?.phone).toBeFalsy();
  });
});
