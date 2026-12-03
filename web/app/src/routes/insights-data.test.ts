// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { bounds, change, dur, hitShare, labelsCsv, objectDisplay, objectLink, objectsCsv, readState, request, sorted, writeState, type ObjectRow } from "./insights-data";

const row = (name: string, incidents: number, recover: number | null): ObjectRow => ({
  object: "host:" + name,
  name,
  incidents,
  down_s: 60,
  recover_mean_s: recover,
  between_mean_s: null,
  fix_did_not_hold: null,
  last_opened_at: "2026-10-01T00:00:00Z",
  open_now: false,
  removed: false,
});

describe("the link carries the screen", () => {
  it("defaults to the last 30 days on the overview", () => {
    const s = readState(new URLSearchParams(""));
    expect(s).toMatchObject({ period: "30d", tab: "overview", search: "", label: "", key: "" });
    expect(writeState(s).toString()).toBe("");
  });

  it("round-trips a filtered tab", () => {
    const q = "period=7d&tab=labels&q=web&label=role%3Ddb&key=site";
    const s = readState(new URLSearchParams(q));
    expect(writeState(s).toString()).toBe(q);
  });

  it("keeps a chosen start and end, and ignores a backwards one", () => {
    const custom = readState(new URLSearchParams("from=2026-09-01T00:00:00.000Z&to=2026-10-01T00:00:00.000Z"));
    expect(custom.period).toBeNull();
    expect(bounds(custom, 0)[0].toISOString()).toBe("2026-09-01T00:00:00.000Z");
    const backwards = readState(new URLSearchParams("from=2026-10-01T00:00:00Z&to=2026-09-01T00:00:00Z"));
    expect(backwards.period).toBe("30d");
  });

  it("refuses unknown tabs and periods", () => {
    expect(readState(new URLSearchParams("tab=x&period=2y"))).toMatchObject({ tab: "overview", period: "30d" });
  });

  it("asks the API with the zone and the filter", () => {
    const s = readState(new URLSearchParams("period=1d&label=role%3Ddb&key=site"));
    const now = Date.UTC(2026, 9, 24, 12, 0, 30);
    const q = new URLSearchParams(request(s, now, "America/Sao_Paulo").split("?")[1]);
    expect(q.get("to")).toBe("2026-10-24T12:01:00.000Z"); // rounded up: what opened seconds ago is in
    expect(q.get("from")).toBe("2026-10-23T12:01:00.000Z");
    expect(q.get("tz")).toBe("America/Sao_Paulo");
    expect(q.get("label")).toBe("role=db");
    expect(q.get("label_key")).toBe("site");
  });
});

describe("change", () => {
  it("compares with the previous period", () => {
    expect(change(12, 10)).toEqual({ dir: "up", pct: 20 });
    expect(change(5, 10)).toEqual({ dir: "down", pct: 50 });
    expect(change(3, 3)).toEqual({ dir: "same", pct: 0 });
    expect(change(3, 0)).toEqual({ dir: "up", pct: null }); // from nothing: no percentage
    expect(change(3, null)).toBeNull(); // no comparison, never "+100%"
  });
});

describe("dur", () => {
  it("reads like a person writes it", () => {
    expect(dur(null)).toBe("—");
    expect(dur(45)).toBe("45 s");
    expect(dur(720)).toBe("12 min");
    expect(dur(3 * 3600 + 300)).toBe("3 h 5 min");
    expect(dur(2 * 86400 + 4 * 3600)).toBe("2 d 4 h");
  });
});

describe("tables", () => {
  it("sort by a column, nulls last, ties by name", () => {
    const rows = [row("b", 2, null), row("a", 2, 600), row("c", 5, 60)];
    expect(sorted(rows, "incidents", true, (r) => r.name).map((r) => r.name)).toEqual(["c", "a", "b"]);
    expect(sorted(rows, "recover_mean_s", false, (r) => r.name).map((r) => r.name)).toEqual(["c", "a", "b"]);
    expect(sorted(rows, "recover_mean_s", true, (r) => r.name).map((r) => r.name)).toEqual(["a", "c", "b"]);
  });

  it("write CSV with the API's numbers", () => {
    const text = objectsCsv([{ ...row('say "hi", web', 1, 120), fix_did_not_hold: 0.5 }]);
    expect(text.split("\n")[0]).toBe("object,name,incidents,down_s,recover_mean_s,between_mean_s,fix_did_not_hold,last_opened_at,open_now,removed");
    expect(text.split("\n")[1]).toBe('"host:say ""hi"", web","say ""hi"", web",1,60,120,,0.5,2026-10-01T00:00:00Z,false,false');
    expect(labelsCsv("site", [{ value: null, incidents: 1, down_s: 0, recover_mean_s: null, between_mean_s: null, fix_did_not_hold: null, open_now: 0 }]))
      .toBe("site,incidents,down_s,recover_mean_s,between_mean_s,fix_did_not_hold,open_now\n,1,0,,,,0\n");
  });

  it("link objects that have a page", () => {
    expect(objectLink("host:web 1", false)).toBe("/hosts/web%201");
    expect(objectLink("check:42/blips", false)).toBe("/checks/42");
    expect(objectLink("agent:web", false)).toBe("/hosts/web");
    expect(objectLink("container:docker1/report-builder", false)).toBe("/hosts/docker1/containers/report-builder");
    expect(objectLink("host:gone", true)).toBeNull();
    expect(objectLink("epiak:backup", false)).toBeNull();
  });
});

describe("objectDisplay", () => {
  it("formats every object as its short name and kind, never an incident title", () => {
    expect(objectDisplay("host:sensor1", "sensor1")).toEqual({ label: "sensor1", kind: "host" });
    expect(objectDisplay("check:18", "git1/http")).toEqual({ label: "git1/http", kind: "check" });
    expect(objectDisplay("agent:web1", "web1")).toEqual({ label: "web1", kind: "agent" });
    expect(
      objectDisplay("container:docker1/report-builder", "O contêiner report-builder no host docker1 foi encerrado por falta de memória"),
    ).toEqual({ label: "docker1/report-builder", kind: "container" });
    expect(
      objectDisplay("threshold:42/abc", "O contêiner report-builder no host docker1 foi encerrado por falta de memória"),
    ).toEqual({ label: "docker1/report-builder", kind: "container" });
    expect(
      objectDisplay("threshold:42/abc", "The container report-builder on host docker1 was killed out of memory"),
    ).toEqual({ label: "docker1/report-builder", kind: "container" });
    expect(objectDisplay("threshold:6/abc", "The nginx service failed on the host web1")).toEqual({
      label: "web1/nginx",
      kind: "threshold",
    });
    expect(objectDisplay("threshold:6/abc", "@linux_unit_failed|web1|nginx.service")).toEqual({
      label: "web1/nginx.service",
      kind: "threshold",
    });
  });
});

describe("hitShare", () => {
  it("is the right share of the rated causes, and nothing when none was rated", () => {
    expect(hitShare({ rated: 4, right: 3, unrated: 9 })).toBe(0.75);
    expect(hitShare({ rated: 0, right: 0, unrated: 5 })).toBeNull();
  });
});
