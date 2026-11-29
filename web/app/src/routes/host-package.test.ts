// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { noPackageKind } from "./host-package";

describe("noPackageKind", () => {
  it("says ping only for a host with nothing but pings", () => {
    expect(noPackageKind(["ping"], false)).toBe("ping");
    expect(noPackageKind(["ping", "ping"], false)).toBe("ping");
  });
  it("says checks only when it has other checks and no agent", () => {
    expect(noPackageKind(["ping", "http"], false)).toBe("checks");
    expect(noPackageKind(["tcp"], false)).toBe("checks");
  });
  it("stays none with an agent, or with nothing watching it", () => {
    expect(noPackageKind(["ping"], true)).toBe("none");
    expect(noPackageKind([], false)).toBe("none");
  });
});
