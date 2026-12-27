// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { afterName, byDay, lineName, titleOf, duration, groupEvents, lastDay, periodEvents, stateKey, withNewDevices, withOutages, type IncidentSnapshot } from "./timeline-data";

const base: IncidentSnapshot = {
  id: 1,
  root: "host:a",
  root_name: "a",
  severity: "critical",
  state: "open",
  reason: "no reply to ping",
  acknowledged_by: null,
  acknowledged_at: null,
  opened_at: "2026-10-17T03:17:00Z",
  resolved_at: null,
  merged_into: null,
};

describe("lastDay", () => {
  const since = new Date("2026-10-16T15:40:00Z");

  it("lists openings, acknowledgements and resolutions since the start, newest first", () => {
    const events = lastDay(
      [
        { ...base, id: 1, acknowledged_by: "admin", acknowledged_at: "2026-10-17T03:20:00Z" },
        { ...base, id: 2, opened_at: "2026-10-17T08:02:00Z", resolved_at: "2026-10-17T08:13:00Z", state: "resolved" },
      ],
      since,
    );
    expect(events.map((e) => `${e.incident.id}:${e.kind}`)).toEqual(["2:resolved", "2:opened", "1:acknowledged", "1:opened"]);
  });

  it("leaves out what happened before the start, and merged incidents", () => {
    const events = lastDay(
      [
        { ...base, id: 3, opened_at: "2026-10-15T10:00:00Z", resolved_at: "2026-10-17T01:00:00Z" },
        { ...base, id: 4, merged_into: 3 },
      ],
      since,
    );
    expect(events.map((e) => `${e.incident.id}:${e.kind}`)).toEqual(["3:resolved"]);
  });

  it("puts a resolution before an opening at the same moment", () => {
    const at = "2026-10-17T05:00:00Z";
    const events = lastDay([{ ...base, opened_at: at, resolved_at: at }], since);
    expect(events.map((e) => e.kind)).toEqual(["resolved", "opened"]);
  });
});

describe("duration", () => {
  const t0 = new Date("2026-10-17T00:00:00Z");
  const after = (s: number) => new Date(t0.getTime() + s * 1000);
  it("writes seconds, minutes, hours and days", () => {
    expect(duration(t0, after(45))).toBe("45 s");
    expect(duration(t0, after(11 * 60))).toBe("11 min");
    expect(duration(t0, after(12 * 3600 + 25 * 60))).toBe("12 h 25 min");
    expect(duration(t0, after(2 * 3600))).toBe("2 h");
    expect(duration(t0, after(3 * 86400 + 4 * 3600))).toBe("3 d 4 h");
  });
});

describe("groupEvents", () => {
  const since = new Date("2026-10-16T15:40:00Z");
  const resolvedAt = (id: number, at: string, over: Partial<IncidentSnapshot> = {}): IncidentSnapshot => ({
    ...base,
    id,
    severity: "high",
    root_name: "svc",
    opened_at: "2026-10-17T05:00:00Z",
    resolved_at: at,
    state: "resolved",
    ...over,
  });
  const shape = (gs: ReturnType<typeof groupEvents>) => gs.map((g) => `${g.kind}:${g.events.length}`);

  it("merges events that read the same in the same minute", () => {
    const ev = lastDay([1, 2, 3].map((n) => resolvedAt(n, `2026-10-17T05:31:${10 + n}Z`)), since);
    const g = groupEvents(ev);
    expect(shape(g)).toEqual(["resolved:3", "opened:3"]);
  });

  it("keeps different names, severities, kinds and minutes apart", () => {
    const ev = lastDay(
      [
        resolvedAt(1, "2026-10-17T06:31:10Z", { opened_at: "2026-10-17T06:00:00Z" }),
        resolvedAt(2, "2026-10-17T06:31:20Z", { opened_at: "2026-10-17T06:01:00Z", root_name: "other" }),
        resolvedAt(3, "2026-10-17T06:31:30Z", { opened_at: "2026-10-17T06:02:00Z", severity: "critical" }),
        resolvedAt(4, "2026-10-17T06:32:05Z", { opened_at: "2026-10-17T06:03:00Z" }),
      ],
      since,
    );
    expect(shape(groupEvents(ev)).filter((s) => s.startsWith("resolved"))).toEqual(["resolved:1", "resolved:1", "resolved:1", "resolved:1"]);
  });

  it("merges openings only when the reason is the same, and never acknowledgements", () => {
    const mk = (id: number, reason: string, ack: boolean) =>
      ({ ...base, id, root_name: "svc", reason, opened_at: "2026-10-17T07:00:10Z", acknowledged_by: ack ? "admin" : null, acknowledged_at: ack ? "2026-10-17T07:00:40Z" : null }) as IncidentSnapshot;
    const g = groupEvents(lastDay([mk(1, "a", true), mk(2, "a", true), mk(3, "b", false)], since));
    expect(shape(g).sort()).toEqual(["acknowledged:1", "acknowledged:1", "opened:1", "opened:2"]);
  });

  it("groups across an interleaved line and keeps the newest-first order", () => {
    const ev = lastDay(
      [
        resolvedAt(1, "2026-10-17T08:10:50Z", { opened_at: "2026-10-17T08:00:00Z" }),
        resolvedAt(2, "2026-10-17T08:10:40Z", { opened_at: "2026-10-17T08:01:00Z", root_name: "other" }),
        resolvedAt(3, "2026-10-17T08:10:30Z", { opened_at: "2026-10-17T08:02:00Z" }),
      ],
      since,
    );
    const g = groupEvents(ev).filter((x) => x.kind === "resolved");
    expect(g.map((x) => x.events.map((e) => e.incident.id))).toEqual([[1, 3], [2]]);
    expect(g[0]?.at.toISOString()).toBe("2026-10-17T08:10:50.000Z");
  });

  it("groups one threshold's series by the rule, whatever their names and values", () => {
    const ev = lastDay(
      ["Spooler", "W32Time", "WinRM"].map((svc, n) =>
        resolvedAt(n + 1, `2026-10-17T09:31:1${n}Z`, { root: `threshold:9/${svc}`, root_name: `win11 · service ${svc}`, reason: `${n}.00, limit > 0`, opened_at: "2026-10-17T09:16:00Z" }),
      ).concat(resolvedAt(4, "2026-10-17T09:31:20Z", { root: "threshold:8/x", root_name: "win11 · drive C:", opened_at: "2026-10-17T09:16:00Z" })),
      since,
    );
    expect(shape(groupEvents(ev)).sort()).toEqual(["opened:1", "opened:3", "resolved:1", "resolved:3"]);
  });
});

describe("periodEvents", () => {
  it("keeps the events between the start and the end of the period", () => {
    const events = periodEvents(
      [
        { ...base, id: 1, opened_at: "2026-11-01T10:00:00Z", resolved_at: "2026-11-03T10:00:00Z" },
        { ...base, id: 2, opened_at: "2026-11-04T10:00:00Z" },
      ],
      new Date("2026-11-02T00:00:00Z"),
      new Date("2026-11-03T12:00:00Z"),
    );
    expect(events.map((e) => `${e.incident.id}:${e.kind}`)).toEqual(["1:resolved"]);
  });
});

describe("periodEvents without an end", () => {
  it("keeps what happened a second ago, however the screen rounds its clock", () => {
    const ev = periodEvents([{ ...base, id: 1, opened_at: "2026-11-29T04:54:54Z" }], new Date("2026-11-22T04:54:00Z"), null);
    expect(ev.map((e) => e.kind)).toEqual(["opened"]);
    // With an end, the end still counts.
    expect(periodEvents([{ ...base, id: 1, opened_at: "2026-11-29T04:54:54Z" }], new Date("2026-11-22T04:54:00Z"), new Date("2026-11-29T04:54:00Z"))).toEqual([]);
  });
});

describe("byDay", () => {
  const dayOf = (d: Date) => d.toISOString().slice(0, 10);
  const events = lastDay(
    [
      { ...base, id: 1, opened_at: "2026-11-02T10:00:00Z", resolved_at: "2026-11-03T08:00:00Z" },
      { ...base, id: 2, root_name: "b", opened_at: "2026-11-03T09:00:00Z" },
    ],
    new Date("2026-11-01T00:00:00Z"),
  );
  const days = byDay(groupEvents(events), dayOf);

  it("cuts the lines into days, newest first, with the day's newest time", () => {
    expect(days.map((d) => [d.day, d.lines.length])).toEqual([
      ["2026-11-03", 2],
      ["2026-11-02", 1],
    ]);
    expect(days[0]?.at.toISOString()).toBe("2026-11-03T09:00:00.000Z");
  });

  it("alternates the sides from the right, across the days", () => {
    const sides = days.flatMap((d) => d.lines.map((l) => l.side));
    expect(sides).toEqual(["right", "left", "right"]);
  });

  it("is empty for no events", () => {
    expect(byDay([], dayOf)).toEqual([]);
  });
});

describe("withNewDevices", () => {
  const since = new Date("2026-10-16T15:40:00Z");
  it("puts a new device among the incident lines by time, newest first", () => {
    const groups = groupEvents(lastDay([{ ...base, id: 1, opened_at: "2026-10-17T03:17:00Z" }, { ...base, id: 2, root_name: "b", opened_at: "2026-10-17T08:02:00Z" }], since));
    const out = withNewDevices(groups, [{ id: 7, address: "192.0.2.7", new_at: "2026-10-17T05:00:00Z" }], since);
    expect(out.map((e) => (e.device ? `device ${e.device.id}` : `incident ${e.group?.events[0]?.incident.id}`))).toEqual(["incident 2", "device 7", "incident 1"]);
  });
  it("puts the lines containers left among the rest, by time", () => {
    const groups = groupEvents(lastDay([{ ...base, id: 1, opened_at: "2026-10-17T03:17:00Z" }], since));
    const line = { host: "web1", kind: "container_exited" as const, at: new Date("2026-10-17T05:00:00Z"), containers: ["web"], titles: ["web"], count: 1, first: { host: "web1", at: "2026-10-17T05:00:00Z", kind: "container_exited" as const, container: "web", detail: {} } };
    const out = withNewDevices(groups, [], since, [line]);
    expect(out.map((e) => (e.containers ? "containers" : "incident"))).toEqual(["containers", "incident"]);
  });
  it("leaves out a device older than the window or without a time", () => {
    const out = withNewDevices([], [{ id: 1, address: "192.0.2.1", new_at: "2026-10-01T00:00:00Z" }, { id: 2, address: "192.0.2.2" }], since);
    expect(out).toEqual([]);
  });
});

// MESSAGES.md: a line is the situation and its reason as a loose fact, or the closing's sentence,
// or who took what; the server writes the sentences.
describe("the words of a line", () => {
  // t echoes the key and its values, so the test reads which words were chosen.
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}(${Object.values(opts).join(",")})` : key);
  const at = new Date("2026-12-01T19:20:00Z");
  const closed = { ...base, state: "resolved", resolved_at: "2026-12-01T19:20:00Z" };
  const title = "O host a está fora do ar";

  it("composes each kind of line", () => {
    const cases: [IncidentSnapshot, "opened" | "resolved" | "acknowledged", string, string][] = [
      [{ ...base, title }, "opened", title, " · no reply to ping"],
      [{ ...base, title, reason: "" }, "opened", title, ""],
      [{ ...closed, title, closing: "O host a voltou a responder", closing_tail: "O incidente foi encerrado." }, "resolved", "O host a voltou a responder", ""],
      [{ ...closed, resolution: "on_demand" }, "resolved", "a", " · resolution.on_demand"], // an older server: no sentence
      [{ ...base, title, acknowledged_by: "alex" }, "acknowledged", "alex", ` timeline24.took(${title})`],
      [{ ...base, title, severity: "info", acknowledged_by: "alex" }, "acknowledged", "alex", ` timeline24.saw(${title})`], // spec 117: seen, not taken
      [{ ...base }, "opened", "a", " · no reply to ping"],
    ];
    for (const [incident, kind, name, after] of cases) {
      expect(lineName({ at, kind, incident })).toBe(name);
      expect(afterName({ at, kind, incident }, t)).toBe(after);
    }
  });

  it("leaves out the closing of something that happened, which is only an informative record", () => {
    const image = { ...closed, id: 9, root: "threshold:9/x", opened_at: "2026-12-01T18:20:00Z", resolution: "noted" };
    const kinds = lastDay([image], new Date("2026-12-01T00:00:00Z")).map((e) => e.kind);
    expect(kinds).toEqual(["opened"]);
  });

  it("calls an incident by its sentence, or by its name from an older server", () => {
    expect(titleOf({ root_name: "web1", title: "O host web1 está fora do ar" })).toBe("O host web1 está fora do ar");
    expect(titleOf({ root_name: "web1" })).toBe("web1");
  });
});

describe("lineName of someone taking an incident", () => {
  it("falls back to a word when the name is missing", () => {
    const t = (key: string) => key;
    const incident: IncidentSnapshot = { ...base, acknowledged_by: null };
    expect(lineName({ at: new Date(), kind: "acknowledged", incident }, t)).toBe("timeline24.someone");
    expect(lineName({ at: new Date(), kind: "acknowledged", incident: { ...base, acknowledged_by: "alex" } }, t)).toBe("alex");
  });
});

// No line of the timeline may wrap onto a phone's next line starting with punctuation: no sentence
// piece of it starts with one (review of spec 099).
describe("timeline sentence pieces", () => {
  it("never start with punctuation", async () => {
    for (const lang of ["en", "pt-BR"]) {
      const cat = (await import(`../locales/${lang}.json`)).default as Record<string, string>;
      for (const [k, v] of Object.entries(cat)) {
        if (k.startsWith("timeline24.container_")) expect([k, /^[\s,.;:·]/.test(v)]).toEqual([k, false]);
      }
    }
  });
});

// Only what came back was resolved (#457).
describe("stateKey", () => {
  it("tells what was resolved from what was closed and from a notice", () => {
    const of = (state: string, resolution?: string | null) => stateKey({ state, resolution });
    expect([of("open"), of("resolved", "recovered"), of("resolved", null), of("resolved", "on_demand"), of("resolved", "noted")]).toEqual([
      "incident.state.open",
      "incident.state.resolved",
      "incident.state.resolved",
      "incident.state.closed",
      "timeline24.noted",
    ]);
  });
});

describe("withOutages", () => {
  it("puts a possible power cut among the groups, at the time it began", () => {
    const groups = groupEvents(lastDay([{ ...base, id: 1, opened_at: "2026-10-17T03:17:00Z" }, { ...base, id: 2, root: "host:b", root_name: "b", opened_at: "2026-10-17T08:02:00Z" }], new Date("2026-10-16T15:40:00Z")));
    const cut = { id: 7, started_at: "2026-10-17T05:00:00Z", ended_at: "2026-10-17T05:10:00Z", settling: false, hosts: [] };
    expect(withOutages(groups, [cut]).map((g) => g.outage?.id ?? g.events[0]?.incident.id)).toEqual([2, 7, 1]);
    expect(withOutages(groups, [])).toBe(groups);
  });
});
