// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { affected, closedNotResolved, closing, dataStopped, joinClosing, namesText, story, type StoryEvent, type StoryNotice } from "./incident-story";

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

// Spec 099: the closing line says what closed it, who did, and what follows.
describe("closing", () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts && opts.who ? `${key}(${String(opts.who)})` : opts && opts.time ? `${key}(${String(opts.time)})` : key);
  const tail = " timeline.closed_tail";
  it("picks the sentence of each resolution, naming who when a person closed it", () => {
    const cases: [Record<string, unknown>, string][] = [
      [{ resolution: "on_demand", by: "alex" }, "timeline.closed_on_demand_by(alex)" + tail],
      [{ resolution: "on_demand" }, "timeline.closed_on_demand" + tail],
      [{ resolution: "disabled", by: "sam" }, "timeline.closed_disabled_by(sam)" + tail],
      [{ resolution: "noted" }, "timeline.closed_noted"],
      [{ resolution: "maintenance" }, "timeline.closed_maintenance"],
      [{ resolution: "recovered", recovery_s: 300 }, "timeline.closed_recovered timeline.resolved_after(5 min)"],
      [{}, "timeline.closed_recovered" + tail],
      [{ resolution: "from_a_newer_version" }, "timeline.closed_recovered" + tail],
    ];
    for (const [detail, want] of cases) expect(closing(detail, t)).toBe(want);
  });
});

// Spec 099 review: what an incident affected, by name; a run of ups and downs as one line; an object
// that left because its machine is off on purpose apart from those that came back.
describe("story, in words", () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts && "count" in opts ? `${key}(${String(opts.count)})` : key);
  it("names what was affected, by the names of the incident's list", () => {
    const lines = story(
      [ev("2026-12-01T21:39:00Z", "opened"), ev("2026-12-01T21:39:01Z", "impacted", { object: "check:29" }), ev("2026-12-01T21:39:02Z", "impacted", { object: "agent:sensor1" })],
      [],
      "sensor1",
      { "check:29": "sensor1/mqtt", "agent:sensor1": "sensor1" },
    );
    expect(lines.map((l) => l.names)).toEqual([[], ["sensor1/mqtt"]]);
  });
  it("collapses ups and downs, keeping the first failure and becoming unstable as their own lines", () => {
    const flaps = Array.from({ length: 20 }, (_, i) => ev(`2026-12-01T21:${String(40 + i).padStart(2, "0")}:00Z`, "change"));
    const lines = story([ev("2026-12-01T21:39:00Z", "opened"), ...flaps.slice(0, 3), ev("2026-12-01T21:43:00Z", "unstable"), ...flaps.slice(3), ev("2026-12-01T22:59:00Z", "resolved")], []);
    expect(lines.map((l) => [l.event.kind, l.count])).toEqual([
      ["opened", 1],
      ["change", 3],
      ["unstable", 1],
      ["change", 17],
      ["resolved", 1],
    ]);
    expect(lines[3]?.until).toBe("2026-12-01T21:59:00Z");
  });
  it("keeps an object off on purpose apart from one that came back", () => {
    const lines = story(
      [ev("2026-12-01T22:00:00Z", "impact_recovered", { object: "host:a" }), ev("2026-12-01T22:00:01Z", "impact_recovered", { object: "host:b", reason: "on_demand" })],
      [],
    );
    expect(lines.map((l) => l.names)).toEqual([["a"], ["b"]]);
  });
  it("lists a few names and how many more", () => {
    expect(namesText(["a", "b"], t)).toBe("a, b");
    expect(namesText(["a", "b", "c", "d"], t)).toBe("a, b, c, d");
    expect(namesText(["a", "b", "c", "d", "e", "f"], t)).toBe("a, b, ctimeline.names_more(3)");
  });
  it("calls closed what did not come back", () => {
    expect([null, "recovered", "on_demand", "noted", "disabled"].map((r) => closedNotResolved(r))).toEqual([false, false, true, true, true]);
  });
});

// Review of spec 099: a closing's two sentences, and the data-stopped line with what it knows.
describe("closing and data words", () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}(${Object.values(opts).filter(Boolean).join(",")})` : key);
  it("joins the two sentences of a closing", () => {
    expect(joinClosing("O host web1 voltou a responder", "O incidente foi encerrado.")).toBe("O host web1 voltou a responder. O incidente foi encerrado.");
    expect(joinClosing("Apenas um registro informativo: não há nada a resolver.", "")).toBe("Apenas um registro informativo: não há nada a resolver.");
    expect(joinClosing("Voltou!", "O incidente foi encerrado.")).toBe("Voltou! O incidente foi encerrado.");
  });
  it("never leaves a blank in the data-stopped line", () => {
    expect(dataStopped(t, "host_down", "web1", "22:10")).toBe("timeline.data_stopped_host(web1,22:10)");
    expect(dataStopped(t, "agent_silent", "web1", "")).toBe("timeline.data_stopped_agent_notime(web1)");
    expect(dataStopped(t, "host_down", "", "22:10")).toBe("timeline.data_stopped_plain(22:10)");
    expect(dataStopped(t, undefined, "", "")).toBe("timeline.data_stopped_plain_notime()");
  });
});
