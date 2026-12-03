// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import enCatalog from "../locales/en.json";
import { ageText, incidentLink, rows, verdictText, type Health, type Row } from "./hostHealthModel";

// A t() that reads the real English catalog, with i18next's plural suffixes and {{x}} fields.
const t = ((key: string, o: Record<string, unknown> = {}) => {
  const cat = enCatalog as Record<string, string>;
  const plural = typeof o.count === "number" ? (o.count === 1 ? "_one" : "_other") : "";
  const text = cat[key + plural] ?? cat[key] ?? (o.defaultValue as string | undefined) ?? key;
  return text.replace(/\{\{(\w+)\}\}/g, (_, k: string) => String(o[k] ?? ""));
}) as never;

const now = Date.parse("2026-11-29T12:00:00Z");
const base = (items: Health["items"], attention = 0, unknown = 0): Health => ({ attention, unknown, at: "2026-11-29T12:00:00Z", items });

describe("ageText", () => {
  it("says days, hours or minutes, never a bare number", () => {
    expect(ageText(41 * 86400, t)).toBe("41 days");
    expect(ageText(5 * 3600 + 10, t)).toBe("5 hours");
    expect(ageText(90, t)).toBe("1 minute");
    expect(ageText(-5, t)).toBe("1 minute");
  });
});

describe("verdictText", () => {
  it("says what needs someone, and what is not known apart from it", () => {
    expect(verdictText(base([], 2, 0), t)).toEqual({ main: "2 to look at", extra: "" });
    expect(verdictText(base([], 0, 0), t)).toEqual({ main: "All passing", extra: "" });
    expect(verdictText(base([], 0, 1), t)).toEqual({ main: "All passing", extra: "1 not known" });
    expect(verdictText(base([], 1, 3), t)).toEqual({ main: "1 to look at", extra: "3 not known" });
  });
});

describe("rows", () => {
  const words = (h: Health) => {
    const m = new Map(rows(h, t, "en", now).map((r) => [r.id, r]));
    return (id: string): Row => {
      const r = m.get(id);
      if (!r) throw new Error("no row " + id);
      return r;
    };
  };

  it("words a healthy host", () => {
    const w = words(
      base([
        { id: "agent", state: "ok", value: { version: "0.1.0", connected: true, behind: false } },
        { id: "boot", state: "ok", chart: "uptime", value: { uptime_s: 41 * 86400, shutdown: "clean" } },
        { id: "oom", state: "ok", value: { kills_24h: 0 } },
        { id: "kernel", state: "ok", value: { flags: [] } },
        { id: "clock", state: "ok", value: { synchronised: true } },
        { id: "updates", state: "note", value: { pending: 12, security: 3, lists_age_s: 26 * 3600 } },
        { id: "reboot_required", state: "ok", value: { required: false } },
        { id: "swap", state: "ok", value: { total_bytes: 2e9, used_percent: 4 } },
      ]),
    );
    expect(w("agent").fact).toBe("Version 0.1.0, connected");
    expect(w("boot").fact).toBe("Started 41 days ago");
    expect(w("boot").note).toBe("after a clean shutdown");
    expect(w("oom").fact).toBe("None in the last 24 hours");
    expect(w("kernel").fact).toBe("No faults flagged");
    expect(w("clock").fact).toBe("Synchronised");
    expect(w("updates").fact).toBe("12 pending, 3 security");
    expect(w("updates").note).toBe("lists refreshed 26 hours ago");
    expect(w("reboot_required").fact).toBe("Not required");
    expect(w("swap").fact).toContain("4%");
  });

  it("words what needs someone, with its incident", () => {
    const w = words(
      base(
        [
          { id: "oom", state: "attention", severity: "critical", incident: 9, value: { kills_24h: 4 } },
          { id: "kernel", state: "attention", severity: "medium", incident: 3, value: { flags: ["oops", "warning"] } },
          { id: "reboot_required", state: "attention", severity: "info", incident: 5, since: "2026-11-20T12:00:00Z", value: { required: true } },
        ],
        3,
      ),
    );
    expect(w("oom").fact).toBe("4 programs stopped in the last 24 hours");
    expect(incidentLink(w("oom"))).toBe("/incidents/9");
    expect(w("kernel").fact).toBe("Flagged: kernel oops, kernel warning");
    expect(w("reboot_required").fact).toBe("Required for 9 days");
  });

  it("says where the latest out-of-memory kill happened (#329)", () => {
    const one = (value: Record<string, unknown>) => words(base([{ id: "oom", state: "note", value: { kills_24h: 8, ...value } }]))("oom");
    expect(one({ last_scope: "host", last_process: "java" }).note).toBe("The whole machine ran out of memory; java was stopped");
    expect(one({ last_scope: "cgroup", last_process: "notes-server", last_place_kind: "lxc", last_place: "notes", last_place_named: true }).note).toBe(
      "notes reached its own memory limit and notes-server was stopped; the host was not out of memory",
    );
    expect(one({ last_scope: "cgroup", last_process: "app", last_place_kind: "lxc", last_place: "117", last_place_named: false }).note).toContain("container 117 reached");
    expect(one({ last_scope: "cgroup", last_process: "app", last_place_kind: "service", last_place: "foo.service" }).note).toContain("the foo service reached");
    expect(one({ last_scope: "cgroup" }).note).toBe("A container or service reached its own memory limit and a program was stopped; the host was not out of memory");
    expect(one({}).note).toBe("");
  });

  it("says unknown plainly, with why", () => {
    const w = words(
      base(
        [
          { id: "reboot_required", state: "unknown", why: "no_marker" },
          { id: "updates", state: "unknown", why: "unsupported" },
          { id: "kernel", state: "unknown", why: "agent_old" },
        ],
        0,
        3,
      ),
    );
    expect(w("reboot_required").fact).toBe("Unknown");
    expect(w("reboot_required").note).toBe("this system has no reboot-required marker and no kernel files to compare");
    expect(w("updates").note).toBe("this system's package manager is not read");
    expect(w("kernel").note).toBe("the agent is older than this check: update the agent");
    expect(incidentLink(w("kernel"))).toBeNull();
  });

  it("does not claim a clean shutdown it does not know", () => {
    const w = words(base([{ id: "boot", state: "ok", value: { uptime_s: 3600, shutdown: "unknown", shutdown_why: "baseline" } }]));
    expect(w("boot").note).toBe("whether the shutdown before it was clean is not known yet");
    const none = words(base([{ id: "boot", state: "ok", value: { uptime_s: 3600, shutdown: "unknown", shutdown_why: "no_agent" } }]));
    expect(none("boot").note).toBe("");
  });

  it("a host with no swap and a silent agent", () => {
    const w = words(
      base([
        { id: "swap", state: "ok", value: { total_bytes: 0 } },
        { id: "agent", state: "note", value: { version: "0.0.30", connected: false, behind: true } },
      ]),
    );
    expect(w("swap").fact).toBe("No swap");
    expect(w("agent").fact).toBe("Version 0.0.30, not connected");
    expect(w("agent").note).toBe("an update is available");
  });
  it("words the ports and the firewall, and points at the block that says more", () => {
    const w = words(
      base([
        { id: "ports", state: "attention", severity: "medium", incident: 4, value: { listening: 5, loopback: 2, new: 1, exposed: 1, probe: true } },
        { id: "firewall", state: "note", since: "2026-11-29T10:00:00Z", value: { active: false, files: 3, reduced: ["service_stopped"] } },
      ]),
    );
    expect(w("ports").fact).toBe("5 open to other machines, 1 new, 1 reachable from the server");
    expect(w("ports").note).toBe("2 on this machine only");
    expect(w("ports").section).toBe("ports");
    expect(w("firewall").fact).toBe("Not running");
    expect(w("firewall").note).toBe("its service is stopped or switched off · changed 2 hours ago · 3 files watched");
  });

  it("says the reachability check is off when a port is new and cannot be checked", () => {
    const w = words(base([{ id: "ports", state: "note", value: { listening: 2, loopback: 0, new: 1, exposed: 0, probe: false } }]));
    expect(w("ports").note).toBe("the server's reachability check is off");
  });
});
