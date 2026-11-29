// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { refLink } from "./ProbableCause";

describe("refLink", () => {
  it("links each kind of evidence to its screen", () => {
    expect(refLink("incident:41", false)).toBe("/incidents/41");
    expect(refLink("chart:db-01/memory@1793000000", false)).toBe("/hosts/db-01");
    expect(refLink("chart:a b/cpu@1", false)).toBe("/hosts/a%20b");
    expect(refLink("host_event:db-01/17", false)).toBe("/hosts/db-01");
  });
  it("links the audit log for administrators only", () => {
    expect(refLink("audit:7", true)).toBe("/settings/audit");
    expect(refLink("audit:7", false)).toBeNull();
  });
  it("leaves unknown evidence without a link", () => {
    expect(refLink("thing:1", true)).toBeNull();
    expect(refLink("chart:nohost", true)).toBeNull();
  });
});
