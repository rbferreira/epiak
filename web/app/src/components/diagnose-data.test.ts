// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { finished, readiness, runnable, validUnit } from "./diagnose-data";

describe("validUnit", () => {
  it.each([
    ["nginx.service", true],
    ["getty@tty1.service", true],
    ["systemd-journald", true],
    ["", false],
    ["-f", false],
    ["a b", false],
    ["a;b", false],
    ["$(id)", false],
    ["a".repeat(121), false],
    ["a".repeat(120), true],
  ])("%s -> %s", (s, ok) => expect(validUnit(s)).toBe(ok));
});

describe("readiness", () => {
  it("tells apart no agent, offline, too old and ready", () => {
    expect(readiness(null)).toBe("no_agent");
    expect(readiness({ connected: false, diagnostics: ["disk"] })).toBe("offline");
    expect(readiness({ connected: true, diagnostics: [] })).toBe("unsupported");
    expect(readiness({ connected: true })).toBe("unsupported");
    expect(readiness({ connected: true, diagnostics: ["disk"] })).toBe("ready");
  });
  it("offers only what the agent lists, in catalog order", () => {
    expect(runnable({ connected: true, diagnostics: ["service", "disk", "other"] }).map((d) => d.name)).toEqual(["disk", "service"]);
  });
});

describe("run state", () => {
  it("finished", () => {
    expect(finished(undefined)).toBe(false);
    expect(finished("sent")).toBe(false);
    expect(finished("running")).toBe(false);
    expect(finished("done")).toBe(true);
    expect(finished("agent_offline")).toBe(true);
  });
});
