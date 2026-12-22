// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import {
  AWAY_SHOWN_S,
  awayInPeriod,
  choiceBase,
  csv,
  outageCount,
  type Absence,
  chosenIn,
  duration,
  foldAvailabilityRuns,
  groupRows,
  isDownNow,
  openRule,
  labelKeys,
  labelled,
  readLabels,
  reportObjects,
  reportCache,
  runGate,
  withLabels,
  type AvailabilityRow,
  type Report,
} from "./availability-data";
import type { OverviewRow } from "./overview-data";

const report: Report = {
  from: "2026-09-01T00:00:00Z",
  to: "2026-10-01T00:00:00Z",
  include_maintenance: false,
  availability_percent: 99.95,
  up_s: 2_590_000,
  down_s: 1296,
  maintenance_s: 7200,
  no_data_s: 0,
  incidents: [{ id: 1, opened_at: "2026-09-10T03:00:00Z", resolved_at: "2026-09-10T03:21:36Z", reason: "no reply" }],
};

describe("csv", () => {
  it("writes the API's numbers, one line per object, quoting what needs it", () => {
    expect(csv([{ name: 'web "1", main', kind: "host", report }])).toBe(
      "object,kind,from,to,availability_percent,up_s,down_s,maintenance_s,no_data_s,away_s,incidents\n" +
        '"web ""1"", main",host,2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,99.95,2590000,1296,7200,0,0,1\n',
    );
    expect(csv([{ name: "web1", kind: "host", report: { ...report, away_s: 11_520 } }]).split("\n")[1]).toBe(
      "web1,host,2026-09-01T00:00:00Z,2026-10-01T00:00:00Z,99.95,2590000,1296,7200,0,11520,1",
    );
  });
});

describe("csv cells", () => {
  it("makes a name that starts like a formula text, and quotes a carriage return", () => {
    const line = (name: string) => csv([{ name, kind: "host", report }]).split("\n")[1];
    expect(line("=SUM(A1)")).toMatch(/^'=SUM\(A1\),host,/);
    expect(line("+1 app")).toMatch(/^'\+1 app,host,/);
    expect(line("a\rb")).toMatch(/^"a\rb",host,/);
    expect(line("web-1")).toMatch(/^web-1,host,/);
  });
  it("counts outages as the page does: the incidents and the times Epiak's own host was off", () => {
    const own = { ...report, incidents: [], absences: [{ start: "2026-09-10T00:00:00Z", end: "2026-09-10T02:00:00Z", how: "unclean" as const, down: true }] };
    expect(csv([{ name: "epiak", kind: "host", report: own }]).split("\n")[1]).toMatch(/,1$/);
  });
});

describe("the time Epiak was away (spec 111)", () => {
  const a = (start: string, end: string, how: Absence["how"] = "unclean", down = false): Absence => ({ start, end, how, down });
  it("says it once for the period, from every report, each stretch once and cut to the period", () => {
    const from = new Date("2026-09-01T00:00:00Z");
    const to = new Date("2026-10-01T00:00:00Z");
    const one = a("2026-09-10T00:00:00Z", "2026-09-10T02:00:00Z");
    const early = a("2026-08-31T23:00:00Z", "2026-09-01T00:30:00Z", "found");
    const r1 = { ...report, absences: [one, early] };
    const r2 = { ...report, absences: [one, a("2026-09-20T00:00:00Z", "2026-09-20T00:10:00Z", "clean")] };
    const got = awayInPeriod([r1, r2, undefined, report], from, to);
    expect(got.seconds).toBe(2 * 3600 + 1800 + 600);
    expect(got.stretches.map((s) => s.start)).toEqual(["2026-09-20T00:00:00Z", "2026-09-10T00:00:00Z", "2026-08-31T23:00:00Z"]);
    expect(awayInPeriod([report], from, to)).toEqual({ seconds: 0, stretches: [] });
  });

  it("counts the times Epiak's own machine went off as outages", () => {
    const own = { ...report, incidents: [], absences: [a("2026-09-10T00:00:00Z", "2026-09-10T02:00:00Z", "unclean", true), a("2026-09-11T00:00:00Z", "2026-09-11T00:05:00Z", "clean")] };
    expect(outageCount(own)).toBe(1);
    expect(outageCount(report)).toBe(1);
  });
});

describe("duration", () => {
  it("reads as days, hours and minutes", () => {
    expect(duration(1296)).toBe("22 min");
    expect(duration(7200)).toBe("2 h");
    expect(duration(3 * 86400 + 5400)).toBe("3 d 1 h");
  });
});

describe("runGate", () => {
  it("lets only the latest run deliver, and aborts the one it replaced", () => {
    const g = runGate();
    const a = g.begin();
    const b = g.begin();
    expect(a.current()).toBe(false);
    expect(a.signal.aborted).toBe(true);
    expect(b.current()).toBe(true);
    expect(b.signal.aborted).toBe(false);
  });
  it("cancel ends the run in flight", () => {
    const g = runGate();
    const a = g.begin();
    g.cancel();
    expect(a.current()).toBe(false);
    expect(a.signal.aborted).toBe(true);
  });
});

describe("reportCache", () => {
  const row = { key: "host:web1", name: "web1", kind: "host" };
  it("keeps the window and its rows while the key is the same", () => {
    const c = reportCache();
    const first = c.window("30d", () => [new Date(1000), new Date(2000)]);
    c.set(row.key, row);
    const again = c.window("30d", () => [new Date(5000), new Date(6000)]);
    expect(again).toBe(first);
    expect(c.get(row.key)).toBe(row);
  });
  it("forgets both when the key changes", () => {
    const c = reportCache();
    c.window("30d", () => [new Date(1000), new Date(2000)]);
    c.set(row.key, row);
    const next = c.window("7d", () => [new Date(5000), new Date(6000)]);
    expect(next[1].getTime()).toBe(6000);
    expect(c.get(row.key)).toBeUndefined();
  });
});

describe("labels in the URL", () => {
  it("reads each key=value once, keeping the value's own '='", () => {
    const q = new URLSearchParams("label=env%3Dprod&label=site%3Dhome&label=env%3Dprod&label=note%3Da%3Db");
    expect(readLabels(q)).toEqual(["env=prod", "site=home", "note=a=b"]);
  });

  it("ignores a parameter with no key, no '=' or no value", () => {
    const q = new URLSearchParams("label==prod&label=env&label=site%3D&label=%20%20&label=env%3Dprod");
    expect(readLabels(q)).toEqual(["env=prod"]);
  });

  it("writes exactly the given labels and keeps the other parameters", () => {
    const q = new URLSearchParams("from=7d&label=env%3Ddev");
    const out = withLabels(q, ["env=prod", "site=home"]);
    expect(out.getAll("label")).toEqual(["env=prod", "site=home"]);
    expect(out.get("from")).toBe("7d");
    expect(withLabels(out, []).has("label")).toBe(false);
    expect(readLabels(withLabels(q, ["env=prod", "site=home"]))).toEqual(["env=prod", "site=home"]);
  });
});

describe("choosing hosts by label", () => {
  const host = (name: string, labels?: Record<string, string>): OverviewRow => ({ key: "host:" + name, name, kind: "host", state: "up", problems: 0, labels });
  const hosts = [
    host("web1", { env: "prod", site: "home" }),
    host("web2", { env: "prod" }),
    host("db1", { env: "dev", site: "home" }),
    host("nas", { env: "dev" }),
    host("bare"),
  ];
  const names = (rows: OverviewRow[]) => rows.map((r) => r.name);

  it("lists the hosts carrying a label, and no others", () => {
    expect(names(labelled(hosts, ["env=prod"]))).toEqual(["web1", "web2"]);
    expect(names(labelled(hosts, ["env=staging"]))).toEqual([]);
    expect(names(labelled(hosts, ["env=prod "]))).toEqual([]);
  });

  it("combines several labels as a union, each host once", () => {
    expect(names(labelled(hosts, ["env=prod", "site=home"]))).toEqual(["web1", "web2", "db1"]);
  });

  it("chooses nothing when no label is chosen", () => {
    expect(labelled(hosts, [])).toEqual([]);
  });

  it("starts from every host until a choice is made, and from nothing once a label is chosen", () => {
    const every = new Set(hosts.map((h) => h.key));
    expect(choiceBase([], null, every)).toEqual(every);
    expect(choiceBase(["env=prod"], null, every)).toEqual(new Set());
    expect(choiceBase(["env=prod"], new Set(["host:nas"]), every)).toEqual(new Set(["host:nas"]));
  });

  it("is the ticked hosts plus the labelled ones", () => {
    const every = new Set(hosts.map((h) => h.key));
    expect(reportObjects(hosts, ["env=prod"], choiceBase(["env=prod"], null, every))).toEqual(new Set(["host:web1", "host:web2"]));
    expect(reportObjects(hosts, ["env=prod"], choiceBase(["env=prod"], new Set(["host:nas"]), every))).toEqual(new Set(["host:nas", "host:web1", "host:web2"]));
    expect(reportObjects(hosts, [], choiceBase([], new Set(["host:bare"]), every))).toEqual(new Set(["host:bare"]));
  });
});

describe("the label toolbar", () => {
  const host = (name: string, labels?: Record<string, string>): OverviewRow => ({ key: "host:" + name, name, kind: "host", state: "up", problems: 0, labels });
  const hosts = [host("a", { papel: "rede", projeto: "shop" }), host("b", { papel: "rede" }), host("c", { papel: "hypervisor", projeto: "Coolify" }), host("d")];

  it("groups the labels by key, with each value's host count, sorted", () => {
    expect(labelKeys(hosts)).toEqual([
      { key: "papel", values: [{ value: "hypervisor", label: "papel=hypervisor", count: 1 }, { value: "rede", label: "papel=rede", count: 2 }] },
      { key: "projeto", values: [{ value: "Coolify", label: "projeto=Coolify", count: 1 }, { value: "shop", label: "projeto=shop", count: 1 }] },
    ]);
    expect(labelKeys([host("x")])).toEqual([]);
  });

  it("counts the chosen labels of a key", () => {
    expect(chosenIn(["papel=rede", "papel=hypervisor", "projeto=Coolify"], "papel")).toBe(2);
    expect(chosenIn(["papel=rede"], "pap")).toBe(0);
  });
});

describe("openRule", () => {
  const open: Report = { ...report, incidents: [{ id: 7, opened_at: "2026-09-30T00:00:00Z", resolved_at: null, reason: "" }] };

  it("draws nothing when every outage of the period is over", () => {
    expect(openRule("up", report, new Map())).toBeUndefined();
  });

  it("is the open incident's own severity, and critical for a host that is down", () => {
    expect(openRule("up", open, new Map([[7, "low"]]))).toBe("low");
    expect(openRule("up", open, new Map([[7, "high"]]))).toBe("high");
    expect(openRule("up", open, new Map())).toBe("medium"); // open, severity not known here
    expect(openRule("down", undefined, new Map())).toBe("critical");
  });
});

describe("isDownNow", () => {
  it("is false when past outages are all resolved and the object is up", () => {
    expect(isDownNow("up", report)).toBe(false);
    expect(isDownNow("up", undefined)).toBe(false);
  });

  it("is true when the object is down now or has an open incident in the report", () => {
    expect(isDownNow("down", undefined)).toBe(true);
    expect(
      isDownNow("up", {
        ...report,
        incidents: [{ id: 2, opened_at: "2026-10-01T00:00:00Z", resolved_at: null, reason: "no reply" }],
      }),
    ).toBe(true);
  });
});

describe("groupRows and foldAvailabilityRuns", () => {
  const cleanReport: Report = {
    ...report,
    availability_percent: 100,
    down_s: 0,
    maintenance_s: 0,
    incidents: [],
  };
  const makeRow = (name: string, over: Partial<AvailabilityRow> = {}): AvailabilityRow => ({
    key: "host:" + name,
    name,
    kind: "host",
    report: cleanReport,
    ...over,
  });

  it("puts the rows that say the same thing last and together, so they fold", () => {
    const maint: Report = { ...cleanReport, maintenance_s: 3600 };
    const rows = [
      makeRow("a"),
      makeRow("with-maintenance", { report: maint }),
      makeRow("b"),
      makeRow("no-check", { noHostCheck: true, report: undefined }),
      makeRow("had-outage", { report }),
      makeRow("c"),
    ];
    const hosts = groupRows(rows)[0]?.rows ?? [];
    expect(hosts.map((r) => r.name)).toEqual(["with-maintenance", "had-outage", "a", "b", "c", "no-check"]);
    const items = foldAvailabilityRuns(hosts);
    expect(items.map((i) => (i.kind === "run" ? `${i.fold}:${i.rows.length}` : i.row.name))).toEqual([
      "with-maintenance",
      "had-outage",
      "no_outage:3",
      "no-check",
    ]);
  });

  it("groups hosts first and checks second, omitting empty groups", () => {
    const rows = [
      makeRow("http", { key: "check:1", kind: "check" }),
      makeRow("web1"),
      makeRow("db1"),
    ];
    expect(groupRows(rows).map((g) => [g.kind, g.rows.map((r) => r.name)])).toEqual([
      ["host", ["web1", "db1"]],
      ["check", ["http"]],
    ]);
    expect(groupRows([makeRow("web1")]).map((g) => g.kind)).toEqual(["host"]);
  });

  it("folds runs of three or more identical no-outage or no-host-check rows", () => {
    const rows: AvailabilityRow[] = [
      makeRow("bad1", { report }),
      makeRow("ok1"),
      makeRow("ok2"),
      makeRow("ok3"),
      makeRow("maint1", { report: { ...cleanReport, maintenance_s: 600 } }),
      makeRow("ok4"),
      makeRow("ok5"),
      makeRow("nc1", { report: undefined, noHostCheck: true }),
      makeRow("nc2", { report: undefined, noHostCheck: true }),
      makeRow("nc3", { report: undefined, noHostCheck: true }),
    ];
    const items = foldAvailabilityRuns(rows);
    expect(
      items.map((it) =>
        it.kind === "row" ? ["row", it.row.name] : ["run", it.fold, it.rows.map((r) => r.name)],
      ),
    ).toEqual([
      ["row", "bad1"],
      ["run", "no_outage", ["ok1", "ok2", "ok3"]],
      ["row", "maint1"],
      ["row", "ok4"],
      ["row", "ok5"],
      ["run", "no_host_check", ["nc1", "nc2", "nc3"]],
    ]);
  });

  it("never says no outage over time not measured: those rows fold apart (spec 111)", () => {
    const away = (s: number): Report => ({ ...cleanReport, away_s: s });
    const rows = [
      makeRow("a"),
      makeRow("away1", { report: away(3 * 3600) }),
      makeRow("b"),
      makeRow("brief", { report: away(4 * 60) }), // under 5 minutes: still no outage
      makeRow("away2", { report: away(600) }),
      makeRow("away3", { report: away(AWAY_SHOWN_S) }),
      makeRow("own", { report: { ...cleanReport, availability_percent: 99, absences: [{ start: "x", end: "y", how: "unclean", down: true }] } }),
    ];
    const hosts = groupRows(rows)[0]?.rows ?? [];
    expect(hosts.map((r) => r.name)).toEqual(["own", "away1", "away2", "away3", "a", "b", "brief"]);
    expect(foldAvailabilityRuns(hosts).map((i) => (i.kind === "run" ? `${i.fold}:${i.rows.map((r) => r.name).join(",")}` : i.row.name))).toEqual([
      "own",
      "no_outage_unmeasured:away1,away2,away3",
      "no_outage:a,b,brief",
    ]);
  });
});
