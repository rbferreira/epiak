// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { incidentLinks } from "./Incident";

// #424: every incident is about a host, so its page always leads there.
describe("incidentLinks", () => {
  it("leads to the host of a limit on a series, which has no screen of its own", () => {
    expect(incidentLinks("threshold:9/0123456789abcdef", "web 1")).toEqual({ object: null, host: "/hosts/web%201" });
  });
  it("leads to a check's page and to its host", () => {
    expect(incidentLinks("check:12", "web1")).toEqual({ object: "/checks/12", host: "/hosts/web1" });
  });
  it("offers a host's page once, not as its object and again as its host", () => {
    expect(incidentLinks("host:web1", "web1")).toEqual({ object: null, host: "/hosts/web1" });
    expect(incidentLinks("agent:web1", "web1")).toEqual({ object: null, host: "/hosts/web1" });
  });
  it("keeps the object's link when the host cannot be told", () => {
    expect(incidentLinks("check:12", undefined)).toEqual({ object: "/checks/12", host: null });
    expect(incidentLinks("threshold:9/ab", undefined)).toEqual({ object: null, host: null });
  });
});
