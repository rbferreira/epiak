// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { kernelFaultSay, type KernelFaultView } from "./kernelFaultModel";

const base: KernelFaultView = { host: "pve2", flag: "warning", fault: "mm/x.c:12", release: "7.0.14-32-pve", several: false, accepted: null };

describe("kernelFaultSay", () => {
  it("says nothing for an incident that is not a kernel fault", () => {
    expect(kernelFaultSay(null, true)).toBeNull();
    expect(kernelFaultSay(undefined, false)).toBeNull();
  });
  it("offers to accept one fault read on one kernel, while the incident is open", () => {
    expect(kernelFaultSay(base, true)).toBe("offer");
    expect(kernelFaultSay(base, false)).toBeNull();
  });
  it("says why it cannot be accepted", () => {
    expect(kernelFaultSay({ ...base, fault: "", release: "", several: true }, true)).toBe("several");
    expect(kernelFaultSay({ ...base, fault: "", release: "" }, true)).toBe("unread");
    expect(kernelFaultSay({ ...base, release: "" }, true)).toBe("unread");
  });
  it("shows an acceptance in force on an open or a closed incident", () => {
    const accepted = { ...base, accepted: { by: "alex", at: "2026-12-11T10:00:00Z", fault: base.fault, release: base.release } };
    expect(kernelFaultSay(accepted, false)).toBe("accepted");
    expect(kernelFaultSay(accepted, true)).toBe("accepted");
  });
});
