// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import {
  alertName,
  asSortKey,
  barWidth,
  grouped,
  groupCounts,
  hostCounts,
  hostRule,
  hostViewCounts,
  inHostView,
  isCoolifyServer,
  isServer,
  labelKeysOf,
  labelSortKey,
  labelValue,
  needsAttention,
  nextSort,
  originOf,
  phoneLine,
  readHostsState,
  shortAlertName,
  sortRows,
  writeHostsState,
  type HostInfo,
} from "./hosts-data";
import type { IncidentSummary, OverviewRow } from "./overview-data";

const row = (name: string, state: string): OverviewRow => ({ key: "host:" + name, name, kind: "host", state, problems: 0 });

describe("hostCounts", () => {
  it("counts maintenance as neither up nor down", () => {
    const hosts = [row("a", "up"), row("b", "up"), row("c", "down"), row("d", "maintenance"), row("e", "maintenance"), row("f", "impacted"), row("g", "unknown")];
    expect(hostCounts(hosts)).toEqual({ total: 7, up: 2, down: 1, maintenance: 2, restarting: 0, disabled: 0, impacted: 1 });
  });
  it("counts a restarting host apart: not down, not impacted (spec 116)", () => {
    const hosts = [row("a", "up"), row("b", "restarting"), row("c", "down")];
    expect(hostCounts(hosts)).toEqual({ total: 3, up: 1, down: 1, maintenance: 0, restarting: 1, disabled: 0, impacted: 0 });
  });
  it("counts a disabled host apart: neither up nor down", () => {
    const hosts = [row("a", "up"), row("b", "disabled"), row("c", "disabled"), row("d", "down")];
    expect(hostCounts(hosts)).toEqual({ total: 4, up: 1, down: 1, maintenance: 0, restarting: 0, disabled: 2, impacted: 0 });
  });
  it("is all zeros with no hosts", () => {
    expect(hostCounts([])).toEqual({ total: 0, up: 0, down: 0, maintenance: 0, restarting: 0, disabled: 0, impacted: 0 });
  });
});

describe("hosts state in the URL", () => {
  it("round-trips search, label, view and sort", () => {
    const state = { search: "web", label: "site=a", view: "maintenance" as const, sort: ["cpu", true] as const };
    const q = writeHostsState(state);
    expect(q.toString()).toBe("q=web&label=site%3Da&view=maintenance&sort=-cpu");
    expect(readHostsState(q)).toEqual(state);
  });
  it("is empty by default and ignores an unknown sort or view", () => {
    expect(writeHostsState(readHostsState(new URLSearchParams()))).toEqual(new URLSearchParams());
    expect(readHostsState(new URLSearchParams("sort=bogus")).sort).toBeNull();
    expect(readHostsState(new URLSearchParams("sort=name")).sort).toEqual(["name", false]);
    expect(readHostsState(new URLSearchParams("view=bogus")).view).toBeNull();
  });
  it("reads the old problems toggle as the attention view", () => {
    expect(readHostsState(new URLSearchParams("problems=1")).view).toBe("attention");
  });
});

describe("nextSort", () => {
  it("starts a number high to low and a name low to high, then flips", () => {
    expect(nextSort(null, "disk")).toEqual(["disk", true]);
    expect(nextSort(null, "name")).toEqual(["name", false]);
    expect(nextSort(["disk", true], "disk")).toEqual(["disk", false]);
    expect(nextSort(["disk", true], "cpu")).toEqual(["cpu", true]);
  });
});

describe("sortRows", () => {
  const rows = [{ name: "a", v: 5 }, { name: "b", v: undefined }, { name: "c", v: 9 }, { name: "d", v: 5 }];
  const value = (r: { v: number | undefined }) => r.v;
  it("sorts high to low with no data last", () => {
    expect(sortRows(rows, ["cpu", true], value).map((r) => r.name)).toEqual(["c", "a", "d", "b"]);
  });
  it("sorts low to high with no data still last, ties by name", () => {
    expect(sortRows(rows, ["cpu", false], value).map((r) => r.name)).toEqual(["a", "d", "c", "b"]);
  });
});

describe("needsAttention", () => {
  it("is a host down, impacted, unknown, with failing parts, an open alert or a number past its limit", () => {
    expect(needsAttention(row("a", "up"), undefined)).toBe(false);
    expect(needsAttention(row("a", "down"), undefined)).toBe(true);
    expect(needsAttention(row("a", "impacted"), undefined)).toBe(true);
    expect(needsAttention(row("a", "unknown"), undefined)).toBe(true);
    expect(needsAttention({ ...row("a", "up"), problems: 1 }, undefined)).toBe(true);
    expect(needsAttention({ ...row("a", "up"), alerts: [380] }, undefined)).toBe(true);
    expect(needsAttention(row("a", "up"), { disk: 92 })).toBe(true);
    expect(needsAttention(row("a", "up"), { cpu: 3 })).toBe(false);
  });
  it("is never a host in maintenance or disabled: nobody has to look at it now", () => {
    expect(needsAttention(row("a", "maintenance"), { disk: 99 })).toBe(false);
    expect(needsAttention(row("a", "disabled"), { disk: 99 })).toBe(false);
  });
  it("is never a host that restarts (spec 116): it sorts, filters and has no rule as in maintenance", () => {
    const r = row("a", "restarting");
    expect(needsAttention(r, { disk: 99 })).toBe(false);
    expect(inHostView(r, undefined, "attention")).toBe(false);
    expect(inHostView(r, undefined, "up")).toBe(false);
    expect(inHostView(r, undefined, "maintenance")).toBe(true);
    expect(inHostView(r, undefined, "all")).toBe(true);
    expect(hostRule(r, undefined, [])).toBeUndefined();
  });
});

describe("views", () => {
  const rows = [
    row("ok", "up"),
    row("full", "up"),
    { ...row("swap", "up"), alerts: [380] },
    row("down", "down"),
    row("maint", "maintenance"),
    row("off", "disabled"),
  ];
  const metrics = new Map([["full", { disk: 92 }]]);
  it("split the rows: each in one of attention, up, maintenance and disabled", () => {
    expect(hostViewCounts(rows, metrics)).toEqual({ attention: 3, up: 1, maintenance: 1, disabled: 1, all: 6 });
    for (const r of rows) {
      const m = metrics.get(r.name);
      const views = (["attention", "up", "maintenance", "disabled"] as const).filter((v) => inHostView(r, m, v));
      expect(views).toHaveLength(1);
    }
  });
});

describe("origins and groups (spec 078)", () => {
  const info = (name: string, extra: Partial<HostInfo> = {}): HostInfo => ({ name, depends_on: [], ...extra });
  const hosts: Record<string, HostInfo> = {
    pve1: info("pve1", { proxmox: { cluster: "homelab", id: "node/pve1" } }),
    cloudflare: info("cloudflare", { proxmox: { cluster: "homelab", id: "lxc/102" }, runs_on: "pve1" }),
    localhost: info("localhost", { coolify: { instance: "coolify", id: "server/abc" } }),
    grafana: info("grafana", { coolify: { instance: "coolify", id: "application/x" } }),
    "ap-lobby": info("ap-lobby", { plugin: { plugin: "unifi", id: "ap/1c" } }),
    internet: info("internet"),
  };
  const rows = [
    row("internet", "up"),
    row("grafana", "up"),
    { ...row("site", "up"), kind: "check" as const, key: "check:1" },
    row("ap-lobby", "up"),
    row("cloudflare", "up"),
    row("pve1", "up"),
    row("localhost", "up"),
  ];
  it("groups Proxmox, Coolify, plugins, hand-added hosts, then checks, keeping the order inside", () => {
    const gs = grouped(rows, (r) => originOf(r, hosts[r.name]));
    expect(gs.map((g) => g.key)).toEqual(["proxmox:homelab", "coolify:coolify", "plugin:unifi", "manual:", "checks:"]);
    expect(gs[0]?.rows.map((r) => r.name)).toEqual(["cloudflare", "pve1"]);
    expect(gs[1]?.rows.map((r) => r.name)).toEqual(["grafana", "localhost"]);
  });
  it("knows the servers: a Proxmox node and a Coolify server, a Coolify server on Proxmox being a guest there", () => {
    const cool = info("app-node1", { proxmox: { cluster: "homelab", id: "lxc/117" }, coolify: { instance: "coolify", id: "server/x" } });
    expect(["pve1", "cloudflare", "localhost", "grafana", "internet"].filter((n) => isServer(hosts[n]))).toEqual(["pve1", "localhost"]);
    expect([isServer(cool), isCoolifyServer(cool)]).toEqual([false, true]);
  });
});

describe("barWidth", () => {
  it("keeps a bar inside its track", () => {
    expect([barWidth(-3), barWidth(42), barWidth(130)]).toEqual([0, 42, 100]);
  });
});

describe("phoneLine", () => {
  const names = { cpu: "CPU", memory: "Mem", disk: "Disk" };
  it("writes the numbers on one line with the fullest disk's mount and each part's level", () => {
    const parts = phoneLine({ cpu: 12.2, memory: 79.4, disk: 94.4, diskMount: "/mnt/data" }, names);
    expect(parts.map((p) => p.text).join(" · ")).toBe("CPU 12% · Mem 79% · Disk 94% /mnt/data");
    expect(parts.map((p) => p.level)).toEqual(["ok", "ok", "warn"]);
  });
  it("leaves out what has no data and is empty without any", () => {
    expect(phoneLine({ memory: 40 }, names).map((p) => p.text)).toEqual(["Mem 40%"]);
    expect(phoneLine(undefined, names)).toEqual([]);
  });
});

describe("sorting by label and by what a host runs on (spec 021)", () => {
  const labelled = (name: string, labels?: Record<string, string>): OverviewRow => ({ ...row(name, "up"), labels });
  const rows = [
    labelled("web1", { projeto: "shop", env: "prod" }),
    labelled("web2", { projeto: "lab" }),
    labelled("db1", { env: "prod" }),
    labelled("web3", { projeto: "shop" }),
    labelled("old"),
    labelled("web10", { projeto: "10" }),
    labelled("web9", { projeto: "9" }),
  ];
  const by = (key: "label:projeto" | "label:env", desc = false) =>
    sortRows(rows, [key, desc], (r, k) => labelValue(r, k)).map((r) => r.name);

  it("groups the rows by the value of the key, those without it last, ties by name", () => {
    expect(by("label:projeto")).toEqual(["web9", "web10", "web2", "web1", "web3", "db1", "old"]);
    expect(by("label:env")).toEqual(["db1", "web1", "old", "web10", "web2", "web3", "web9"]);
  });
  it("reverses the values but keeps the rows without the key last", () => {
    expect(by("label:projeto", true)).toEqual(["web1", "web3", "web2", "web10", "web9", "db1", "old"]);
  });
  it("orders what a host runs on, text with digits as numbers", () => {
    const hosts = [{ name: "a", on: "node10" }, { name: "b", on: "node2" }, { name: "c", on: undefined }, { name: "d", on: "node2" }];
    expect(sortRows(hosts, ["runs_on", false], (r) => r.on).map((r) => r.name)).toEqual(["b", "d", "a", "c"]);
  });
  it("keeps the label sort in the URL and reads it back", () => {
    const state = { search: "", label: "env=prod", view: null, sort: ["label:projeto", true] as const };
    const q = writeHostsState(state);
    expect(q.toString()).toBe("label=env%3Dprod&sort=-label%3Aprojeto");
    expect(readHostsState(q)).toEqual(state);
    expect(readHostsState(new URLSearchParams("sort=runs_on")).sort).toEqual(["runs_on", false]);
  });
  it("knows a label sort from a column and refuses a bare 'label:'", () => {
    expect(asSortKey("label:site")).toBe("label:site");
    expect(asSortKey("label:")).toBeNull();
    expect(asSortKey("labels")).toBeNull();
    expect(labelSortKey(["label:site", false])).toBe("site");
    expect(labelSortKey(["cpu", true])).toBeNull();
    expect(labelSortKey(null)).toBeNull();
  });
  it("lists the keys the rows carry, sorted", () => {
    expect(labelKeysOf(rows)).toEqual(["env", "projeto"]);
    expect(labelKeysOf([])).toEqual([]);
  });
  it("starts a label or parent sort low to high", () => {
    expect(nextSort(null, "label:site")).toEqual(["label:site", false]);
    expect(nextSort(["runs_on", false], "runs_on")).toEqual(["runs_on", true]);
  });
});

describe("groupCounts", () => {
  it("leaves out a count of zero", () => {
    expect(groupCounts("proxmox", 0, 1)).toEqual([{ key: "hosts.ctx_guests", count: 1 }]);
    expect(groupCounts("coolify", 0, 3)).toEqual([{ key: "hosts.ctx_apps", count: 3 }]);
    expect(groupCounts("coolify", 2, 0)).toEqual([{ key: "hosts.ctx_servers", count: 2 }]);
  });
  it("keeps both when both are there, nodes before guests", () => {
    expect(groupCounts("proxmox", 2, 5)).toEqual([
      { key: "hosts.ctx_nodes", count: 2 },
      { key: "hosts.ctx_guests", count: 5 },
    ]);
  });
  it("says nothing for the other kinds", () => {
    expect(groupCounts("manual", 0, 4)).toEqual([]);
    expect(groupCounts("plugin", 1, 4)).toEqual([]);
    expect(groupCounts("checks", 0, 4)).toEqual([]);
  });
});

// Spec 096 (#315): a host's own incident is on its row while the host answers and the incident is
// still open; the row words it apart, not as a threshold's name.
describe("alertName", () => {
  it("names a threshold by its title without the host, and its short value (spec 099)", () => {
    const cases: [string, string, string, string][] = [
      ["Heavy swap use on app-node3", "100.0% (limit 80%)", "app-node3", "Heavy swap use 100.0%"],
      ["Pouca memória em web1", "4,2% (limite 5%)", "web1", "Pouca memória 4,2%"],
      ["Disk /var almost full on web1", "91.5% (limit 90%)", "web1", "Disk /var almost full 91.5%"],
      ["blog on docker1 fails its health check", "the check is the container's own, set in its image or compose file", "docker1", "blog fails its health check"],
      ["web1 restarted without a clean shutdown", "less than an hour ago", "web1", "restarted without a clean shutdown"],
      ["Errors on port 3 of sw1", "0.5 (limit 0.1)", "sw1", "Errors on port 3 0.5"],
      // a rule's own name, as spec 002 writes it
      ["cpu_hot · app-node3", "the rule's expression returns 1", "app-node3", "cpu_hot"],
      // another host's name is not taken for this one's
      ["Low memory on web10", "4.2% (limit 5%)", "web1", "Low memory on web10 4.2%"],
    ];
    for (const [root_name, reason, host, want] of cases) {
      expect(alertName({ root: "threshold:4/a", root_name, reason }, host)).toBe(want);
    }
  });
  it("never returns an empty label", () => {
    expect(alertName({ root: "threshold:4/a", root_name: "", reason: "no reply" }, "app-node3")).toBe("threshold:4/a");
    expect(alertName({ root: "threshold:4/a", root_name: "  ", reason: "100.0%" }, "app-node3")).toBe("threshold:4/a");
    expect(alertName({ root: "check:7", root_name: "web1", reason: "" }, "web1")).toBe("web1");
  });
  it("leaves the host's own incident to the row", () => {
    expect(alertName({ root: "host:sensor1", root_name: "sensor1", reason: "no reply to ping" }, "sensor1")).toBeNull();
  });
});

// MESSAGES.md: a host's row calls a limit by its short name from the server, with its value.
describe("alertName with the server's short name", () => {
  it("shows the part and the current value", () => {
    const i = { root: "threshold:4/a", root_name: "O host web1 está com pouca memória", reason: "agora 4,2% · limite 5%", part: "pouca memória" };
    expect(alertName(i, "web1")).toBe("pouca memória · 4,2%");
    expect(alertName({ ...i, reason: "now 12.5% · limit 5%", part: "low memory" }, "web1")).toBe("low memory · 12.5%");
    expect(alertName({ ...i, reason: "o serviço parou com erro e não voltou sozinho", part: "serviço chronyd falhou" }, "web1")).toBe("serviço chronyd falhou");
    expect(alertName({ ...i, reason: "há 9 dias", part: "reinício pendente" }, "web1")).toBe("reinício pendente · há 9 dias");
  });
});

describe("hostRule", () => {
  const inc = (id: number, severity: string, over: Partial<IncidentSummary> = {}): IncidentSummary => ({
    id,
    root: "threshold:1/a",
    root_name: "alert",
    severity,
    state: "open",
    reason: "reason",
    maintenance: false,
    impacted_count: 0,
    acknowledged_by: null,
    opened_at: "2026-12-03T07:00:00Z",
    ...over,
  });

  it("uses critical when down, worst open incident severity otherwise, and medium for warning limits or impacted", () => {
    expect(hostRule(row("sensor1", "down"), undefined, [])).toBe("critical");
    expect(hostRule({ ...row("docker1", "up"), alerts: [1, 2] }, undefined, [inc(1, "medium"), inc(2, "high")])).toBe("high");
    expect(hostRule({ ...row("web1", "up"), alerts: [3] }, undefined, [inc(3, "low")])).toBe("low");
    expect(hostRule(row("disk1", "up"), { disk: 92 }, [])).toBe("medium");
    expect(hostRule(row("disk2", "up"), { disk: 97 }, [])).toBe("critical");
    expect(hostRule(row("dep1", "impacted"), undefined, [])).toBe("medium");
  });

  it("uses a failing check's severity when known, else high, and draws no rule when nothing is open", () => {
    expect(
      hostRule({ ...row("git1", "up"), problems: 1 }, undefined, [inc(9, "medium", { root: "check:9", root_name: "git1/http" })]),
    ).toBe("medium");
    expect(hostRule({ ...row("git1", "up"), problems: 1 }, undefined, [])).toBe("high");
    expect(hostRule(row("ok", "up"), { cpu: 10 }, [])).toBeUndefined();
    expect(hostRule(row("unk", "unknown"), undefined, [])).toBeUndefined();
    expect(hostRule(row("maint", "maintenance"), { disk: 99 }, [inc(1, "critical")])).toBeUndefined();
    expect(hostRule(row("off", "disabled"), { disk: 99 }, [inc(1, "critical")])).toBeUndefined();
    expect(hostRule({ ...row("info1", "up"), alerts: [4] }, undefined, [inc(4, "info")])).toBeUndefined();
  });
});

describe("shortAlertName", () => {
  const t = (key: string) => key;

  it("shortens sentences for containers, new ports and the host's own incident while keeping the full sentence in title", () => {
    const port = shortAlertName(
      { root: "threshold:2/p", root_name: "Porta nova tcp/8080", title: "Porta nova tcp/8080 em docker1", reason: "alcançável" },
      "docker1",
      t,
    );
    expect(port.label).toBe("hosts.mark_new_port");
    expect(port.title).toContain("Porta nova tcp/8080");

    const ctr = shortAlertName(
      { root: "threshold:3/c", root_name: "Contêiner paperless-web-1 falha na verificação de saúde", reason: "healthcheck" },
      "docker1",
      t,
    );
    expect(ctr.label).toBe("hosts.mark_container_failing");
    expect(ctr.title).toContain("paperless-web-1");

    const vanished = shortAlertName(
      { root: "container:docker1/ddns", root_name: "O contêiner ddns-updater no host docker1 sumiu", reason: "esperado" },
      "docker1",
      t,
    );
    expect(vanished.label).toBe("hosts.mark_container_vanished");

    const own = shortAlertName({ root: "host:web1", root_name: "web1", reason: "unstable" }, "web1", t);
    expect(own.label).toBe("hosts.own_open_short");
    expect(own.title).toContain("unstable");
  });

  it("keeps short alert names as-is and falls back to part or a clean cut for long names", () => {
    const mem = shortAlertName(
      { root: "threshold:4/a", root_name: "O host web1 está com pouca memória", reason: "agora 4,2% · limite 5%", part: "pouca memória" },
      "web1",
      t,
    );
    expect(mem.label).toBe("pouca memória · 4,2%");

    const reboot = shortAlertName(
      { root: "threshold:5/a", root_name: "O host web1 precisa reiniciar", reason: "há 9 dias", part: "reinício pendente" },
      "web1",
      t,
    );
    expect(reboot.label).toBe("reinício pendente");

    const longOther = shortAlertName(
      { root: "threshold:6/a", root_name: "A very long custom rule description that exceeds mark width", reason: "value 99" },
      "web1",
      t,
    );
    expect(longOther.label.endsWith("…")).toBe(true);
    expect(longOther.label.length).toBeLessThanOrEqual(24);
  });
});
