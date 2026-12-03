// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { containersAddress, statusPagesAddress } from "./movedPlaces";

describe("containersAddress", () => {
  it("opens the containers view of Hosts", () => {
    expect(containersAddress("")).toBe("/hosts?view=containers");
  });
  it("keeps the containers' own view and search", () => {
    const to = containersAddress("?view=stopped&q=web");
    const q = new URLSearchParams(to.split("?")[1]);
    expect(to.startsWith("/hosts?")).toBe(true);
    expect(q.get("view")).toBe("containers");
    expect(q.get("show")).toBe("stopped");
    expect(q.get("q")).toBe("web");
  });
  it("keeps a search with spaces and symbols whole", () => {
    const q = new URLSearchParams(containersAddress("?q=a%20b%26c").split("?")[1]);
    expect(q.get("q")).toBe("a b&c");
  });
});

describe("statusPagesAddress", () => {
  it("goes to the third choice of Charts and keeps the query string", () => {
    expect(statusPagesAddress("")).toBe("/charts/status-pages");
    expect(statusPagesAddress("?x=1")).toBe("/charts/status-pages?x=1");
  });
});
