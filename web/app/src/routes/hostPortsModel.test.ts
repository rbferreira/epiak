// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import enCatalog from "../locales/en.json";
import { firewallText, portRows, summary, type PortListener, type PortsAnswer } from "./hostPortsModel";

const t = ((key: string, o: Record<string, unknown> = {}) => {
  const cat = enCatalog as Record<string, string>;
  const plural = typeof o.count === "number" ? (o.count === 0 ? "_zero" : o.count === 1 ? "_one" : "_other") : "";
  const text = cat[key + plural] ?? cat[key] ?? (o.defaultValue as string | undefined) ?? key;
  return text.replace(/\{\{(\w+)\}\}/g, (_, k: string) => String(o[k] ?? ""));
}) as never;

function at<T>(a: T[], i: number): T {
  const v = a[i];
  if (v === undefined) throw new Error("no element " + i);
  return v;
}

function at2<T>(o: Record<string, T>, k: string): T {
  const v = o[k];
  if (v === undefined) throw new Error("no " + k);
  return v;
}

const now = Date.parse("2026-11-29T12:00:00Z");
const l = (o: Partial<PortListener>): PortListener => ({
  proto: "tcp", addr: "0.0.0.0", port: 80, scope: "any", first_seen: "2026-11-01T00:00:00Z", last_seen: "2026-11-29T12:00:00Z",
  reachable: "yes", accepted: false, new: false, exposed: false, ...o,
});
const answer = (listeners: PortListener[], extra: Partial<PortsAnswer> = {}): PortsAnswer => ({ probe: true, has_report: true, listeners, firewall: null, ...extra });

describe("portRows", () => {
  it("merges one port bound on several addresses and puts what needs someone first", () => {
    const rows = portRows(
      answer([
        l({ port: 22, process: "sshd" }),
        l({ port: 6379, addr: "127.0.0.1", scope: "loopback", reachable: "unknown" }),
        l({ port: 8080, new: true, exposed: true, process: "python3", first_seen: "2026-11-29T09:00:00Z" }),
        l({ port: 8080, addr: "::", new: true, exposed: true, process: "python3", first_seen: "2026-11-29T09:00:00Z" }),
        l({ port: 9000, new: true, reachable: "no", first_seen: "2026-11-29T10:00:00Z" }),
      ]),
      t,
      now,
    );
    expect(rows.map((r) => [r.name, r.state])).toEqual([["tcp/8080", "exposed"], ["tcp/9000", "new"], ["tcp/22", "plain"], ["tcp/6379", "local"]]);
    expect(at(rows, 0).where).toBe("All addresses");
    expect(at(rows, 0).seen).toBe("new, 3 hours ago");
    expect(at(rows, 0).reach).toContain("reachable from other machines");
    expect(at(rows, 1).reach).toContain("could not");
    expect(at(rows, 3).where).toBe("This machine only");
  });

  it("offers every port to be disabled, and a disabled one to be enabled (#418)", () => {
    const rows = portRows(
      answer([
        l({ port: 8080, new: true }),
        l({ port: 8081, accepted: true }),
        l({ port: 22 }),
        l({ port: 6379, addr: "127.0.0.1", scope: "loopback", reachable: "unknown" }),
        l({ port: 6380, addr: "127.0.0.1", scope: "loopback", reachable: "unknown", accepted: true }),
        l({ proto: "udp", port: 5353, reachable: "unknown", accepted: true }),
      ]),
      t,
      now,
    );
    const by = Object.fromEntries(rows.map((r) => [r.name, r]));
    for (const name of ["tcp/8080", "tcp/22", "tcp/6379"]) {
      expect([name, at2(by, name).action, at2(by, name).disabled]).toEqual([name, "disable", false]);
    }
    for (const name of ["tcp/8081", "tcp/6380", "udp/5353"]) {
      expect([name, at2(by, name).action, at2(by, name).disabled]).toEqual([name, "enable", true]);
    }
    expect(at2(by, "tcp/8081").state).toBe("disabled");
    // A port only this machine reaches stays among the local ones, and counts as nothing open.
    expect(at2(by, "tcp/6380").state).toBe("local");
    expect(at2(by, "udp/5353").reach).toBe("Raises no alert and the server does not connect to it");
  });

  it("says why UDP, a short-lived port and an unchecked port are not reachable-or-not", () => {
    const rows = portRows(
      answer([l({ proto: "udp", port: 5353, reachable: "unknown" }), l({ port: 41000, ephemeral: true, reachable: "unknown" }), l({ port: 3000, reachable: "untested" })], { probe: false }),
      t,
      now,
    );
    const by = Object.fromEntries(rows.map((r) => [r.name, r]));
    expect(at2(by, "udp/5353").reach).toContain("never raises an alert");
    expect(at2(by, "tcp/41000").reach).toContain("never raises an alert");
    expect(at2(by, "tcp/3000").reach).toContain("switched off");
  });

  it("words each address's own answer, a disabled port, and a port that went", () => {
    const rows = portRows(
      answer([
        l({ port: 8080, addr: "198.51.100.7", scope: "specific", reachable: "unknown" }),
        l({ port: 8080, reachable: "yes" }),
        l({ port: 9090, addr: "198.51.100.7", scope: "specific", reachable: "unknown" }),
        l({ port: 8081, accepted: true, reachable: "no" }),
        l({ port: 7000, gone_at: "2026-11-29T09:00:00Z" }),
        l({ port: 7001, gone_at: "2026-11-29T09:00:00Z" }),
        l({ port: 7001, addr: "::" }),
      ]),
      t,
      now,
    );
    const by = Object.fromEntries(rows.map((r) => [r.name, r]));
    expect(at2(by, "tcp/8080").reach).toContain("reachable from other machines");
    expect(at2(by, "tcp/9090").reach).toContain("address other than");
    expect(at2(by, "tcp/8081").reach).toBe("Raises no alert and the server does not connect to it");
    expect(at2(by, "tcp/7000").seen).toBe("not listening for 3 hours; kept for a day in case it comes back");
    expect(at2(by, "tcp/7001").seen).not.toContain("not listening");
  });

  it("says that Docker publishes a port and names its container", () => {
    const r = at(portRows(answer([l({ port: 8088, process: "docker-proxy", docker: true, container: "web" })]), t, now), 0);
    expect(r.docker).toContain("Docker");
    expect(r.container).toBe("web");
  });
});

describe("summary and firewallText", () => {
  it("counts what other machines can try, what is new and what is local", () => {
    const a = answer([l({ port: 22 }), l({ port: 8080, new: true }), l({ port: 6379, addr: "127.0.0.1", scope: "loopback" })]);
    expect(summary(a, t)).toBe("2 ports open to other machines · 1 new · 1 on this machine only");
    expect(summary(answer([]), t)).toBe("No ports open to other machines");
  });

  it("leaves a port that stopped listening out of the counts, though the list still shows it", () => {
    const a = answer([l({ port: 22 }), l({ port: 7000, new: true, gone_at: "2026-11-29T09:00:00Z" })]);
    expect(summary(a, t)).toBe("1 port open to other machines");
    expect(portRows(a, t, now).map((r) => r.name)).toContain("tcp/7000");
  });

  it("words the firewall and why it is reduced", () => {
    const fw = { report: { services: [{ name: "ufw", state: "inactive" }], files: [{ path: "/etc/ufw/user.rules", hash: "x", rules: 2 }] }, received_at: "", active: false, protected_once: true, changed_at: "2026-11-29T11:00:00Z", reduced: ["service_stopped"] };
    expect(firewallText(fw, t, now)).toEqual({
      state: "Not running (ufw)",
      notes: ["its service is stopped or switched off", "changed 60 minutes ago", "1 configuration file watched"],
    });
    expect(firewallText(null, t, now).state).toBe("Not reported");
    expect(firewallText({ ...fw, active: null, reduced: [] }, t, now).state).toContain("not known");
  });
});
