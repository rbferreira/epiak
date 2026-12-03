// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What the discovery screens (spec 065) compute from the API's answers, apart from the screens.

export interface Suggestion {
  checks: { name: string; type: string; port: number }[];
  packages: string[];
}

export type DeviceState = "" | "known" | "ignored";

// The types of a device (spec 066), shared with the network map. They are hints unless edited.
export const deviceTypes = ["router", "switch", "access-point", "printer", "camera", "nas", "server", "workstation", "phone", "tv", "iot", "unknown"] as const;
export type DeviceType = (typeof deviceTypes)[number];

export interface Device {
  id: number;
  address: string;
  range_id: number | null;
  range?: string;
  names: string[];
  mac?: string;
  ports: number[];
  pingable: boolean;
  first_seen: string;
  last_seen: string;
  state: DeviceState;
  host?: string;
  suggested: Suggestion;
  // Spec 066: what the screen shows (a person's edit, else the registry and the guesses).
  name?: string;
  vendor?: string;
  vendor_source?: "" | "edited" | "ieee";
  type?: DeviceType;
  os?: "" | "windows" | "linux" | "macos" | "embedded";
  edited?: ("vendor" | "name" | "type")[];
  new?: boolean;
  new_at?: string;
  rule?: string;
  ipv6?: string[];
  // Spec 070: the host whose agent scanned it last; empty when the server did.
  scanned_by?: string;
  // Spec 077: services worth a look, the addresses it had before, other addresses with its MAC now.
  exposed?: string[];
  previous?: { address: string; last_seen: string }[];
  same_mac?: string[];
}

export interface DiscoveryRange {
  id: number;
  name: string;
  cidr: string;
  schedule_enabled: boolean;
  interval_s: number;
  version: number;
  addresses: number;
  last_scan_at: string | null;
  last_scan_found: number | null;
  last_scan_s: number | null;
  last_scan_error?: string;
  // Spec 070: who scans the range, and the last scan that was skipped because its agent was away.
  scan_from?: "server" | "agent";
  agent?: string;
  last_skip_at?: string | null;
  last_skip_reason?: string;
  // Spec 106: how many of its addresses are never scanned now, and how many the last scan left out.
  excluded?: number;
  last_scan_skipped?: number;
}

// An address, a range of addresses or a network that discovery never scans (spec 106).
export type ExclusionKind = "address" | "range" | "network";

export interface DiscoveryExclusion {
  id: number;
  entry: string;
  kind: ExclusionKind;
  note: string;
  addresses: number;
  covers: string[]; // the registered ranges it covers whole: they will find nothing
  created_by: string;
  created_at: string;
  version: number;
}

const ipv4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

const number = (a: string): number | null => {
  if (!ipv4.test(a)) return null;
  return a.split(".").reduce((n, o) => n * 256 + Number(o), 0);
};

// describeEntry says what the text typed in the list of addresses never scanned reads as, so the form
// can show it before saving: an address, a range of addresses or a network, and how many addresses it
// covers. It is null when the text is not one of the three (the server says what to write, and is the
// one that decides). It does not try to be the parser: that is the server's.
export function describeEntry(text: string): { kind: ExclusionKind; addresses: number } | null {
  const s = text.trim();
  if (s.includes("/")) {
    const [a, bits, extra] = s.split("/").map((x) => x.trim());
    const n = number(a ?? "");
    if (extra !== undefined || n === null || !/^\d{1,2}$/.test(bits ?? "") || Number(bits) > 32) return null;
    return { kind: "network", addresses: 2 ** (32 - Number(bits)) };
  }
  if (s.includes("-")) {
    const [from, to, extra] = s.split("-").map((x) => x.trim());
    const a = number(from ?? "");
    const b = number(to ?? "");
    if (extra !== undefined || a === null || b === null || b < a) return null;
    return { kind: "range", addresses: b - a + 1 };
  }
  return number(s) === null ? null : { kind: "address", addresses: 1 };
}

export interface DiscoverySettings {
  pace: "quiet" | "normal" | "fast";
  port_list: "short" | "long";
  extra_ports: number[];
  version: number;
  port_count: number;
  rate: number;
  wait_s: number;
  // Spec 066, both off by default.
  oui_enabled: boolean;
  passive_enabled: boolean;
  passive_supported: boolean;
  oui: { url: string; updated_at: string | null; entries: number; error?: string; error_at: string | null };
}

// A rule (spec 066): a match on range, open ports and vendor, and the host to make.
export interface DiscoveryRule {
  id: number;
  name: string;
  range_id: number | null;
  range?: string;
  ports: number[];
  vendor: string;
  package: string;
  labels: Record<string, string>;
  enabled: boolean;
  version: number;
  hosts: number;
}

// parseLabels reads "role=server" lines into labels; bad says a line is not key=value.
export function parseLabels(text: string): { labels: Record<string, string>; bad: boolean } {
  const labels: Record<string, string> = {};
  let bad = false;
  for (const line of text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean)) {
    const at = line.indexOf("=");
    const key = at > 0 ? line.slice(0, at).trim() : "";
    const value = at > 0 ? line.slice(at + 1).trim() : "";
    if (!/^[a-zA-Z_][a-zA-Z0-9_]*$/.test(key) || key.startsWith("__") || value === "") bad = true;
    else labels[key] = value;
  }
  return { labels, bad };
}

export const labelsText = (labels: Record<string, string>): string =>
  Object.entries(labels)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");

// isNew says a device is highlighted: never seen before, and nobody has opened or marked it.
export const isNew = (d: Device): boolean => d.new === true;

export interface RunningScan {
  range_id: number;
  name: string;
  total: number;
  done: number;
  started_at: string;
  agent?: string;
}

export interface DiscoveryStatus {
  running: RunningScan | null;
  queue: { range_id: number; name: string; agent?: string }[];
  // Spec 070: the scans running on agents, one at most for each.
  agents?: RunningScan[];
}

// An agent that could scan a range: its host has an address inside it. One too old to know the job is
// listed, not eligible, with the reason.
export interface DiscoveryAgent {
  host: string;
  address: string;
  eligible: boolean;
  reason?: string;
}

// scanFromChoice is the value of the "Scan from" field: the server, or "agent:<host>".
export const scanFromChoice = (r: Pick<DiscoveryRange, "scan_from" | "agent"> | null): string =>
  r?.scan_from === "agent" ? `agent:${r.agent ?? ""}` : "server";

// scanFromBody turns the choice into what the API takes.
export function scanFromBody(choice: string): { scan_from: "server" | "agent"; agent?: string } {
  return choice.startsWith("agent:") ? { scan_from: "agent", agent: choice.slice("agent:".length) } : { scan_from: "server" };
}

// runningOn is the scan of a range that is running now, on the server or on an agent.
export function runningOn(status: DiscoveryStatus | undefined, rangeId: number): RunningScan | undefined {
  if (status?.running?.range_id === rangeId) return status.running;
  return status?.agents?.find((r) => r.range_id === rangeId);
}

// isBusy says a range is being scanned or waiting for its turn.
export const isBusy = (status: DiscoveryStatus | undefined, rangeId: number): boolean =>
  runningOn(status, rangeId) !== undefined || (status?.queue.some((q) => q.range_id === rangeId) ?? false);

// scanErrorCode reads a coded scan error ("@scan_outside_segment" or "@scan_failed|reason"): its code
// and parameter, or null for plain text.
export function scanErrorCode(error: string): { code: string; param: string } | null {
  if (!error.startsWith("@")) return null;
  const [code, ...rest] = error.slice(1).split("|");
  return { code: code ?? "", param: rest.join("|") };
}

export interface Adopted {
  id: number;
  host?: string;
  error?: string;
}

// parsePorts reads "22, 8080 2222" into ports; bad says something in the text is not a port.
export function parsePorts(text: string): { ports: number[]; bad: boolean } {
  const ports: number[] = [];
  let bad = false;
  for (const part of text.split(/[\s,]+/).filter(Boolean)) {
    const n = Number(part);
    if (!Number.isInteger(n) || n < 1 || n > 65535) bad = true;
    else if (!ports.includes(n)) ports.push(n);
  }
  return { ports: ports.sort((a, b) => a - b), bad };
}

export const portsText = (ports: number[]): string => ports.join(", ");

// The state a device is shown in: made into a host (or monitored by one), ignored, known, or new.
export type Shown = "host" | "ignored" | "known" | "new";
export function shownState(d: Device): Shown {
  if (d.host) return "host";
  if (d.state === "ignored") return "ignored";
  if (d.state === "known") return "known";
  return "new";
}

// matching keeps the devices whose address, name, MAC, vendor, type, range or open ports contain every word.
export function matching(devices: Device[], query: string): Device[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return devices;
  return devices.filter((d) => {
    const hay = [d.address, ...(d.previous ?? []).map((p) => p.address), d.name ?? "", ...d.names, d.mac ?? "", d.vendor ?? "", d.type ?? "", d.range ?? "", d.host ?? "", ...d.ports.map(String)].join(" ").toLowerCase();
    return words.every((w) => hay.includes(w));
  });
}

// percent is how much of a running scan is done, 0 to 100.
export function percent(run: { total: number; done: number } | null | undefined): number {
  if (!run || run.total <= 0) return 0;
  return Math.min(100, Math.round((run.done * 100) / run.total));
}

// adoptSummary splits the answer of "add as host" into what was made and what was not.
export function adoptSummary(results: Adopted[]): { made: { id: number; host: string }[]; failed: { id: number; error: string }[] } {
  const made: { id: number; host: string }[] = [];
  const failed: { id: number; error: string }[] = [];
  for (const r of results) {
    if (r.host) made.push({ id: r.id, host: r.host });
    else failed.push({ id: r.id, error: r.error ?? "" });
  }
  return { made, failed };
}

// canAdd says a device can become a host: nothing monitors it yet.
export const canAdd = (d: Device): boolean => !d.host;

// ---- Spec 077: the list's views, groups and short forms ----

// The views of the list, in the order of their counters. "review" is the default: the devices
// nobody decided about (not a host, not known, not ignored).
export const views = ["review", "exposed", "monitored", "known", "ignored", "all"] as const;
export type View = (typeof views)[number];

export const asView = (s: string | null): View => (views as readonly string[]).includes(s ?? "") ? (s as View) : "review";

// isExposed says a device shows its exposed services: it has some, and nobody chose to ignore it.
export const isExposed = (d: Device): boolean => (d.exposed?.length ?? 0) > 0 && d.state !== "ignored";

export function inView(d: Device, v: View): boolean {
  switch (v) {
    case "review":
      return !d.host && d.state === "";
    case "exposed":
      return isExposed(d);
    case "monitored":
      return !!d.host;
    case "known":
      return !d.host && d.state === "known";
    case "ignored":
      return !d.host && d.state === "ignored";
    case "all":
      return true;
  }
}

export function viewCounts(devices: Device[]): Record<View, number> {
  const out = Object.fromEntries(views.map((v) => [v, 0])) as Record<View, number>;
  for (const d of devices) for (const v of views) if (inView(d, v)) out[v]++;
  return out;
}

// The order of the kinds in the list: the network first, then machines, then what people carry and
// plug in, and what nobody could tell last.
export const kindOrder: DeviceType[] = ["router", "switch", "access-point", "server", "nas", "workstation", "phone", "tv", "printer", "camera", "iot", "unknown"];

export const asDeviceKind = (t: string | undefined): DeviceType => (deviceTypes as readonly string[]).includes(t ?? "") ? (t as DeviceType) : "unknown";

// compareAddress orders dotted addresses by their numbers.
export function compareAddress(a: string, b: string): number {
  const pa = a.split(".").map(Number);
  const pb = b.split(".").map(Number);
  if (pa.some(Number.isNaN) || pb.some(Number.isNaN)) return a.localeCompare(b);
  for (let i = 0; i < Math.min(pa.length, pb.length); i++) if (pa[i] !== pb[i]) return (pa[i] ?? 0) - (pb[i] ?? 0);
  return a.localeCompare(b);
}

// grouped splits devices by kind, in kindOrder; inside a group exposed come first, then new, then by
// address.
export function grouped(devices: Device[]): { kind: DeviceType; devices: Device[] }[] {
  const by = new Map<DeviceType, Device[]>();
  for (const d of devices) {
    const k = asDeviceKind(d.type);
    by.set(k, [...(by.get(k) ?? []), d]);
  }
  const rank = (d: Device) => (isExposed(d) ? 0 : isNew(d) ? 1 : 2);
  return kindOrder
    .filter((k) => by.has(k))
    .map((k) => ({ kind: k, devices: [...(by.get(k) ?? [])].sort((a, b) => rank(a) - rank(b) || compareAddress(a.address, b.address)) }));
}

// shortVendor drops what a company's legal name carries ("Inc.", "Co., Ltd.", "GmbH") for a row; the
// full name stays in the tooltip. The IEEE's own block holder says nothing about the maker: "".
// A word is dropped only after a space or a comma, so "Canon U.S.A." keeps its "U.S.A".
const legal = /[\s,]+(inc|incorporated|incorporation|corporation|corp|co|company|ltd|limited|llc|gmbh|ag|bv|b\.v|plc|sa|s\.a|srl|ltda|kg|oy|ab|as|technologies|technology|electronics|communications)\.?$/i;
export function shortVendor(vendor: string | undefined): string {
  let v = (vendor ?? "").trim();
  if (/^ieee registration authority$/i.test(v)) return "";
  for (let prev = ""; prev !== v; ) {
    prev = v;
    v = v.replace(legal, "").replace(/[\s,.&]+$/, "");
  }
  return v || (vendor ?? "").trim();
}

// sharedZone is the DNS zone most named devices share ("lab.example"), to leave out of each row; ""
// when no zone is shared by at least a third of the devices with a DNS name.
export function sharedZone(devices: Device[]): string {
  const counts = new Map<string, number>();
  let named = 0;
  for (const d of devices) {
    const dns = d.names.find((n) => n.includes(".") && !isLocal(n));
    if (!dns) continue;
    named++;
    const zone = dns.slice(dns.indexOf(".") + 1).toLowerCase();
    counts.set(zone, (counts.get(zone) ?? 0) + 1);
  }
  let best = "";
  let most = 0;
  for (const [z, n] of counts) if (n > most) [best, most] = [z, n];
  return named > 0 && most * 3 >= named && most >= 2 ? best : "";
}

// displayName is what a row calls a device: what a person wrote, the host that monitors it, its DNS
// name without the shared zone, an mDNS or NetBIOS name; "" when it has none.
export function displayName(d: Device, zone: string): string {
  if (d.edited?.includes("name") && d.name) return d.name;
  if (d.host) return d.host;
  const dns = d.names.find((n) => !isLocal(n) && n.includes("."));
  if (dns) return zone && dns.toLowerCase().endsWith("." + zone) ? dns.slice(0, -(zone.length + 1)) : dns;
  const other = d.names[0];
  return other ? other.replace(/\.local$/i, "") : "";
}

const isLocal = (name: string): boolean => /\.local$/i.test(name);

// portsShort is the first few open ports and how many more.
export function portsShort(ports: number[], max = 5): { shown: number[]; more: number } {
  return { shown: ports.slice(0, max), more: Math.max(0, ports.length - max) };
}

// absent says a device has not answered for more than a day.
export const absent = (d: Device, now: number): boolean => now - new Date(d.last_seen).getTime() > 24 * 3600 * 1000;
