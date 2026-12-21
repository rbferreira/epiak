// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The Hosts screen's figures and ordering, apart from the screen so they can be tested.
import { asRuleSeverity, worstSeverity, type RuleSeverity } from "../components/problemRule";
import { level, worst, type HostMetrics, type Level, type Metric } from "./host-metrics";
import type { IncidentSummary, OverviewRow } from "./overview-data";

export interface HostCounts {
  total: number;
  up: number;
  down: number;
  maintenance: number;
  restarting: number; // their agent said the machine is shutting down (spec 116): like maintenance, nobody has to act
  disabled: number; // switched off on purpose (spec 020): neither up nor down
  impacted: number; // up themselves but behind something that is down; neither up nor down
}

// hostCounts counts each host once, by its own state. A host in maintenance is not up and a host
// that is down is down; the overview's counts say the same on the same data.
export function hostCounts(hosts: OverviewRow[]): HostCounts {
  const n = (state: string) => hosts.filter((h) => h.state === state).length;
  return { total: hosts.length, up: n("up"), down: n("down"), maintenance: n("maintenance"), restarting: n("restarting"), disabled: n("disabled"), impacted: n("impacted") };
}

// ---- Sorting, the problems filter and what the URL keeps ----

// A column, or "label:<key>": the rows grouped by that label key's value (spec 021).
export type SortKey = "name" | "state" | "cpu" | "memory" | "disk" | "since" | "runs_on" | `label:${string}`;
export type Sort = readonly [SortKey, boolean]; // the column, and whether it runs high to low
const columnKeys: readonly string[] = ["name", "state", "cpu", "memory", "disk", "since", "runs_on"];

// asSortKey reads a key from the URL; anything that is not a column or a label key is not one.
export function asSortKey(raw: string): SortKey | null {
  if (columnKeys.includes(raw)) return raw as SortKey;
  return raw.startsWith("label:") && raw.length > "label:".length ? (raw as SortKey) : null;
}

// labelSortKey is the label key a sort groups by, or null for any other sort.
export function labelSortKey(sort: Sort | null): string | null {
  return sort && sort[0].startsWith("label:") ? sort[0].slice("label:".length) : null;
}

// labelKeysOf lists the label keys on the rows, sorted: what the "Sort by label" choice offers.
export function labelKeysOf(rows: readonly OverviewRow[]): string[] {
  const keys = new Set<string>();
  for (const r of rows) for (const k of Object.keys(r.labels ?? {})) keys.add(k);
  return [...keys].sort((a, b) => a.localeCompare(b));
}

// labelValue is a row's value for the key of a label sort; undefined (last) when it has none or the
// sort is another.
export function labelValue(r: OverviewRow, k: SortKey): string | undefined {
  return k.startsWith("label:") ? r.labels?.[k.slice("label:".length)] : undefined;
}

// nextSort is a click on a header: the same column flips, another starts the way a person reads it:
// names, states and the oldest data first; the busiest first for a number.
export function nextSort(cur: Sort | null, k: SortKey): Sort {
  if (cur && cur[0] === k) return [k, !cur[1]];
  return [k, k === "cpu" || k === "memory" || k === "disk"];
}

// The views of the list (spec 078): its counters. Attention, up, maintenance and disabled split the
// rows; all is every one.
export type HostView = "attention" | "up" | "maintenance" | "disabled" | "all";
export const hostViews: readonly HostView[] = ["attention", "up", "maintenance", "disabled", "all"];

export function asHostView(raw: string | null): HostView | null {
  return hostViews.includes(raw as HostView) ? (raw as HostView) : null;
}

export interface HostsState {
  search: string;
  label: string;
  view: HostView | null; // null: the screen's own choice, attention when it counts something
  sort: Sort | null; // null is the table's own order: problems first
}

// readHostsState reads the URL: ?q=&label=&view=attention&sort=cpu (sort=-cpu runs high to low).
// The old ?problems=1 reads as the attention view.
export function readHostsState(q: URLSearchParams): HostsState {
  const raw = q.get("sort") ?? "";
  const key = asSortKey(raw.replace(/^-/, ""));
  return {
    search: q.get("q") ?? "",
    label: q.get("label") ?? "",
    view: asHostView(q.get("view")) ?? (q.get("problems") === "1" ? "attention" : null),
    sort: key ? [key, raw.startsWith("-")] : null,
  };
}

export function writeHostsState(s: HostsState): URLSearchParams {
  const q = new URLSearchParams();
  if (s.search) q.set("q", s.search);
  if (s.label) q.set("label", s.label);
  if (s.view) q.set("view", s.view);
  if (s.sort) q.set("sort", (s.sort[1] ? "-" : "") + s.sort[0]);
  return q;
}

// silenced is a state nobody has to look at now: maintenance, a machine that restarts (spec 116)
// and a disabled object.
export const silenced = (state: string): boolean => state === "maintenance" || state === "restarting" || state === "disabled";

// needsAttention is a row to look at first (spec 078): neither in maintenance nor disabled, and
// down, impacted, of unknown state, with a failing part, an open incident on one of its threshold
// series, or a number past its limit.
export function needsAttention(r: OverviewRow, m: HostMetrics | undefined): boolean {
  if (silenced(r.state)) return false; // nobody has to look at it now
  return (
    r.state === "down" ||
    r.state === "impacted" ||
    r.state === "unknown" ||
    r.problems > 0 ||
    (r.alerts?.length ?? 0) > 0 ||
    (r.kind === "host" && worst(m) > 0)
  );
}

// alertName is an incident's name on its host's row: its title without the host, which the row
// already names ("Low memory on web1" is "Low memory" on web1's row, spec 099), with its value
// ("Low memory 4.2%") when the reason starts with a short one. The host's own incident is on its row
// only while the host answers and the incident is still open, an unstable one between two failures
// (spec 096): null, for the row to word it as that.
export function alertName(i: { root: string; root_name: string; reason: string; part?: string }, host: string): string | null {
  if (i.root === "host:" + host) return null;
  if (i.part) {
    const now = (i.reason.split(" · ")[0] ?? "").replace(/^(agora|now) /, "").trim();
    return now.length > 0 && now.length <= 10 && /\d/.test(now) ? `${i.part} · ${now}` : i.part;
  }
  const h = host.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const title = i.root_name.trim();
  let name = title
    .replace(new RegExp(`\\s+(?:on|of|for|em|de|do|da|no|na)\\s+${h}(?=$|[\\s:(,])`), "")
    .replace(new RegExp(`^${h}\\s+`), "");
  if (name === title) name = title.split(" · ").filter((p) => p !== host).join(" · "); // a rule's own name
  const value = (i.reason.split(" (")[0] ?? "").trim();
  // An incident whose name is empty still has a key: never a badge with no text.
  const shown = name.trim() || title || i.root;
  return value.length > 0 && value.length <= 10 && /\d/.test(value) && shown !== i.root ? `${shown} ${value}` : shown;
}

// hostRule is the 4 px left rule of a host or standalone check row (DESIGN.md §2, §4): critical
// when down, else the worst open severity on it; a warning limit or impacted state is medium;
// nothing when nothing is open (or while in maintenance or disabled).
export function hostRule(r: OverviewRow, m: HostMetrics | undefined, incidents: readonly IncidentSummary[]): RuleSeverity | undefined {
  if (silenced(r.state)) return undefined;
  if (r.state === "down") return "critical";
  const severities: (string | undefined)[] = [];
  const byId = new Map(incidents.map((i) => [i.id, i]));
  const ids = new Set<number>(r.alerts ?? []);
  if (r.incident !== undefined) ids.add(r.incident);
  for (const id of ids) {
    const inc = byId.get(id);
    if (!inc || inc.maintenance) continue;
    severities.push(asRuleSeverity(inc.severity) ?? (inc.severity === "info" ? undefined : "medium"));
  }
  if (r.kind === "host" && m) {
    for (const k of ["cpu", "memory", "disk"] as const) {
      const v = m[k];
      if (v === undefined) continue;
      const lv = level(k, v);
      if (lv === "crit") severities.push("critical");
      else if (lv === "warn") severities.push("medium");
    }
  }
  if (r.state === "impacted") severities.push("medium");
  if (r.state === "up" && r.problems > 0) {
    const prefix = r.name + "/";
    const checkSevs = incidents
      .filter((i) => !i.maintenance && i.root.startsWith("check:") && i.root_name.startsWith(prefix))
      .map((i) => asRuleSeverity(i.severity));
    const worstCheck = worstSeverity(checkSevs);
    severities.push(worstCheck ?? "high");
  }
  return worstSeverity(severities);
}

// shortAlertName turns an open incident on a host row into a short mark (a word or two, never a
// sentence) and puts the full description in `title` (DESIGN.md §4, "Mark").
export function shortAlertName(
  i: { root: string; root_name: string; title?: string; reason: string; part?: string },
  host: string,
  t: (key: string, opts?: Record<string, unknown>) => string,
): { label: string; title: string } {
  const full = alertName(i, host);
  if (full === null) {
    const base = i.title || t("hosts.own_open");
    return {
      label: t("hosts.own_open_short"),
      title: i.reason && !base.includes(i.reason) ? `${base} · ${i.reason}` : base,
    };
  }
  const sentence = i.title || full;
  const title = i.reason && !sentence.includes(i.reason) ? `${sentence} · ${i.reason}` : sentence;
  if (i.root.startsWith("port:") || /^(?:porta nova|new port|exposed port)\b/i.test(full)) {
    return { label: t("hosts.mark_new_port"), title };
  }
  if (
    i.root.startsWith("container:") ||
    /^(?:contêiner|container)\b/i.test(full) ||
    /\b(?:fails its health check|falha na verificação de saúde|vanished|sumiu|out of memory|falta de memória)\b/i.test(full)
  ) {
    const vanished = /\b(?:vanished|sumiu)\b/i.test(`${full} ${i.title ?? ""}`);
    return { label: t(vanished ? "hosts.mark_container_vanished" : "hosts.mark_container_failing"), title };
  }
  if (full.length > 24 && /\b(?:restarted|reiniciou)\b/i.test(full)) {
    return { label: t("hosts.mark_restarted"), title };
  }
  if (full.length <= 24) return { label: full, title };
  const part = i.part?.trim();
  if (part && part.length <= 24) return { label: part, title };
  if (i.root.startsWith("check:")) return { label: t("hosts.mark_check_failing"), title };
  if (i.root.startsWith("agent:")) return { label: t("hosts.mark_agent_silent"), title };
  const cut = full.slice(0, 23).replace(/\s+\S*$/, "").trim() || full.slice(0, 23).trim();
  return { label: `${cut}…`, title };
}

export function inHostView(r: OverviewRow, m: HostMetrics | undefined, v: HostView): boolean {
  switch (v) {
    case "all":
      return true;
    case "attention":
      return needsAttention(r, m);
    case "up":
      return r.state === "up" && !needsAttention(r, m);
    case "maintenance":
      return r.state === "maintenance" || r.state === "restarting"; // listed with it: nobody has to look
    default:
      return r.state === v;
  }
}

export function hostViewCounts(rows: readonly OverviewRow[], metrics: Map<string, HostMetrics> | undefined): Record<HostView, number> {
  const out = { attention: 0, up: 0, maintenance: 0, disabled: 0, all: 0 } as Record<HostView, number>;
  for (const r of rows) for (const v of hostViews) if (inHostView(r, r.kind === "host" ? metrics?.get(r.name) : undefined, v)) out[v]++;
  return out;
}

// ---- Where a host comes from: the groups of the list (spec 078) ----

// HostInfo is what GET /hosts says of a host that the list shows.
export interface HostInfo {
  name: string;
  address?: string;
  depends_on: string[];
  runs_on?: string;
  host_check?: string | null;
  proxmox?: { cluster: string; id: string } | null;
  coolify?: { instance: string; id: string } | null;
  plugin?: { plugin: string; id: string } | null;
  stopped_normal?: boolean; // On demand: normally off (spec 020)
}

export type OriginKind = "proxmox" | "coolify" | "plugin" | "manual" | "checks";
const originOrder: readonly OriginKind[] = ["proxmox", "coolify", "plugin", "manual", "checks"];

export interface Origin {
  kind: OriginKind;
  name: string; // the cluster, the instance or the plugin; empty for the others
}

export function originOf(r: OverviewRow, h: HostInfo | undefined): Origin {
  if (r.kind !== "host") return { kind: "checks", name: "" };
  if (h?.proxmox) return { kind: "proxmox", name: h.proxmox.cluster };
  if (h?.coolify) return { kind: "coolify", name: h.coolify.instance };
  if (h?.plugin) return { kind: "plugin", name: h.plugin.plugin };
  return { kind: "manual", name: "" };
}

// isServer is the host the others of its group run on: a Proxmox node in a Proxmox group, a Coolify
// server in a Coolify group. A Coolify server that is a Proxmox guest is in the Proxmox group, as a
// guest.
export function isServer(h: HostInfo | undefined): boolean {
  if (h?.proxmox) return h.proxmox.id.startsWith("node/");
  return !!h?.coolify?.id.startsWith("server/");
}

// isCoolifyServer is a host Coolify runs apps on, whatever group it is in.
export function isCoolifyServer(h: HostInfo | undefined): boolean {
  return !!h?.coolify?.id.startsWith("server/");
}

export interface Group<T> {
  key: string;
  origin: Origin;
  rows: T[];
}

// grouped splits rows by origin, keeping their order inside a group; the groups go Proxmox, Coolify,
// plugins, hosts added by hand, standalone checks, and by name within a kind.
export function grouped<T>(rows: readonly T[], origin: (r: T) => Origin): Group<T>[] {
  const by = new Map<string, Group<T>>();
  for (const r of rows) {
    const o = origin(r);
    const key = `${o.kind}:${o.name}`;
    let g = by.get(key);
    if (!g) {
      g = { key, origin: o, rows: [] };
      by.set(key, g);
    }
    g.rows.push(r);
  }
  return [...by.values()].sort(
    (a, b) => originOrder.indexOf(a.origin.kind) - originOrder.indexOf(b.origin.kind) || a.origin.name.localeCompare(b.origin.name),
  );
}

// groupCounts is what a group heading counts besides its rows: a Proxmox group has nodes and
// guests, a Coolify one servers and apps. A count of zero is left out ("1 guest", not "0 nodes · 1
// guest"); the other kinds say nothing. Each entry is a catalog key and its count.
export function groupCounts(kind: OriginKind, servers: number, others: number): { key: string; count: number }[] {
  const keys = kind === "proxmox" ? ["hosts.ctx_nodes", "hosts.ctx_guests"] : kind === "coolify" ? ["hosts.ctx_servers", "hosts.ctx_apps"] : [];
  return keys.map((key, i) => ({ key, count: i === 0 ? servers : others })).filter((c) => c.count > 0);
}

// sortRows orders rows by one column. A row with no value for it (no data) goes last whichever
// way the column runs; ties are by name.
export function sortRows<T extends { name: string }>(rows: T[], sort: Sort, value: (r: T, k: SortKey) => number | string | undefined): T[] {
  const [key, desc] = sort;
  return [...rows].sort((a, b) => {
    const x = value(a, key);
    const y = value(b, key);
    if (x === undefined || y === undefined) {
      if (x !== y) return x === undefined ? 1 : -1;
    } else if (x !== y) {
      // Numbers by value; text with its digits as numbers too, so "web2" comes before "web10".
      const c = typeof x === "number" && typeof y === "number" ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true });
      return desc ? -c : c;
    }
    return a.name.localeCompare(b.name);
  });
}

// barWidth is a bar's width in percent: a value past 100 or below 0 must not leave its track.
export function barWidth(v: number): number {
  return Math.max(0, Math.min(100, v));
}

// ---- The phone's card ----

export interface LinePart {
  metric: Metric;
  text: string;
  level: Level;
}

// phoneLine is the one line of a host's card on a phone: "CPU 12% · Mem 79% · Disk 94% /mnt/data".
// A metric with no data is left out, never written as a zero; each part carries its level so the
// one past its limit can be marked.
export function phoneLine(m: HostMetrics | undefined, names: Record<Metric, string>): LinePart[] {
  const parts: LinePart[] = [];
  for (const metric of ["cpu", "memory", "disk"] as const) {
    const v = m?.[metric];
    if (v === undefined) continue;
    const mount = metric === "disk" && m?.diskMount ? ` ${m.diskMount}` : "";
    parts.push({ metric, text: `${names[metric]} ${Math.round(v)}%${mount}`, level: level(metric, v) });
  }
  return parts;
}
