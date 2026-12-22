// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the network map (spec 068) computes from the API's answers, apart from the screen: the nodes
// (hosts and Found devices, one node per address), the subnet each is in, the shape of its type and
// the tree of each subnet. The drawing is tree-layout.ts and NetworkMap.tsx.

import { buildTree, type TreeNode } from "./tree-layout";
import type { IncidentSummary, OverviewRow } from "./overview-data";

export type Shape = "diamond" | "square" | "circle" | "triangle" | "hexagon";

// The types a device may carry (a field the discovery API adds); anything else reads as unknown.
export const deviceTypes = ["router", "switch", "access-point", "printer", "camera", "nas", "server", "workstation", "phone", "tv", "iot", "unknown"] as const;
export type DeviceType = (typeof deviceTypes)[number];

export function asDeviceType(raw: unknown): DeviceType {
  return typeof raw === "string" && (deviceTypes as readonly string[]).includes(raw) ? (raw as DeviceType) : "unknown";
}

// shapeOfType is the small vocabulary of the map (DESIGN.md: no icon for every label): what
// connects is a diamond, a machine a square, an end device a triangle, an unknown a hexagon. A
// circle is a guest or an application and is chosen by the host, not by a device type.
export function shapeOfType(t: DeviceType): Shape {
  switch (t) {
    case "router":
    case "switch":
    case "access-point":
      return "diamond";
    case "server":
    case "nas":
    case "workstation":
      return "square";
    case "printer":
    case "camera":
    case "phone":
    case "tv":
    case "iot":
      return "triangle";
    default:
      return "hexagon";
  }
}

// ---- Inputs, as the API sends them ----

export interface HostInfo {
  name: string;
  address: string;
  runs_on?: string;
  proxmox?: { id: string } | null;
  coolify?: { id: string } | null;
  plugin?: { plugin: string; id: string } | null;
  depends_on?: string[];
  labels?: Record<string, string> | null;
  disabled?: boolean;
}

export interface DeviceInfo {
  id: number;
  address: string;
  names: string[];
  state: string;
  host?: string;
  type?: string;
}

export interface RangeInfo {
  id: number;
  name: string;
  cidr: string;
}

// ---- Addresses and subnets ----

// parseV4 reads a dotted IPv4 address into its number; null for anything else (a name, IPv6).
export function parseV4(s: string): number | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s.trim());
  if (!m) return null;
  const [a, b, c, d] = m.slice(1).map(Number) as [number, number, number, number];
  if (a > 255 || b > 255 || c > 255 || d > 255) return null;
  return ((a << 24) | (b << 16) | (c << 8) | d) >>> 0;
}

export function formatV4(n: number): string {
  return [n >>> 24, (n >>> 16) & 255, (n >>> 8) & 255, n & 255].join(".");
}

interface Cidr {
  base: number;
  bits: number;
  text: string; // the normalized form, 192.0.2.0/24
}

export function parseCidr(s: string): Cidr | null {
  const [a, b, ...rest] = s.trim().split("/");
  if (rest.length > 0 || b === undefined || !/^\d{1,2}$/.test(b)) return null;
  const bits = Number(b);
  const ip = parseV4(a ?? "");
  if (ip === null || bits > 32) return null;
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  const base = (ip & mask) >>> 0;
  return { base, bits, text: `${formatV4(base)}/${bits}` };
}

export interface Subnet {
  key: string; // the CIDR, or "other"
  base: number; // for ordering; "other" is last
  name?: string; // the registered range's name, when the subnet is one
}

export const OTHER = "other";

// subnetOf is the most specific registered range that holds the address, else its /24; an address
// that is not IPv4 is in "other" (FR-002).
export function subnetOf(address: string, ranges: RangeInfo[]): Subnet {
  const ip = parseV4(address);
  if (ip === null) return { key: OTHER, base: Number.MAX_SAFE_INTEGER };
  let best: { c: Cidr; name: string } | null = null;
  for (const r of ranges) {
    const c = parseCidr(r.cidr);
    if (!c) continue;
    const mask = c.bits === 0 ? 0 : (0xffffffff << (32 - c.bits)) >>> 0;
    if (((ip & mask) >>> 0) === c.base && (!best || c.bits > best.c.bits)) best = { c, name: r.name };
  }
  if (best) return { key: best.c.text, base: best.c.base, name: best.name };
  const base = (ip & 0xffffff00) >>> 0;
  return { key: `${formatV4(base)}/24`, base };
}

// ---- Nodes ----

export interface NodeIncident {
  id: number;
  severity: "critical" | "high" | "medium" | "low";
  reason: string;
  openedAt: string;
}

export interface MapNode {
  key: string;
  kind: "host" | "device" | "subnet";
  name: string; // what is written: the host's name, a device's first name or its address
  address: string;
  hostName?: string; // a host (or a device already made into one): the page to open
  deviceId?: number;
  typeKey: string; // node, vm, container, application, guest, host, or a device type
  shape: Shape;
  monitored: boolean; // a host; false is a Found device nobody monitors yet
  state: string; // the host's state; "" for a device that is not a host
  restartKind?: string; // state "restarting": how the machine left (spec 116)
  alert?: "critical" | "high" | "medium" | "low"; // an open incident, or impacted: the only color
  incident?: NodeIncident; // the worst open incident on this host, when there is one
  runsOn?: string;
  dependsOn?: string[]; // the hosts it depends on (an uplink, a router): drawn under the first one
  labels: Record<string, string>;
  subnet: string;
}

const alertRank = { critical: 0, high: 1, medium: 2, low: 3 } as const;
export type Alert = keyof typeof alertRank;

export function worstAlert(a: Alert | undefined, b: Alert | undefined): Alert | undefined {
  if (!a) return b;
  if (!b) return a;
  return alertRank[a] <= alertRank[b] ? a : b;
}

// incidentOf finds the most severe open incident on row (ignoring maintenance).
export function incidentOf(row: OverviewRow | undefined, incidents: IncidentSummary[]): NodeIncident | undefined {
  if (!row) return undefined;
  let best: NodeIncident | undefined;
  for (const i of incidents) {
    const sev = i.severity as Alert;
    if (i.root !== row.key || i.maintenance || !(sev in alertRank)) continue;
    if (!best || alertRank[sev] < alertRank[best.severity]) {
      best = { id: i.id, severity: sev, reason: i.reason, openedAt: i.opened_at };
    }
  }
  return best;
}

// alertOf is the color a host may carry: its open incident's severity (one that is not in
// maintenance), else medium when it is impacted. Nothing else is colored.
export function alertOf(row: OverviewRow | undefined, incidents: IncidentSummary[]): Alert | undefined {
  if (!row) return undefined;
  const worst = incidentOf(row, incidents)?.severity;
  if (worst) return worst;
  if (row.state === "impacted") return "medium";
  return undefined; // a host that is down with no open incident is not colored: the incident is what asks for someone
}

// pluginDevice is the network device type a plugin's object id names (the UniFi plugin's ap/…,
// switch/…, gateway/…, spec 074); null for anything else.
export function pluginDevice(h: HostInfo): DeviceType | null {
  const id = h.plugin?.id ?? "";
  if (id.startsWith("ap/")) return "access-point";
  if (id.startsWith("switch/")) return "switch";
  if (id.startsWith("gateway/")) return "router";
  return null;
}

// hostClass says what a host is from what is known about it: the reader's id (Proxmox node/…,
// qemu/…, lxc/…; Coolify server/…, application/…), else a host that runs on another is a guest.
export function hostClass(h: HostInfo): { typeKey: string; guest: boolean } {
  const id = h.proxmox?.id ?? h.coolify?.id ?? "";
  if (id.startsWith("node/") || id.startsWith("server/")) return { typeKey: "node", guest: false };
  if (id.startsWith("qemu/")) return { typeKey: "vm", guest: true };
  if (id.startsWith("lxc/")) return { typeKey: "container", guest: true };
  if (id !== "") return { typeKey: "application", guest: true };
  if (h.runs_on) return { typeKey: "guest", guest: true };
  return { typeKey: "host", guest: false };
}

export interface MapInput {
  hosts: HostInfo[];
  rows: OverviewRow[]; // the overview's rows, for the states
  incidents: IncidentSummary[];
  devices: DeviceInfo[];
  ranges: RangeInfo[];
}

const trim = (s: string | undefined) => (s ?? "").trim();

// buildNodes makes one node per address: each host, and each device that no host stands for (the
// host it was made into, or one at its address). A merged node keeps the host's state and, for a
// machine of no known kind, the device's network or end-device type (A3).
export function buildNodes(input: MapInput): MapNode[] {
  const rowByKey = new Map(input.rows.map((r) => [r.key, r]));
  const hostByName = new Map(input.hosts.map((h) => [h.name, h]));
  const hostByAddress = new Map<string, HostInfo>();
  for (const h of input.hosts) if (trim(h.address) && !hostByAddress.has(trim(h.address))) hostByAddress.set(trim(h.address), h);
  const deviceOf = new Map<string, DeviceInfo>(); // host name -> the device that stands for it
  const lone: DeviceInfo[] = [];
  for (const d of input.devices) {
    if (d.state === "ignored") continue;
    const h = (d.host ? hostByName.get(d.host) : undefined) ?? hostByAddress.get(trim(d.address));
    if (h) {
      if (!deviceOf.has(h.name)) deviceOf.set(h.name, d);
    } else lone.push(d);
  }
  const out: MapNode[] = [];
  for (const h of input.hosts) {
    const d = deviceOf.get(h.name);
    const row = rowByKey.get("host:" + h.name);
    const cls = hostClass(h);
    const dt = d ? asDeviceType(d.type) : "unknown";
    const net = pluginDevice(h);
    const own = net !== null || (!cls.guest && cls.typeKey === "host" && shapeOfType(dt) !== "hexagon" && dt !== "server" && dt !== "nas" && dt !== "workstation");
    const ownType = net ?? dt;
    const address = trim(h.address) || trim(d?.address);
    out.push({
      key: "host:" + h.name,
      kind: "host",
      name: h.name,
      address,
      hostName: h.name,
      deviceId: d?.id,
      typeKey: own ? ownType : cls.typeKey,
      shape: net ? shapeOfType(net) : cls.guest ? "circle" : own ? shapeOfType(dt) : "square",
      monitored: true,
      state: row?.state ?? (h.disabled ? "disabled" : "unknown"),
      restartKind: row?.restart_kind,
      alert: alertOf(row, input.incidents),
      incident: incidentOf(row, input.incidents),
      runsOn: h.runs_on || undefined,
      dependsOn: (h.depends_on ?? []).filter((x) => !x.includes(":")),
      labels: h.labels ?? {},
      subnet: subnetOf(address, input.ranges).key,
    });
  }
  for (const d of lone) {
    const t = asDeviceType(d.type);
    out.push({
      key: "device:" + d.id,
      kind: "device",
      name: d.names[0] ?? d.address,
      address: trim(d.address),
      deviceId: d.id,
      typeKey: t,
      shape: shapeOfType(t),
      monitored: false,
      state: "",
      labels: {},
      subnet: subnetOf(d.address, input.ranges).key,
    });
  }
  return out;
}

// ---- Subnets and their trees ----

export interface Group {
  subnet: Subnet;
  root: MapNode; // the synthetic node a subnet's tree hangs from
  nodes: MapNode[];
  alerts: number; // nodes with an open incident
}

// addressOrder orders by IPv4 number, then by text (names, IPv6).
const addressOrder = (a: MapNode, b: MapNode) => (parseV4(a.address) ?? Infinity) - (parseV4(b.address) ?? Infinity) || a.address.localeCompare(b.address) || a.name.localeCompare(b.name);

// siblingOrder puts what is open first, then by address.
export function siblingOrder(a: MapNode, b: MapNode): number {
  const r = (n: MapNode) => (n.alert ? alertRank[n.alert] : 9);
  return r(a) - r(b) || addressOrder(a, b);
}

// groupNodes makes one group per subnet, in address order, "other" last.
export function groupNodes(input: MapNode[], ranges: RangeInfo[]): Group[] {
  const nodes = inheritSubnet(input);
  const by = new Map<string, MapNode[]>();
  for (const n of nodes) by.set(n.subnet, [...(by.get(n.subnet) ?? []), n]);
  const known = new Map<string, Subnet>();
  for (const n of input) {
    if (!known.has(n.subnet)) known.set(n.subnet, n.subnet === OTHER ? { key: OTHER, base: Number.MAX_SAFE_INTEGER } : subnetOf(n.address, ranges));
  }
  return [...by.entries()]
    .map(([key, list]) => {
      const subnet = known.get(key) as Subnet;
      const root: MapNode = {
        key: "subnet:" + key,
        kind: "subnet",
        name: subnet.name ?? key,
        address: key,
        typeKey: "subnet",
        shape: "square",
        monitored: false,
        state: "",
        labels: {},
        subnet: key,
      };
      return { subnet, root, nodes: [...list].sort(siblingOrder), alerts: list.filter((n) => n.alert).length };
    })
    .sort((a, b) => a.subnet.base - b.subnet.base || a.subnet.key.localeCompare(b.subnet.key));
}

// inheritSubnet puts a node with no IPv4 address (a Coolify application, a container known by name)
// in the subnet of the host it runs on, following runs_on upwards, so it is drawn under that host
// instead of in "other". A cycle or a chain that never reaches an address leaves it in "other".
export function inheritSubnet(nodes: MapNode[]): MapNode[] {
  const byHost = new Map<string, MapNode>();
  for (const n of nodes) if (n.hostName) byHost.set(n.hostName, n);
  return nodes.map((n) => {
    if (n.subnet !== OTHER || !n.runsOn) return n;
    const seen = new Set<string>([n.key]);
    let cur = byHost.get(n.runsOn);
    while (cur && cur.subnet === OTHER && cur.runsOn && !seen.has(cur.key)) {
      seen.add(cur.key);
      cur = byHost.get(cur.runsOn);
    }
    return cur && cur.subnet !== OTHER && !seen.has(cur.key) ? { ...n, subnet: cur.subnet } : n;
  });
}

// gatewayOf is the router with the lowest address in the group that hangs from nothing in it, when
// there is one (A4): a router that depends on another one of the group is under that one, so it is
// not what the rest hangs from.
export function gatewayOf(g: Group): MapNode | undefined {
  const here = new Set(g.nodes.map((n) => n.hostName).filter(Boolean));
  const hangs = (n: MapNode) => (n.runsOn !== undefined && here.has(n.runsOn)) || (n.dependsOn ?? []).some((d) => here.has(d));
  return g.nodes.filter((n) => n.typeKey === "router" && !hangs(n)).sort(addressOrder)[0];
}

// matches says a node holds every word of the search in its name, address or type.
export function matches(n: MapNode, query: string, typeLabel: (n: MapNode) => string = (x) => x.typeKey): boolean {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = [n.name, n.address, typeLabel(n)].join(" ").toLowerCase();
  return words.every((w) => hay.includes(w));
}

// groupTree is the tree of one subnet: the subnet at the root, its gateway under it and the rest
// under the gateway; a guest under the machine it runs on, and a host under the first host it
// depends on (an access point under its switch, the switch under the router: the uplinks a plugin
// reads), when that is in the same subnet. keep is the search: a match shows the nodes above it.
// undefined when nothing is kept.
export function groupTree(g: Group, keep: (n: MapNode) => boolean = () => true): TreeNode<MapNode> | undefined {
  return treeOf(g.root, g.nodes, gatewayOf(g), keep, false);
}

// treeOf hangs the nodes from root: a node under the machine it runs on or its first dependency
// when that is among them, the gateway under root, a node with a public address under root too
// when publicToRoot (it is not behind the gateway), and the rest under the gateway.
function treeOf(root: MapNode, nodes: MapNode[], gateway: MapNode | undefined, keep: (n: MapNode) => boolean, publicToRoot: boolean): TreeNode<MapNode> | undefined {
  const g = { root, nodes };
  const hostKey = new Map<string, string>();
  for (const n of g.nodes) if (n.hostName) hostKey.set(n.hostName, n.key);
  const byKey = new Map(g.nodes.map((n) => [n.key, n]));
  // above is the node a node hangs from inside the subnet: the machine it runs on, else the first
  // host it depends on.
  const above = (n: MapNode): MapNode | undefined => {
    const on = n.runsOn ? byKey.get(hostKey.get(n.runsOn) ?? "") : undefined;
    if (on && on !== n) return on;
    for (const d of n.dependsOn ?? []) {
      const p = byKey.get(hostKey.get(d) ?? "");
      if (p && p !== n) return p;
    }
    return undefined;
  };
  // loops says following those links from the node comes back to it: a cycle no root reaches, so
  // the link is left out and the node goes under the gateway or the subnet instead. A node that only
  // hangs below a cycle keeps its place under what it hangs from.
  const loops = (n: MapNode): boolean => {
    let cur = n;
    for (let i = 0; i <= g.nodes.length; i++) {
      const next = above(cur);
      if (!next) return false;
      if (next === n) return true;
      cur = next;
    }
    return false;
  };
  const parentsOf = (n: MapNode): string[] => {
    if (n.kind === "subnet") return [];
    const up = above(n);
    if (n === gateway && !up) return [g.root.key];
    if (up && !loops(n)) return [up.key];
    if (n === gateway) return [g.root.key];
    if (publicToRoot && isPublic(n.address)) return [g.root.key];
    return [gateway ? gateway.key : g.root.key];
  };
  const forest = buildTree([g.root, ...g.nodes], parentsOf, (n) => n.kind !== "subnet" && keep(n));
  if (forest.length === 0) return undefined;
  return forest[0];
}

// ---- The whole network as one tree (#245) ----

// isPublic says an IPv4 address is on the internet: not private, loopback, link-local, shared or a
// documentation range. A name or IPv6 is not.
export function isPublic(address: string): boolean {
  const ip = parseV4(address);
  if (ip === null) return false;
  const inside = (cidr: string) => {
    const c = parseCidr(cidr) as { base: number; bits: number };
    const mask = c.bits === 0 ? 0 : (0xffffffff << (32 - c.bits)) >>> 0;
    return ((ip & mask) >>> 0) === c.base;
  };
  return !["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16", "100.64.0.0/10", "0.0.0.0/8", "192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"].some(inside);
}

// topologyTree is the whole network under one root: the gateway (the router with the lowest
// address that hangs from nothing) under it, every node under what it runs on or depends on, the
// rest behind the gateway, and what has a public address straight under the root.
export function topologyTree(nodes: MapNode[], rootName: string, keep: (n: MapNode) => boolean = () => true): TreeNode<MapNode> | undefined {
  const root: MapNode = { key: "root", kind: "subnet", name: rootName, address: "", typeKey: "subnet", shape: "square", monitored: false, state: "", labels: {}, subnet: "" };
  const all = inheritSubnet(nodes);
  const routers = all.filter((n) => n.typeKey === "router" && !(n.dependsOn ?? []).length && !n.runsOn).sort(addressOrder);
  return treeOf(root, all, routers[0], keep, true);
}

// ---- Categories and colour (#245) ----

// The kind of a node in a few words, each with its colour: what the map is coloured by unless a
// label is chosen.
export const categories = ["network", "hypervisor", "vm", "container", "app", "host", "device", "unknown"] as const;
export type Category = (typeof categories)[number];

export function categoryOf(n: MapNode): Category {
  switch (n.typeKey) {
    case "router":
    case "switch":
    case "access-point":
      return "network";
    case "node":
      return "hypervisor";
    case "vm":
      return "vm";
    case "container":
      return "container";
    case "application":
    case "guest":
      return "app";
    case "host":
    case "server":
    case "nas":
    case "workstation":
      return "host";
    case "printer":
    case "camera":
    case "phone":
    case "tv":
    case "iot":
      return "device";
    default:
      return "unknown";
  }
}

// The categories' colours: the chart and label palettes, never the severities (amber, red) nor
// green, which would read as "fine" (DESIGN.md §2).
export const categoryColor: Record<Category, string> = {
  network: "var(--s1)",
  hypervisor: "var(--s4)",
  vm: "var(--s6)",
  container: "var(--l-cyan)",
  app: "var(--s2)",
  host: "var(--l-slate)",
  device: "var(--l-brown)",
  unknown: "var(--l-mauve)",
};

// The label palette's names as colours, as the label tags draw them (LabelChip.module.css).
const paletteVar: Record<string, string> = {
  blue: "var(--s1)",
  magenta: "var(--s2)",
  violet: "var(--s4)",
  teal: "var(--s6)",
  cyan: "var(--l-cyan)",
  indigo: "var(--l-indigo)",
  plum: "var(--l-plum)",
  mauve: "var(--l-mauve)",
  brown: "var(--l-brown)",
  slate: "var(--l-slate)",
};
const fallbackOrder = ["blue", "teal", "magenta", "violet", "cyan", "indigo", "plum", "brown", "mauve", "slate"];

export interface LabelInfo {
  key: string;
  value: string;
  count: number;
  color?: string; // a palette name, #rrggbb, or "" for none
}

// labelColors gives each value of a key its colour: the one an administrator chose, else one of
// the palette in turn, so every value of the key is told apart on the map.
export function labelColors(labels: LabelInfo[], key: string): Map<string, string> {
  const out = new Map<string, string>();
  const values = labels.filter((l) => l.key === key).sort((a, b) => b.count - a.count || a.value.localeCompare(b.value));
  const used = new Set(values.map((l) => l.color).filter(Boolean));
  const free = fallbackOrder.filter((c) => !used.has(c));
  let i = 0;
  for (const l of values) {
    const c = l.color ? (paletteVar[l.color] ?? (/^#[0-9a-fA-F]{6}$/.test(l.color) ? l.color : "")) : "";
    out.set(l.value, c || paletteVar[free[i++ % Math.max(free.length, 1)] ?? "slate"] || "var(--l-slate)");
  }
  return out;
}

// What the map is coloured by: alerts only ("none"), the kind ("type"), or the values of one label key.
export type ColorBy = { by: "none" } | { by: "type" } | { by: "label"; key: string };

// colorOf is a node's colour under a choice, undefined for the root, under "none", and for a node without the label.
export function colorOf(n: MapNode, by: ColorBy, colors: Map<string, string>): string | undefined {
  if (n.kind === "subnet" || by.by === "none") return undefined;
  if (by.by === "type") return categoryColor[categoryOf(n)];
  const v = n.labels[by.key];
  return v === undefined ? undefined : colors.get(v);
}

// A facet is what the legend can keep: one kind, one value of the key, or the nodes without it.
export type Facet = { kind: "type"; value: Category } | { kind: "label"; key: string; value: string } | { kind: "nolabel"; key: string };

export function inFacet(n: MapNode, f: Facet | null): boolean {
  if (!f) return true;
  if (f.kind === "type") return categoryOf(n) === f.value;
  if (f.kind === "label") return n.labels[f.key] === f.value;
  return n.labels[f.key] === undefined;
}

// nodeHref is where a node leads: a host to its page, a device to the Found list at its address.
export function nodeHref(n: MapNode): string | null {
  if (n.kind === "host" && n.hostName) return "/hosts/" + encodeURIComponent(n.hostName);
  if (n.kind === "device") return "/discovery?q=" + encodeURIComponent(n.address);
  return null;
}

// ---- Collapsing and focusing branches ----

export interface BranchInfo {
  descendants: number; // total nodes below this node in the full tree
  openAlerts: number; // open alerts among descendants
  worstAlert?: Alert; // worst alert among descendants (surfaced when collapsed)
  collapsed: boolean;
}

// collapseTree prunes children of nodes whose row.key is in collapsed (except the root itself) and
// computes descendant counts and alert rollups for every node in the tree.
export function collapseTree(root: TreeNode<MapNode>, collapsed: ReadonlySet<string>): { tree: TreeNode<MapNode>; stats: Map<string, BranchInfo> } {
  const stats = new Map<string, BranchInfo>();
  const measure = (n: TreeNode<MapNode>, isRoot: boolean): { node: TreeNode<MapNode>; desc: number; open: number; worst?: Alert } => {
    let desc = 0;
    let open = 0;
    let worst: Alert | undefined;
    const builtKids: TreeNode<MapNode>[] = [];
    for (const c of n.children) {
      const m = measure(c, false);
      desc += 1 + m.desc;
      open += (c.row.alert ? 1 : 0) + m.open;
      worst = worstAlert(worst, worstAlert(c.row.alert, m.worst));
      builtKids.push(m.node);
    }
    const isCollapsed = !isRoot && n.children.length > 0 && collapsed.has(n.row.key);
    stats.set(n.id, { descendants: desc, openAlerts: open, worstAlert: worst, collapsed: isCollapsed });
    return {
      node: isCollapsed ? { ...n, children: [] } : { ...n, children: builtKids },
      desc,
      open,
      worst,
    };
  };
  return { tree: measure(root, true).node, stats };
}

// collapsibleKeys lists every non-root key in the tree that holds children.
export function collapsibleKeys(root: TreeNode<MapNode>): string[] {
  const out = new Set<string>();
  const walk = (n: TreeNode<MapNode>, isRoot: boolean) => {
    if (!isRoot && n.children.length > 0) out.add(n.row.key);
    for (const c of n.children) walk(c, false);
  };
  walk(root, true);
  return [...out];
}

// focusSubtree narrows a tree to the branch rooted at focusKey, returning the ancestor trail.
export function focusSubtree(root: TreeNode<MapNode>, focusKey: string | null): { tree: TreeNode<MapNode>; crumbs: MapNode[] } {
  if (!focusKey || root.row.key === focusKey) return { tree: root, crumbs: [] };
  const find = (n: TreeNode<MapNode>, trail: MapNode[]): { tree: TreeNode<MapNode>; crumbs: MapNode[] } | null => {
    for (const c of n.children) {
      const next = [...trail, c.row];
      if (c.row.key === focusKey && c.children.length > 0) return { tree: c, crumbs: next };
      const sub = find(c, next);
      if (sub) return sub;
    }
    return null;
  };
  return find(root, [root.row]) ?? { tree: root, crumbs: [] };
}

export interface ChainStep {
  depth: number;
  role: "ancestor" | "self" | "child";
  node: MapNode;
  moreChildren?: number; // extra healthy children omitted after the first few
}

// nodeChain builds the topology & impact chain for targetKey: its ancestors from below the synthetic
// root down to targetKey, followed by its problem children and up to 3 other direct children.
export function nodeChain(root: TreeNode<MapNode>, targetKey: string): ChainStep[] {
  const find = (n: TreeNode<MapNode>, ancestors: MapNode[]): { target: TreeNode<MapNode>; ancestors: MapNode[] } | null => {
    if (n.row.key === targetKey) return { target: n, ancestors };
    const nextAnc = n.row.kind === "subnet" ? ancestors : [...ancestors, n.row];
    for (const c of n.children) {
      const hit = find(c, nextAnc);
      if (hit) return hit;
    }
    return null;
  };
  const found = find(root, []);
  if (!found) return [];
  const steps: ChainStep[] = [];
  found.ancestors.forEach((a, i) => steps.push({ depth: i, role: "ancestor", node: a }));
  const selfDepth = found.ancestors.length;
  steps.push({ depth: selfDepth, role: "self", node: found.target.row });
  const kids = [...found.target.children.map((c) => c.row)].sort(siblingOrder);
  const problemKids = kids.filter((k) => k.alert || k.state === "down" || k.state === "impacted");
  const calmKids = kids.filter((k) => !k.alert && k.state !== "down" && k.state !== "impacted");
  const shownCalm = calmKids.slice(0, Math.max(0, 4 - problemKids.length));
  for (const k of [...problemKids, ...shownCalm]) {
    steps.push({ depth: selfDepth + 1, role: "child", node: k });
  }
  const omitted = calmKids.length - shownCalm.length;
  if (omitted > 0 && steps.length > 0) {
    const last = steps[steps.length - 1] as ChainStep;
    last.moreChildren = omitted;
  }
  return steps;
}

// ---- The view chosen on this browser ----

// The tree grows to the right, its rows going down the page ("vertical", the first one), or down
// the page from a root at the top, its levels spread sideways ("horizontal"); or on rings.
export type MapView = "tree" | "tree-down" | "radial";

// The map is one tree of the whole network, or one per subnet.
export type MapGroup = "topology" | "subnet";

const VIEW_KEY = "epiak.networkmap.view";

export function readMapView(): MapView {
  try {
    const v = localStorage.getItem(VIEW_KEY);
    return v === "radial" || v === "tree-down" ? v : "tree";
  } catch {
    return "tree";
  }
}

export function writeMapView(v: MapView): void {
  try {
    if (v === "tree") localStorage.removeItem(VIEW_KEY);
    else localStorage.setItem(VIEW_KEY, v);
  } catch {
    // storage refused (private window): the choice lasts until the page closes
  }
}

// onPath says the node id is the hovered one or above it: an id is the path of keys from the root,
// so the nodes on the way to the hovered one are its prefixes (and an edge is on the way when its
// end is).
export function onPath(id: string, hovered: string | null): boolean {
  return hovered !== null && (hovered === id || hovered.startsWith(id + "\n"));
}

// the zoom steps of the buttons and smooth wheel bounds
export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 2.5;
export const zoomSteps = [0.35, 0.5, 0.65, 0.8, 1, 1.25, 1.5, 2] as const;

export function clampZoom(scale: number): number {
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, Math.round(scale * 1000) / 1000));
}

// nextZoomStep steps cleanly up or down from any arbitrary scale (such as a Fit scale of 0.58).
export function nextZoomStep(current: number, dir: 1 | -1): number {
  if (dir > 0) {
    for (const s of zoomSteps) if (s > current + 0.02) return s;
    return MAX_ZOOM;
  }
  for (let i = zoomSteps.length - 1; i >= 0; i--) {
    const s = zoomSteps[i] as number;
    if (s < current - 0.02) return s;
  }
  return MIN_ZOOM;
}

// HUD_RESERVE is the strip at the bottom of the canvas that the zoom controls and the hint cover
// (10px of margin, the controls, 10px of air): Fit leaves it free so no device ends up under them.
export const HUD_RESERVE = 48;

// computeFitScale fits a drawing of (geoW, geoH) inside (viewW, viewH) with padding, never enlarging
// past 1. `reserve` is height at the bottom that something else covers.
export function computeFitScale(geoW: number, geoH: number, viewW: number, viewH: number, pad = 24, reserve = 0): number {
  if (viewW <= 0 || geoW <= 0) return 1;
  const sx = Math.max(MIN_ZOOM, (viewW - pad) / geoW);
  const sy = viewH > 0 && geoH > 0 ? Math.max(MIN_ZOOM, (viewH - pad - reserve) / geoH) : sx;
  return Math.min(1, sx, sy);
}

export interface ViewportRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

// minimapViewport computes the visible viewport rectangle in drawing coordinates, clipped to
// [0, geoW] x [0, geoH]. Returns null when unmeasured, when the whole drawing fits in view
// (within 1 px tolerance), or when panned completely outside the drawing bounds.
export function minimapViewport(
  geoW: number,
  geoH: number,
  viewW: number,
  viewH: number,
  tx: number,
  ty: number,
  scale: number,
): ViewportRect | null {
  if (geoW <= 0 || geoH <= 0 || viewW <= 0 || viewH <= 0 || scale <= 0) return null;
  const vpX = -tx / scale;
  const vpY = -ty / scale;
  const vpW = viewW / scale;
  const vpH = viewH / scale;
  if (vpX <= 1 && vpY <= 1 && vpX + vpW >= geoW - 1 && vpY + vpH >= geoH - 1) return null;
  const x = Math.max(0, vpX);
  const y = Math.max(0, vpY);
  const w = Math.min(geoW, vpX + vpW) - x;
  const h = Math.min(geoH, vpY + vpH) - y;
  if (w <= 0 || h <= 0) return null;
  return { x, y, w, h };
}
