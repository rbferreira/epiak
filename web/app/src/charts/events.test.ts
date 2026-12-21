// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import { eventText, fromWire, markToken, nearest, type ChartEvent } from "./events";

const ev = (kind: ChartEvent["kind"], at: number, until: number | null = null): ChartEvent => ({ at, until, kind, actor: "", detail: {} });

describe("fromWire", () => {
  it("reads times as unix seconds and fills what is missing", () => {
    const e = fromWire({ at: "2026-11-15T10:00:00Z", until: null, kind: "maintenance" });
    expect(e).toEqual({ at: Date.parse("2026-11-15T10:00:00Z") / 1000, until: null, kind: "maintenance", actor: "", detail: {} });
    expect(fromWire({ at: "2026-11-15T10:00:00Z", until: "2026-11-15T11:00:00Z", kind: "maintenance" }).until).toBe(Date.parse("2026-11-15T11:00:00Z") / 1000);
  });
});

describe("markToken", () => {
  it("colors only incidents and maintenance", () => {
    expect(markToken("incident_opened")).toBe("--state-down");
    expect(markToken("incident_resolved")).toBe("--state-up");
    expect(markToken("maintenance")).toBe("--state-maintenance");
    expect(markToken("action_run")).toBe("--muted");
    expect(markToken("config_change")).toBe("--muted");
    // A reboot or an OOM kill is a fact; the incident it opens carries the colour (spec 087).
    expect(markToken("reboot")).toBe("--muted");
    expect(markToken("oom_kill")).toBe("--muted");
  });
});

describe("eventText for the host events of spec 087", () => {
  const t = ((k: string, o?: Record<string, string>) => k + (o ? JSON.stringify(o) : "")) as never;
  const at = (kind: ChartEvent["kind"], detail: Record<string, unknown>): ChartEvent => ({ at: 1, until: null, kind, actor: "", detail });
  it("says how the machine went down, and what the kernel stopped", () => {
    expect(eventText(at("reboot", { shutdown: "unclean" }), t, () => "")).toBe("chart.event.reboot_unclean");
    expect(eventText(at("reboot", { shutdown: "clean" }), t, () => "")).toBe("chart.event.reboot_clean");
    expect(eventText(at("reboot", { shutdown: "<script>" }), t, () => "")).toBe("chart.event.reboot_unknown");
    for (const kind of ["reboot", "poweroff", "halt", "kexec", "unknown"]) {
      expect(eventText(at("shutdown", { kind }), t, () => "")).toBe(`chart.event.shutdown_${kind}`);
    }
    expect(eventText(at("shutdown", { kind: "<script>" }), t, () => "")).toBe("chart.event.shutdown_unknown");
    expect(eventText(at("shutdown", {}), t, () => "")).toBe("chart.event.shutdown_unknown");
    expect(markToken("shutdown")).toBe("--muted");
    expect(eventText(at("oom_kill", { process: "java" }), t, () => "")).toBe('chart.event.oom_kill_process{"process":"java"}');
    expect(eventText(at("oom_kill", {}), t, () => "")).toBe("chart.event.oom_kill");
  });
});

describe("eventText for the container events of spec 081", () => {
  const t = ((k: string, o?: Record<string, string>) => k + (o ? JSON.stringify(o) : "")) as never;
  const at = (kind: ChartEvent["kind"], detail: Record<string, unknown>): ChartEvent => ({ at: 1, until: null, kind, actor: "", detail });
  it("names the container, in gray", () => {
    for (const kind of ["container_image_changed", "container_exited", "container_oom_kill", "container_vanished"] as const) {
      expect(eventText(at(kind, { container: "web" }), t, () => "")).toBe(`chart.event.${kind}{"container":"web"}`);
      expect(markToken(kind)).toBe("--muted");
    }
    expect(eventText(at("container_exited", { container: 3 }), t, () => "")).toBe('chart.event.container_exited{"container":""}');
  });
});

describe("nearest", () => {
  const events = [ev("maintenance", 100, 500), ev("action_run", 300), ev("agent_update", 310), ev("incident_opened", 900)];
  it("finds the closest moment within the tolerance", () => {
    expect(nearest(events, 304, 10, 1000)).toBe(1);
    expect(nearest(events, 308, 10, 1000)).toBe(2);
    expect(nearest(events, 898, 5, 1000)).toBe(3);
  });
  it("falls back to the stretch that holds the time, and to nothing", () => {
    expect(nearest(events, 400, 10, 1000)).toBe(0);
    expect(nearest(events, 700, 10, 1000)).toBe(-1);
  });
  it("holds a stretch still going on until the end of the range", () => {
    expect(nearest([ev("maintenance", 100, null)], 950, 1, 1000)).toBe(0);
    expect(nearest([ev("maintenance", 100, null)], 1001, 1, 1000)).toBe(-1);
  });
});
