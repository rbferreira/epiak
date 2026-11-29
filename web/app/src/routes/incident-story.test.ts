// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { affected, story, type StoryEvent, type StoryNotice } from "./incident-story";

const ev = (at: string, kind: string, detail: Record<string, unknown> = {}): StoryEvent => ({ at, kind, actor: "", detail });
const sent = (at: string, event: string, channel = "alerts", state: StoryNotice["state"] = "sent"): StoryNotice => ({
  channel,
  channel_kind: "telegram",
  event,
  state,
  created_at: at,
});

describe("story", () => {
  it("gives each notice its own channels, and a run of reminders one line", () => {
    const lines = story(
      [
        ev("2026-10-16T06:00:00Z", "opened"),
        ev("2026-10-16T06:00:00Z", "notified", { event: "opened" }),
        ev("2026-10-16T06:30:00Z", "reminder"),
        ev("2026-10-16T06:30:00Z", "notified", { event: "reminder" }),
        ev("2026-10-16T07:00:00Z", "reminder"),
        ev("2026-10-16T07:00:01Z", "notified", { event: "reminder" }),
        ev("2026-10-16T07:10:00Z", "acknowledged"),
      ],
      [
        sent("2026-10-16T06:00:00Z", "opened"),
        sent("2026-10-16T06:00:00Z", "opened", "hook"),
        sent("2026-10-16T06:30:00Z", "reminder"),
        sent("2026-10-16T07:00:01Z", "reminder", "alerts", "failed"),
      ],
    );
    expect(lines.map((l) => l.event.kind)).toEqual(["opened", "notified", "notified", "acknowledged"]);
    expect(lines[1]?.notices.map((n) => n.channel)).toEqual(["alerts", "hook"]);
    expect(lines[2]?.count).toBe(2);
    expect(lines[2]?.until).toBe("2026-10-16T07:00:01Z");
    expect(lines[2]?.notices).toHaveLength(1);
    expect(lines[2]?.notices[0]?.state).toBe("failed");
  });
});

describe("affected", () => {
  it("counts a host and its agent once, and leaves the incident's own object out", () => {
    const imp = (object: string, name: string, recovered: string | null = null) => ({ object, name, since: "2026-10-17T20:43:54Z", recovered_at: recovered });
    const list = affected(
      [
        imp("agent:coolify", "coolify"),
        imp("host:coolify", "coolify"),
        imp("agent:pve2", "pve2"),
        imp("host:app-node2", "app-node2", "2026-10-17T20:45:00Z"),
        imp("host:vpn", "vpn"),
      ],
      "pve2",
    );
    expect(list.map((a) => [a.name, a.recovered])).toEqual([
      ["coolify", false],
      ["vpn", false],
      ["app-node2", true],
    ]);
  });
});

describe("story of impacts", () => {
  it("names each machine once per moment, and leaves the incident's own object out", () => {
    const at = "2026-10-17T20:56:18Z";
    const lines = story(
      [
        ev(at, "opened"),
        ev(at, "impacted", { object: "agent:coolify" }),
        ev(at, "impacted", { object: "agent:pve2" }),
        ev(at, "impacted", { object: "host:coolify" }),
        ev(at, "impacted", { object: "host:vpn" }),
        ev("2026-10-17T20:57:32Z", "impact_recovered", { object: "agent:pve2" }),
        ev("2026-10-17T20:57:33Z", "impact_recovered", { object: "agent:coolify" }),
        ev("2026-10-17T20:57:48Z", "resolved"),
      ],
      [],
      "pve2",
    );
    expect(lines.map((l) => [l.event.kind, l.names])).toEqual([
      ["opened", []],
      ["impacted", ["coolify", "vpn"]],
      ["impact_recovered", ["coolify"]],
      ["resolved", []],
    ]);
  });
  it("keeps, per channel, the notice that matters most: a held one over a sent one", () => {
    const lines = story(
      [ev("2026-10-16T03:00:00Z", "opened"), ev("2026-10-16T03:00:00Z", "notified", { event: "opened" })],
      [sent("2026-10-16T03:00:00Z", "opened", "phone", "digested"), sent("2026-10-16T03:00:00Z", "opened", "phone", "sent"), sent("2026-10-16T03:00:00Z", "opened", "mail", "held")],
    );
    expect((lines[1] as { notices: StoryNotice[] }).notices.map((n) => [n.channel, n.state])).toEqual([
      ["phone", "digested"],
      ["mail", "held"],
    ]);
  });
});
