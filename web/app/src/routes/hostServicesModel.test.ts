// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import { facts, needsSomeone, openingView, serviceName, serviceOfIncident, shown, summary, viewCounts, type HostService } from "./hostServicesModel";

const t = ((k: string, o?: Record<string, unknown>) => (o ? `${k} ${JSON.stringify(o)}` : k)) as unknown as TFunction;

const svc = (unit: string, over: Partial<HostService> = {}): HostService => ({ unit, state: "active", scheduled: false, reported: true, watched: true, ...over });

const backup = svc("backup.service", { state: "failed", watched: false, unwatched_by: "alex", unwatched_at: "2026-12-24T10:00:00Z" });
const old = svc("old.service", { state: "", reported: false, watched: false });
const list = [
  svc("nginx.service", { state: "failed", incident: 7 }),
  backup,
  svc("certbot.service", { state: "inactive", scheduled: true }),
  svc("sshd.service"),
  old,
];

describe("the services of a host", () => {
  it("counts each view, a service left out that the report lost among the not monitored", () => {
    expect(viewCounts(list)).toEqual({ all: 5, failed: 2, scheduled: 1, unwatched: 2 });
  });

  it("opens on the failed ones only while one of them is still monitored", () => {
    expect(openingView(list)).toBe("failed");
    expect(openingView(list.filter((s) => s.unit !== "nginx.service"))).toBe("all");
    expect(list.filter(needsSomeone).map((s) => s.unit)).toEqual(["nginx.service"]);
  });

  it("filters by view, and a search looks at every service", () => {
    expect(shown(list, "unwatched", "").map((s) => s.unit)).toEqual(["backup.service", "old.service"]);
    expect(shown(list, "failed", "SSH").map((s) => s.unit)).toEqual(["sshd.service"]);
  });

  it("names a service as a person does and says who left it out", () => {
    expect(serviceName("backup.service")).toBe("backup");
    expect(serviceName("nginx")).toBe("nginx");
    const now = Date.parse("2026-12-24T12:00:00Z");
    expect(facts(backup, t, now)).toBe('services.unwatched_by {"who":"alex","age":"health.age_hours {\\"count\\":2}"}');
    expect(facts(old, t, now)).toBe("services.gone");
  });

  it("says how many and how old, and what the agent left out", () => {
    const now = Date.parse("2026-12-24T12:02:00Z");
    expect(summary({ has_report: false, omitted: 0, services: [] }, t, now)).toBe("");
    expect(summary({ has_report: true, received_at: "2026-12-24T12:00:00Z", omitted: 3, services: list }, t, now)).toBe(
      'services.summary {"count":4,"age":"health.age_minutes {\\"count\\":2}"} · services.omitted {"count":3}',
    );
  });

  it("finds the service of an incident, and nothing in any other", () => {
    expect(serviceOfIncident("@linux_unit_failed|nas1|backup.service")).toEqual({ host: "nas1", unit: "backup.service", task: false });
    expect(serviceOfIncident("@linux_task_failed|nas1|certbot.service")).toEqual({ host: "nas1", unit: "certbot.service", task: true });
    expect(serviceOfIncident("@linux_disk_full|nas1|/")).toBeNull();
    expect(serviceOfIncident("nas1")).toBeNull();
  });
});
