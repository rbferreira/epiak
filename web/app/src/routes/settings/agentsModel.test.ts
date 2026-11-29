// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { inView, reasons, sorted, viewCounts, type AgentRow, type UpdateRow } from "./agentsModel";

const ok: AgentRow = { host: "b", version: "v0.0.41", behind: false, connected: true, last_seen_at: null };
const silent: AgentRow = { host: "ic", version: "v0.0.3", behind: true, connected: false, last_seen_at: "2026-10-28T04:37:29Z" };
const behind: AgentRow = { host: "a", version: "v0.0.40", behind: true, connected: true, last_seen_at: null };
const failed: UpdateRow = { host: "c", state: "failed" };
const broke: AgentRow = { ...ok, host: "c" };
const last = (h: string) => (h === "c" ? failed : undefined);

describe("agent views", () => {
  it("say why an agent needs someone", () => {
    expect(reasons(silent)).toEqual(["silent", "behind"]);
    expect(reasons(broke, failed)).toEqual(["failed"]);
    expect(reasons(ok, { host: "b", state: "done" })).toEqual([]);
  });
  it("split the agents, the silent first", () => {
    const all = [ok, silent, behind, broke];
    expect(viewCounts(all, last)).toEqual({ attention: 3, current: 1, all: 4 });
    expect(sorted(all, last).map((a) => a.host)).toEqual(["ic", "a", "c", "b"]);
    expect(all.filter((a) => inView(a, last(a.host), "current")).map((a) => a.host)).toEqual(["b"]);
  });
});
