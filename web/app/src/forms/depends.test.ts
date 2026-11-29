// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { checkIdOf, optionText, pick, refPath, type Candidate } from "./depends";

const host: Candidate = { ref: "db1", kind: "host", label: "db1" };
const target: Candidate = { ref: "target:db1", kind: "target", label: "db1" };
const options: Candidate[] = [host, { ref: "check:7", kind: "check", label: "db1/sql" }, target];

describe("depends", () => {
  it("reads the id of a check reference only", () => {
    expect(checkIdOf("check:7")).toBe(7);
    expect(checkIdOf("db1")).toBeNull();
    expect(checkIdOf("target:x")).toBeNull();
  });
  it("tells a target from a host of the same name", () => {
    expect(optionText(host)).toBe("db1");
    expect(optionText(target)).toBe("target:db1");
    expect(pick(options, " target:db1 ")?.ref).toBe("target:db1");
    expect(pick(options, "db1/sql")?.ref).toBe("check:7");
    expect(pick(options, "nope")).toBeUndefined();
  });
  it("links hosts and checks", () => {
    expect(refPath("web 1")).toBe("/hosts/web%201");
    expect(refPath("check:7")).toBe("/checks/7");
    expect(refPath("target:x")).toBeNull();
  });
});
