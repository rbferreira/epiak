// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The numbers of the overview's host table and gauges (spec 007, FR-007): CPU, memory and the
// fullest filesystem of every host, from the query API (ADR-0010), three queries for all hosts.
// Agents and scraped exporters both send node_exporter's names with the host label (spec 004
// research R6); a windows_exporter target sends its own, and each query adds them with `or` so a
// Windows host reads like a Linux one (spec 022).
import { queryInstant, type InstantSample } from "../charts/query";

const realFs = 'fstype!~"tmpfs|devtmpfs|overlay|squashfs|ramfs|nsfs|tracefs"';
const winVolumes = 'volume!~"(?i)HarddiskVolume.*"';

export const metricQueries = {
  cpu:
    'clamp(100 * (1 - avg by (host) (rate(node_cpu_seconds_total{host!="",mode="idle"}[5m]))), 0, 100)' +
    ' or clamp(100 * (1 - avg by (host) (rate(windows_cpu_time_seconds_total{host!="",mode="idle"}[5m]))), 0, 100)',
  memory:
    '100 * (1 - sum by (host) (node_memory_MemAvailable_bytes{host!=""}) / sum by (host) (node_memory_MemTotal_bytes{host!=""}))' +
    ' or 100 * (1 - sum by (host) (windows_memory_available_bytes{host!=""}) / sum by (host) (windows_memory_physical_total_bytes{host!=""}))',
  // The volume of a Windows disk is its "mountpoint" (C:), as the table names the fullest one.
  disk:
    `topk by (host) (1, 100 * (1 - node_filesystem_avail_bytes{host!="",${realFs}} / node_filesystem_size_bytes{host!="",${realFs}})` +
    ` or label_replace(100 * (1 - windows_logical_disk_free_bytes{host!="",${winVolumes}} / (windows_logical_disk_size_bytes{host!="",${winVolumes}} > 0)), "mountpoint", "$1", "volume", "(.*)"))`,
} as const;

// The limits drawn on the table and the gauges until the monitoring packages of spec 005 bring
// real thresholds: the values its draft proposes. Past `warn` a value is medium, past `crit`
// critical.
export const limits = {
  cpu: { warn: 90, crit: 97 },
  memory: { warn: 90, crit: 97 },
  disk: { warn: 90, crit: 95 },
} as const;

export type Metric = keyof typeof limits;

export interface HostMetrics {
  cpu?: number;
  memory?: number;
  disk?: number;
  diskMount?: string;
}

// byHost lays the three answers out per host name.
export function byHost(cpu: InstantSample[], memory: InstantSample[], disk: InstantSample[]): Map<string, HostMetrics> {
  const out = new Map<string, HostMetrics>();
  const at = (h: string) => {
    let m = out.get(h);
    if (!m) {
      m = {};
      out.set(h, m);
    }
    return m;
  };
  for (const s of cpu) if (s.metric.host) at(s.metric.host).cpu = clamp(s.value);
  for (const s of memory) if (s.metric.host) at(s.metric.host).memory = clamp(s.value);
  for (const s of disk) {
    if (!s.metric.host) continue;
    const m = at(s.metric.host);
    if (m.disk === undefined || s.value > m.disk) {
      m.disk = clamp(s.value);
      m.diskMount = s.metric.mountpoint;
    }
  }
  return out;
}

function clamp(v: number): number {
  return Math.min(100, Math.max(0, v));
}

export type Level = "ok" | "warn" | "crit";

export function level(metric: Metric, v: number | undefined): Level {
  if (v === undefined) return "ok";
  const l = limits[metric];
  return v >= l.crit ? "crit" : v >= l.warn ? "warn" : "ok";
}

// worst is how bad a host's numbers are, for ordering: 2 critical, 1 medium, 0 fine.
export function worst(m: HostMetrics | undefined): number {
  if (!m) return 0;
  const ls = (["cpu", "memory", "disk"] as const).map((k) => level(k, m[k]));
  return ls.includes("crit") ? 2 : ls.includes("warn") ? 1 : 0;
}

export async function fetchHostMetrics(signal?: AbortSignal): Promise<Map<string, HostMetrics>> {
  const [cpu, memory, disk] = await Promise.all([
    queryInstant(metricQueries.cpu, signal),
    queryInstant(metricQueries.memory, signal),
    queryInstant(metricQueries.disk, signal),
  ]);
  return byHost(cpu, memory, disk);
}

export interface Fleet {
  hosts: number; // hosts that send metrics
  cpu: { avg: number; top: string; topValue: number } | null;
  memory: { avg: number; top: string; topValue: number } | null;
  disk: { top: string; topValue: number; mount?: string } | null;
}

// fleet summarizes the hosts that send metrics, for the gauges.
export function fleet(m: Map<string, HostMetrics>): Fleet {
  const summary = (k: "cpu" | "memory") => {
    let sum = 0;
    let n = 0;
    let top = "";
    let topValue = -1;
    for (const [h, v] of m) {
      const x = v[k];
      if (x === undefined) continue;
      sum += x;
      n++;
      if (x > topValue) {
        topValue = x;
        top = h;
      }
    }
    return n ? { avg: sum / n, top, topValue } : null;
  };
  let disk: Fleet["disk"] = null;
  for (const [h, v] of m) {
    if (v.disk !== undefined && (!disk || v.disk > disk.topValue)) disk = { top: h, topValue: v.disk, mount: v.diskMount };
  }
  return { hosts: m.size, cpu: summary("cpu"), memory: summary("memory"), disk };
}

// busiest names the hosts with the most CPU now, at most n, for the overview's chart.
export function busiest(m: Map<string, HostMetrics>, n = 5): string[] {
  return [...m.entries()]
    .filter(([, v]) => v.cpu !== undefined)
    .sort((a, b) => (b[1].cpu ?? 0) - (a[1].cpu ?? 0) || a[0].localeCompare(b[0]))
    .slice(0, n)
    .map(([h]) => h);
}

// cpuOf is the CPU of the named hosts, one series each, for a range query.
export function cpuOf(hosts: string[]): string {
  const re = hosts.map((h) => h.replace(/[\\.^$|?*+()[\]{}]/g, "\\$&").replaceAll("\\", "\\\\").replaceAll('"', '\\"')).join("|");
  return (
    `clamp(100 * (1 - avg by (host) (rate(node_cpu_seconds_total{host=~"${re}",mode="idle"}[$window]))), 0, 100)` +
    ` or clamp(100 * (1 - avg by (host) (rate(windows_cpu_time_seconds_total{host=~"${re}",mode="idle"}[$window]))), 0, 100)`
  );
}

// How each host is watched and when it last sent good data, for the table's first and last
// columns: the newest passing check or agent sample, and the check types it has (ping, local,
// http…). Two queries for all hosts, once a minute with the numbers.
export const seenQueries = {
  // timestamp() gives a sample's own time only over a plain selector, so the passing checks are
  // picked with "and" rather than filtered inside it.
  last: 'max by (host) ((timestamp(epiak_check_up{host!=""}) and on (host, check) (epiak_check_up{host!=""} == 1)) or timestamp(node_cpu_seconds_total{host!="",mode="idle"}) or timestamp(windows_cpu_time_seconds_total{host!="",mode="idle"}))',
  types: 'count by (host, type) (epiak_check_up{host!=""})',
} as const;

export interface HostSeen {
  at?: number; // milliseconds, the newest good data
  types: Set<string>;
}

// seenByHost lays the two answers out per host name.
export function seenByHost(last: InstantSample[], types: InstantSample[]): Map<string, HostSeen> {
  const out = new Map<string, HostSeen>();
  const at = (h: string) => {
    let v = out.get(h);
    if (!v) {
      v = { types: new Set() };
      out.set(h, v);
    }
    return v;
  };
  for (const s of last) if (s.metric.host && Number.isFinite(s.value)) at(s.metric.host).at = s.value * 1000;
  for (const s of types) if (s.metric.host && s.metric.type) at(s.metric.host).types.add(s.metric.type);
  return out;
}

export async function fetchHostSeen(signal?: AbortSignal): Promise<Map<string, HostSeen>> {
  const [last, types] = await Promise.all([queryInstant(seenQueries.last, signal), queryInstant(seenQueries.types, signal)]);
  return seenByHost(last, types);
}

// shownState is the state a host's row names. A host the engine has no state for yet (its first check
// has not run since the server started) that is already sending numbers is not "No data yet": the
// row would contradict its own meters. It says it is reporting, with no colour, until a check
// has judged it.
export function shownState(state: string, hasNumbers: boolean): string {
  return state === "unknown" && hasNumbers ? "reporting" : state;
}

// watchedBy says how a host is watched, for the line under its name: "agent" when it sends
// metrics or runs local checks, otherwise "ping" when it is pinged.
export function watchedBy(metrics: HostMetrics | undefined, seen: HostSeen | undefined): "agent" | "ping" | undefined {
  if (metrics || seen?.types.has("local")) return "agent";
  if (seen?.types.has("ping")) return "ping";
  return undefined;
}
