// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from "vitest";
import {
  alertOf,
  asDeviceType,
  buildNodes,
  gatewayOf,
  groupNodes,
  groupTree,
  hostClass,
  inFacet,
  isPublic,
  labelColors,
  topologyTree,
  categoryOf,
  collapseTree,
  collapsibleKeys,
  colorOf,
  computeFitScale,
  focusSubtree,
  HUD_RESERVE,
  MAX_ZOOM,
  MIN_ZOOM,
  minimapViewport,
  nextZoomStep,
  nodeChain,
  matches,
  nodeHref,
  parseCidr,
  parseV4,
  shapeOfType,
  subnetOf,
  type DeviceInfo,
  type HostInfo,
  type MapInput,
  type RangeInfo,
} from "./network-map";
import type { IncidentSummary, OverviewRow } from "./overview-data";
import type { TreeNode } from "./tree-layout";
import type { MapNode } from "./network-map";

const host = (name: string, address: string, extra: Partial<HostInfo> = {}): HostInfo => ({ name, address, ...extra });
const device = (id: number, address: string, extra: Partial<DeviceInfo> = {}): DeviceInfo => ({ id, address, names: [], state: "", ...extra });
const row = (name: string, state = "up"): OverviewRow => ({ key: "host:" + name, name, kind: "host", state, problems: 0 });
const inc = (root: string, severity: string, maintenance = false): IncidentSummary => ({
  id: 1,
  root: "host:" + root,
  root_name: root,
  severity,
  state: "open",
  reason: "",
  maintenance,
  impacted_count: 0,
  acknowledged_by: null,
  opened_at: "2026-11-16T00:00:00Z",
});
const at = <T,>(list: T[], i = 0): T => {
  const v = list[i];
  if (v === undefined) throw new Error("no item " + i);
  return v;
};
const input = (p: Partial<MapInput>): MapInput => ({ hosts: [], rows: [], incidents: [], devices: [], ranges: [], ...p });

describe("addresses", () => {
  it("reads IPv4 and nothing else", () => {
    expect(parseV4("192.0.2.10")).toBe(0xc000020a);
    for (const bad of ["192.0.2", "192.0.2.256", "host.test", "2001:db8::1", "", "1.2.3.4.5"]) expect(parseV4(bad)).toBeNull();
  });
  it("normalizes a CIDR to its network", () => {
    expect(parseCidr("192.0.2.77/24")?.text).toBe("192.0.2.0/24");
    expect(parseCidr("192.0.2.0/33")).toBeNull();
    expect(parseCidr("192.0.2.0")).toBeNull();
    expect(parseCidr("0.0.0.0/0")?.text).toBe("0.0.0.0/0");
  });
});

describe("subnetOf", () => {
  const ranges: RangeInfo[] = [
    { id: 1, name: "Lab", cidr: "192.0.2.0/24" },
    { id: 2, name: "Office", cidr: "192.0.2.128/25" },
  ];
  it("is the most specific registered range that holds the address", () => {
    expect(subnetOf("192.0.2.200", ranges)).toMatchObject({ key: "192.0.2.128/25", name: "Office" });
    expect(subnetOf("192.0.2.10", ranges)).toMatchObject({ key: "192.0.2.0/24", name: "Lab" });
  });
  it("is the /24 when no range holds it", () => {
    expect(subnetOf("198.51.100.7", ranges)).toEqual({ key: "198.51.100.0/24", base: parseV4("198.51.100.0") });
  });
  it("is other for a name or an IPv6 address", () => {
    expect(subnetOf("db.example.test", ranges).key).toBe("other");
    expect(subnetOf("2001:db8::1", []).key).toBe("other");
  });
});

describe("shapes", () => {
  it("maps types to a small vocabulary", () => {
    expect(shapeOfType("router")).toBe("diamond");
    expect(shapeOfType("access-point")).toBe("diamond");
    expect(shapeOfType("nas")).toBe("square");
    expect(shapeOfType("camera")).toBe("triangle");
    expect(shapeOfType("unknown")).toBe("hexagon");
  });
  it("reads a missing or odd type as unknown", () => {
    expect(asDeviceType(undefined)).toBe("unknown");
    expect(asDeviceType("toaster")).toBe("unknown");
    expect(asDeviceType("printer")).toBe("printer");
  });
  it("tells a host's class from the reader's id, then from runs on", () => {
    expect(hostClass(host("a", "", { proxmox: { id: "node/pve1" } }))).toEqual({ typeKey: "node", guest: false });
    expect(hostClass(host("a", "", { proxmox: { id: "qemu/104" } }))).toEqual({ typeKey: "vm", guest: true });
    expect(hostClass(host("a", "", { proxmox: { id: "lxc/129" } }))).toEqual({ typeKey: "container", guest: true });
    expect(hostClass(host("a", "", { coolify: { id: "server/x" } })).guest).toBe(false);
    expect(hostClass(host("a", "", { coolify: { id: "application/x" } })).typeKey).toBe("application");
    expect(hostClass(host("a", "", { runs_on: "pve1" }))).toEqual({ typeKey: "guest", guest: true });
    expect(hostClass(host("a", ""))).toEqual({ typeKey: "host", guest: false });
  });
});

describe("alertOf", () => {
  it("colors only an open incident, or impacted", () => {
    expect(alertOf(row("a"), [])).toBeUndefined();
    expect(alertOf(row("a", "maintenance"), [])).toBeUndefined();
    expect(alertOf(row("a", "impacted"), [])).toBe("medium");
    expect(alertOf(row("a", "down"), [inc("a", "high"), inc("a", "critical")])).toBe("critical");
    expect(alertOf(row("a", "up"), [inc("b", "critical")])).toBeUndefined();
    expect(alertOf(row("a", "maintenance"), [inc("a", "critical", true)])).toBeUndefined();
    // Down with no open incident, or only one in maintenance: nobody has to act, so no color.
    expect(alertOf(row("a", "down"), [])).toBeUndefined();
    expect(alertOf(row("a", "down"), [inc("a", "critical", true)])).toBeUndefined();
    expect(alertOf(undefined, [])).toBeUndefined();
  });
});

describe("buildNodes", () => {
  it("makes one node for a host and a device at the same address", () => {
    const nodes = buildNodes(input({ hosts: [host("web1", "192.0.2.10")], rows: [row("web1")], devices: [device(1, "192.0.2.10", { type: "server" })] }));
    expect(nodes).toHaveLength(1);
    expect(nodes[0]).toMatchObject({ key: "host:web1", monitored: true, deviceId: 1 });
  });
  it("merges a device already made into a host even at another address", () => {
    const nodes = buildNodes(input({ hosts: [host("web1", "192.0.2.10")], devices: [device(1, "192.0.2.99", { host: "web1" })] }));
    expect(nodes).toHaveLength(1);
  });
  it("draws a device that is no host as an unmonitored node and skips ignored ones", () => {
    const nodes = buildNodes(
      input({ devices: [device(1, "192.0.2.50", { names: ["printer.test"], type: "printer" }), device(2, "192.0.2.51", { state: "ignored" }), device(3, "192.0.2.52", { state: "known" })] }),
    );
    expect(nodes.map((x) => x.key)).toEqual(["device:1", "device:3"]);
    expect(nodes[0]).toMatchObject({ name: "printer.test", shape: "triangle", monitored: false, state: "" });
    expect(at(nodes).alert).toBeUndefined();
    expect(nodes[1]).toMatchObject({ shape: "hexagon", typeKey: "unknown", name: "192.0.2.52" });
  });
  it("works on today's API, where a device has no type", () => {
    const d = device(1, "192.0.2.5");
    delete d.type;
    expect(at(buildNodes(input({ devices: [d] }))).shape).toBe("hexagon");
  });
  it("shapes a host: guest circle, a plain machine square, a machine the device calls a router a diamond", () => {
    const nodes = buildNodes(
      input({
        hosts: [host("vm1", "192.0.2.21", { proxmox: { id: "qemu/1" } }), host("box", "192.0.2.22"), host("gw", "192.0.2.1")],
        devices: [device(1, "192.0.2.1", { type: "router" }), device(2, "192.0.2.22", { type: "server" })],
      }),
    );
    const by = Object.fromEntries(nodes.map((x) => [x.name, x]));
    expect(by.vm1?.shape).toBe("circle");
    expect(by.box?.shape).toBe("square");
    expect(by.gw).toMatchObject({ shape: "diamond", typeKey: "router" });
  });
  it("colors a host with an open incident and no one else", () => {
    const nodes = buildNodes(input({ hosts: [host("a", "192.0.2.1"), host("b", "192.0.2.2")], rows: [row("a", "down"), row("b")], incidents: [inc("a", "high")] }));
    expect(nodes.map((x) => x.alert)).toEqual(["high", undefined]);
  });
  it("puts a host with a name for an address in other", () => {
    expect(at(buildNodes(input({ hosts: [host("a", "db.example.test")] }))).subnet).toBe("other");
  });
});

describe("groups and trees", () => {
  const ranges: RangeInfo[] = [{ id: 1, name: "Office", cidr: "192.0.2.0/25" }];
  const nodes = () =>
    buildNodes(
      input({
        hosts: [host("pve1", "192.0.2.10", { proxmox: { id: "node/pve1" } }), host("vm1", "192.0.2.11", { runs_on: "pve1" }), host("far", "198.51.100.5"), host("name", "x.example.test")],
        rows: [row("pve1"), row("vm1", "down"), row("far"), row("name")],
        incidents: [inc("vm1", "critical")],
        devices: [device(1, "192.0.2.1", { type: "router", names: ["gw.test"] }), device(2, "192.0.2.60", { type: "camera" })],
        ranges,
      }),
    );
  it("makes a group per subnet in address order, other last", () => {
    const g = groupNodes(nodes(), ranges);
    expect(g.map((x) => x.subnet.key)).toEqual(["192.0.2.0/25", "198.51.100.0/24", "other"]);
    expect(at(g).subnet.name).toBe("Office");
    expect(at(g).alerts).toBe(1);
    expect(at(at(g).nodes).name).toBe("vm1"); // what is open first
  });
  it("finds the router with the lowest address as the gateway", () => {
    const g = at(groupNodes(nodes(), ranges));
    expect(gatewayOf(g)?.name).toBe("gw.test");
  });
  const names = (t: TreeNode<MapNode>): string[] => [t.row.name, ...t.children.flatMap(names)];
  it("hangs the nodes under the gateway and a guest under its machine", () => {
    const t = groupTree(at(groupNodes(nodes(), ranges)));
    expect(t?.row.kind).toBe("subnet");
    expect(t?.children.map((c) => c.row.name)).toEqual(["gw.test"]);
    const gw = t?.children[0];
    expect(gw?.children.map((c) => c.row.name).sort()).toEqual(["192.0.2.60", "pve1"]);
    expect(gw?.children.find((c) => c.row.name === "pve1")?.children.map((c) => c.row.name)).toEqual(["vm1"]);
  });
  it("hangs nodes straight under the subnet when there is no gateway", () => {
    const t = groupTree(at(groupNodes(nodes(), ranges), 1));
    expect(t?.children.map((c) => c.row.name)).toEqual(["far"]);
  });
  it("ignores a runs-on parent in another subnet", () => {
    const ns = buildNodes(input({ hosts: [host("pve1", "198.51.100.1"), host("vm1", "192.0.2.11", { runs_on: "pve1" })] }));
    const g = groupNodes(ns, []);
    const t = groupTree(g.find((x) => x.subnet.key === "192.0.2.0/24") as (typeof g)[number]);
    expect(names(t as TreeNode<MapNode>)).toEqual(["192.0.2.0/24", "vm1"]);
  });
  it("draws a host with no IPv4 address under the host it runs on, in that host's subnet", () => {
    const ns = buildNodes(
      input({
        hosts: [
          host("node1", "192.0.2.5"),
          host("app1", "app1", { runs_on: "node1" }),
          host("srv", "srv", { runs_on: "node1" }),
          host("app2", "app2", { runs_on: "srv" }),
          host("loose", "loose"),
          host("x", "x", { runs_on: "y" }),
          host("y", "y", { runs_on: "x" }),
        ],
      }),
    );
    const g = groupNodes(ns, []);
    expect(g.map((x) => x.subnet.key)).toEqual(["192.0.2.0/24", "other"]);
    expect(names(groupTree(at(g)) as TreeNode<MapNode>)).toEqual(["192.0.2.0/24", "node1", "app1", "srv", "app2"]);
    expect(at(g, 1).nodes.map((n) => n.name).sort()).toEqual(["loose", "x", "y"]);
  });
  it("survives a runs-on cycle", () => {
    const ns = buildNodes(input({ hosts: [host("a", "192.0.2.1", { runs_on: "b" }), host("b", "192.0.2.2", { runs_on: "a" })] }));
    const t = groupTree(at(groupNodes(ns, [])));
    expect(names(t as TreeNode<MapNode>).sort()).toEqual(["192.0.2.0/24", "a", "b"]);
  });
  it("hangs a router that depends on another one under it, with the other as the gateway", () => {
    const ns = buildNodes(
      input({
        hosts: [host("gw1", "192.0.2.1", { depends_on: ["gw2"] }), host("gw2", "192.0.2.2")],
        devices: [device(1, "192.0.2.1", { type: "router", host: "gw1" }), device(2, "192.0.2.2", { type: "router", host: "gw2" })],
      }),
    );
    const g = at(groupNodes(ns, []));
    expect(gatewayOf(g)?.name).toBe("gw2");
    expect(names(groupTree(g) as TreeNode<MapNode>)).toEqual(["192.0.2.0/24", "gw2", "gw1"]);
  });
  it("leaves a node that hangs below a cycle under what it hangs from", () => {
    const ns = buildNodes(input({ hosts: [host("a", "192.0.2.1", { runs_on: "b" }), host("b", "192.0.2.2", { runs_on: "a" }), host("x", "192.0.2.3", { runs_on: "a" })] }));
    expect(names(groupTree(at(groupNodes(ns, []))) as TreeNode<MapNode>)).toEqual(["192.0.2.0/24", "a", "x", "b"]);
  });
  it("keeps a match and the nodes above it, and drops a subnet with none", () => {
    const g = groupNodes(nodes(), ranges);
    const keep = (n: MapNode) => matches(n, "vm1");
    expect(names(groupTree(at(g), keep) as TreeNode<MapNode>)).toEqual(["Office", "gw.test", "pve1", "vm1"]);
    expect(names(groupTree(at(g), keep) as TreeNode<MapNode>)).not.toContain("192.0.2.60");
    expect(groupTree(at(g, 1), keep)).toBeUndefined();
  });
});

describe("matches", () => {
  const n = { name: "web1", address: "192.0.2.10", typeKey: "host" } as MapNode;
  it("needs every word in the name, address or type", () => {
    expect(matches(n, "")).toBe(true);
    expect(matches(n, "web 192.0")).toBe(true);
    expect(matches(n, "web zzz")).toBe(false);
    expect(matches(n, "router", () => "router")).toBe(true);
  });
});

describe("nodeHref", () => {
  it("sends a host to its page and a device to the Found list at its address", () => {
    const ns = buildNodes(input({ hosts: [host("web 1", "192.0.2.10")], devices: [device(1, "192.0.2.50")] }));
    const [h, d] = [at(ns, 0), at(ns, 1)];
    expect(nodeHref(h)).toBe("/hosts/web%201");
    expect(nodeHref(d)).toBe("/discovery?q=192.0.2.50");
    expect(nodeHref(at(groupNodes([h], [])).root)).toBeNull();
  });
});

describe("at 300 nodes", () => {
  it("builds and orders them", () => {
    const hosts = Array.from({ length: 300 }, (_, i) => host("h" + i, `192.0.2.${(i % 250) + 1}`));
    const g = groupNodes(buildNodes(input({ hosts })), []);
    expect(g.reduce((s, x) => s + x.nodes.length, 0)).toBe(300);
    expect(groupTree(at(g))).toBeDefined();
  });
});

describe("network devices from a plugin (#239)", () => {
  const unifi = (name: string, address: string, id: string, deps: string[] = []) => host(name, address, { plugin: { plugin: "unifi", id }, depends_on: deps });
  const nodes = buildNodes(
    input({
      hosts: [
        unifi("ucg", "192.0.2.1", "gateway/00:00:5e:00:53:01"),
        unifi("sw", "192.0.2.2", "switch/00:00:5e:00:53:02", ["ucg"]),
        unifi("ap-room", "192.0.2.3", "ap/00:00:5e:00:53:03", ["sw"]),
        unifi("ap-office", "192.0.2.4", "ap/00:00:5e:00:53:04", ["ap-room", "check:7"]),
        host("nas", "192.0.2.9"),
      ],
    }),
  );
  it("takes the device's type from the plugin's object: router, switch, access point", () => {
    const by = new Map(nodes.map((n) => [n.name, n]));
    expect(by.get("ucg")).toMatchObject({ typeKey: "router", shape: "diamond" });
    expect(by.get("sw")).toMatchObject({ typeKey: "switch", shape: "diamond" });
    expect(by.get("ap-room")).toMatchObject({ typeKey: "access-point", shape: "diamond", dependsOn: ["sw"] });
    expect(by.get("ap-office")?.dependsOn).toEqual(["ap-room"]);
  });
  it("hangs each device from its uplink, and the rest from the router", () => {
    const g = at(groupNodes(nodes, []));
    const t = groupTree(g) as TreeNode<MapNode>;
    const path = (n: TreeNode<MapNode>, prefix: string[] = []): string[] => [[...prefix, n.row.name].join(">"), ...n.children.flatMap((c) => path(c, [...prefix, n.row.name]))];
    expect(path(t)).toEqual(
      expect.arrayContaining(["192.0.2.0/24>ucg>sw>ap-room>ap-office", "192.0.2.0/24>ucg>nas"]),
    );
  });
  it("a loop of uplinks falls back to the router", () => {
    const loop = buildNodes(input({ hosts: [unifi("ucg", "192.0.2.1", "gateway/x"), unifi("a", "192.0.2.5", "ap/a", ["b"]), unifi("b", "192.0.2.6", "ap/b", ["a"])] }));
    const t = groupTree(at(groupNodes(loop, []))) as TreeNode<MapNode>;
    expect(t.children.map((c) => c.row.name)).toEqual(["ucg"]);
    expect(at(t.children).children.map((c) => c.row.name).sort()).toEqual(["a", "b"]);
  });
});

describe("the whole network as one tree (#245)", () => {
  const u = (name: string, address: string, id: string, deps: string[] = []) => host(name, address, { plugin: { plugin: "unifi", id }, depends_on: deps });
  const nodes = buildNodes(
    input({
      hosts: [
        u("ucg", "192.168.1.1", "gateway/x"),
        u("sw", "192.168.1.2", "switch/y", ["ucg"]),
        host("pve1", "192.168.1.10", { proxmox: { id: "node/pve1" } }),
        host("ct1", "10.0.5.7", { proxmox: { id: "lxc/101" }, runs_on: "pve1", labels: { projeto: "shop" } }),
        host("app1", "app1", { coolify: { id: "application/abc" }, runs_on: "ct1" }),
        host("internet", "8.8.8.8"),
        host("lone", "lone"),
      ],
    }),
  );
  const t = topologyTree(nodes, "Network") as TreeNode<MapNode>;
  const paths = (n: TreeNode<MapNode>, prefix: string[] = []): string[] => [[...prefix, n.row.name].join(">"), ...n.children.flatMap((c) => paths(c, [...prefix, n.row.name]))];
  it("hangs guests from their hypervisor across subnets, and the rest behind the gateway", () => {
    expect(paths(t)).toEqual(expect.arrayContaining(["Network>ucg>sw", "Network>ucg>pve1>ct1>app1", "Network>ucg>lone", "Network>internet"]));
  });
  it("keeps what matches and the way to it", () => {
    const kept = topologyTree(nodes, "Network", (n) => inFacet(n, { kind: "label", key: "projeto", value: "shop" })) as TreeNode<MapNode>;
    expect(paths(kept)).toEqual(["Network", "Network>ucg", "Network>ucg>pve1", "Network>ucg>pve1>ct1"]);
  });
  it("knows a public address", () => {
    expect(["8.8.8.8", "1.1.1.1"].map(isPublic)).toEqual([true, true]);
    expect(["10.1.2.3", "172.20.0.1", "192.168.0.9", "127.0.0.1", "app1", "2001:db8::1"].map(isPublic)).toEqual([false, false, false, false, false, false]);
    expect(["192.0.2.10", "198.51.100.7", "203.0.113.200"].map(isPublic)).toEqual([false, false, false]);
  });
  it("puts each node in a kind", () => {
    const by = new Map(nodes.map((n) => [n.name, categoryOf(n)]));
    expect([by.get("ucg"), by.get("pve1"), by.get("ct1"), by.get("app1"), by.get("lone")]).toEqual(["network", "hypervisor", "container", "app", "host"]);
  });
  it("gives every value of a label key a colour, the chosen one first", () => {
    const c = labelColors(
      [
        { key: "projeto", value: "shop", count: 6, color: "teal" },
        { key: "projeto", value: "Coolify", count: 4, color: "" },
        { key: "papel", value: "rede", count: 2, color: "" },
      ],
      "projeto",
    );
    expect(c.get("shop")).toBe("var(--s6)");
    expect(c.get("Coolify")).toMatch(/^var\(--/);
    expect(c.get("Coolify")).not.toBe("var(--s6)");
    expect(c.has("rede")).toBe(false);
  });
  it("supports alerts-only neutral colour mode without tinting categories", () => {
    const hostNode = at(nodes, 0);
    expect(colorOf(hostNode, { by: "none" }, new Map())).toBeUndefined();
    expect(colorOf(hostNode, { by: "type" }, new Map())).toBe("var(--s1)");
  });
  it("collapses branches while preserving descendant counts and open alert rollups", () => {
    const withAlert = buildNodes(
      input({
        hosts: [
          host("pve1", "192.168.1.10", { proxmox: { id: "node/pve1" } }),
          host("vm1", "192.168.1.11", { runs_on: "pve1" }),
          host("vm2", "192.168.1.12", { runs_on: "pve1" }),
        ],
        rows: [row("pve1"), row("vm1", "down"), row("vm2")],
        incidents: [inc("vm1", "critical")],
      }),
    );
    const full = topologyTree(withAlert, "Network") as TreeNode<MapNode>;
    expect(collapsibleKeys(full)).toEqual(["host:pve1"]);
    const { tree: pruned, stats } = collapseTree(full, new Set(["host:pve1"]));
    const pve = at(pruned.children, 0);
    expect(pve.children).toHaveLength(0);
    expect(stats.get(pve.id)).toEqual({ descendants: 2, openAlerts: 1, worstAlert: "critical", collapsed: true });
    expect(at(withAlert.filter((n) => n.name === "vm1")).incident?.severity).toBe("critical");
  });
  it("focuses a subtree, builds a node's topology chain, and steps zoom smoothly from arbitrary Fit scales", () => {
    const focused = focusSubtree(t, "host:pve1");
    expect(focused.tree.row.name).toBe("pve1");
    expect(focused.crumbs.map((c) => c.name)).toEqual(["Network", "ucg", "pve1"]);
    const chain = nodeChain(t, "host:pve1");
    expect(chain.map((s) => `${s.role}:${s.node.name}`)).toEqual(["ancestor:ucg", "self:pve1", "child:ct1"]);
    expect(nextZoomStep(0.58, -1)).toBe(0.5);
    expect(nextZoomStep(0.58, 1)).toBe(0.65);
    // Past the first or last step the buttons go on to the bounds, never back.
    expect(nextZoomStep(2.3, 1)).toBe(MAX_ZOOM);
    expect(nextZoomStep(2, 1)).toBe(MAX_ZOOM);
    expect(nextZoomStep(0.3, -1)).toBe(MIN_ZOOM);
    expect(nextZoomStep(0.35, -1)).toBe(MIN_ZOOM);
    expect(computeFitScale(1000, 500, 524, 600, 24)).toBeCloseTo(0.5);
    // A reserved strip at the bottom shrinks the fit, so the drawing ends above it.
    expect(computeFitScale(500, 1000, 1000, 800, 32, 48)).toBeCloseTo(0.72);
    expect(computeFitScale(500, 1000, 1000, 800, 32)).toBeCloseTo(0.768);
  });
});

describe("minimapViewport", () => {
  it("omits the viewport rectangle when unmeasured or when the whole map fits in view", () => {
    expect(minimapViewport(1000, 500, 0, 500, 0, 0, 1)).toBeNull();
    expect(minimapViewport(0, 500, 800, 500, 0, 0, 1)).toBeNull();
    // Typical Fit placement: drawing fits inside the viewport with margins.
    const fit = computeFitScale(1000, 500, 800, 500, 32, HUD_RESERVE);
    const tx = (800 - 1000 * fit) / 2;
    const ty = Math.max(12, (500 - HUD_RESERVE - 500 * fit) / 2);
    expect(minimapViewport(1000, 500, 800, 500, tx, ty, fit)).toBeNull();
  });

  it("omits the viewport rectangle when panned completely outside the map bounds", () => {
    expect(minimapViewport(1000, 500, 400, 200, 500, 0, 1)).toBeNull(); // left of drawing
    expect(minimapViewport(1000, 500, 400, 200, -1100, 0, 1)).toBeNull(); // right of drawing
    expect(minimapViewport(1000, 500, 400, 200, 0, 300, 1)).toBeNull(); // above drawing
    expect(minimapViewport(1000, 500, 400, 200, 0, -600, 1)).toBeNull(); // below drawing
  });

  it("returns the exact viewport when zoomed inside and clips partial overlaps to the map bounds", () => {
    expect(minimapViewport(1000, 500, 400, 200, -200, -100, 1)).toEqual({ x: 200, y: 100, w: 400, h: 200 });
    // Partially overlapping top-left corner
    expect(minimapViewport(1000, 500, 400, 200, 100, 50, 1)).toEqual({ x: 0, y: 0, w: 300, h: 150 });
    // Partially overlapping bottom-right corner at 2x zoom
    expect(minimapViewport(1000, 500, 400, 200, -1800, -900, 2)).toEqual({ x: 900, y: 450, w: 100, h: 50 });
  });
});
