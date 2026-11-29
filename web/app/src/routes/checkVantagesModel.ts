// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Where a check runs from (spec 092, ADR-0021): the server and/or agents whose host allows it.
// The logic of the editor's section and of the check page's rows, apart from the screens. What an
// agent allows is what its host's file says, as the agent reported it; nothing here edits it.
import type { TFunction } from "i18next";
import type { SeriesQuery } from "../charts/query";
import { BEATS, type Beats } from "./heartbeatModel";

export const SERVER = "server";
export const AGENT_PREFIX = "agent:";
// Where the guide that explains the host's file lives in the repository.
export const VANTAGE_GUIDE = "docs/guide/agent.md";
export const VANTAGE_FILE = "/etc/epiak/vantage.yaml";

export type Rule = "all" | "any";

export interface ProbePolicy {
  state: "on" | "off" | "ignored";
  reason?: string;
  path?: string;
  targets?: string[];
  ports?: number[];
  kinds?: string[];
  allow?: { secrets?: boolean; requests?: boolean; content?: boolean; loopback?: boolean; link_local?: boolean; metadata?: boolean };
  runs_per_minute?: number;
}

// VantageAgent is one row of GET /agents/vantages.
export interface VantageAgent {
  host: string;
  connected: boolean;
  eligible: boolean;
  reason?: "agent_too_old" | "off" | "ignored";
  file_reason?: string;
  policy?: ProbePolicy;
}

export interface VantageWarning {
  vantage: string;
  code: "vantage_outside_scope" | "vantage_port_not_allowed" | "vantage_name_unlisted";
}

export interface VantageStatus {
  vantage: string;
  state: "up" | "down" | "unknown";
  last_result_at: string | null;
  latency_ms: number | null;
  last_error: string;
}

// What the model reads of a check being edited.
export interface VantageDraft {
  type: string;
  params: {
    address?: string;
    port?: number;
    name?: string;
    server?: string;
    url?: string;
    method?: string;
    headers?: Record<string, string>;
    body?: string;
    expected_content?: string;
    auth_kind?: string;
  };
  has_secret?: boolean;
  secret?: string;
}

export const agentVantage = (host: string) => AGENT_PREFIX + host;
export const hostOfVantage = (v: string) => (v.startsWith(AGENT_PREFIX) ? v.slice(AGENT_PREFIX.length) : null);

// serverOnly is how a check that was never given another place reads.
export const serverOnly = (v: string[] | undefined) => !v || v.length === 0 || (v.length === 1 && v[0] === SERVER);

// setVantage adds or removes one place; the server stays first, the agents by name, as the API
// keeps them, so a form with no change is not dirty.
export function setVantage(list: string[], v: string, on: boolean): string[] {
  const rest = new Set(list.filter((x) => x !== v));
  if (on) rest.add(v);
  const agents = [...rest].filter((x) => x !== SERVER).sort();
  return [...(rest.has(SERVER) ? [SERVER] : []), ...agents];
}

// Whether a check of this type can be given a vantage at all: a speed test never runs from an
// agent (ADR-0021), and a local check is the host's own.
export const canChooseVantage = (type: string) => type !== "speed" && type !== "local";

// What a check needs of the agent that runs it.
export function needs(d: VantageDraft): { secret: boolean; request: boolean; content: boolean } {
  const p = d.params;
  const http = d.type === "http";
  const method = (p.method ?? "GET").toUpperCase();
  return {
    secret: http && ((!!p.auth_kind && p.auth_kind !== "none") || !!d.has_secret || !!d.secret),
    request: http && (method !== "GET" && method !== "HEAD" ? true : Object.keys(p.headers ?? {}).length > 0 || !!p.body),
    content: http && !!p.expected_content,
  };
}

export type ProblemCode =
  | "agent_too_old"
  | "off"
  | "ignored"
  | "kind"
  | "secret"
  | "request"
  | "content"
  | "vantage_outside_scope"
  | "vantage_port_not_allowed"
  | "vantage_name_unlisted";

// A problem is a reason a chosen vantage cannot run the check. One that blocks is one the server
// refuses when saving; the others are warnings, because a name resolves on the agent.
export interface Problem {
  code: ProblemCode;
  blocks: boolean;
}

// target is where the check connects, as far as the form can tell; host is "" when it cannot (an
// empty address is the host's own, which the server knows).
export function targetOf(d: VantageDraft): { host: string; port: number } {
  const p = d.params;
  switch (d.type) {
    case "ping":
      return { host: (p.address ?? "").trim(), port: 0 };
    case "tcp":
    case "tls":
      return { host: (p.address ?? "").trim(), port: p.port ?? 0 };
    case "dns": {
      const server = (p.server ?? "").trim();
      if (!server) return { host: "", port: 0 };
      if (server.startsWith("[")) {
        const m = /^\[([^\]]*)\](?::(\d+))?$/.exec(server);
        return m ? { host: m[1] ?? "", port: m[2] ? Number(m[2]) : 53 } : { host: "", port: 0 };
      }
      const colons = server.split(":").length - 1;
      if (colons === 1) {
        const [h, port] = server.split(":");
        return { host: h ?? "", port: Number(port) || 53 };
      }
      return { host: server, port: 53 }; // a name or an IPv6 address with no port
    }
    case "http": {
      try {
        const u = new URL(p.url ?? "");
        const port = u.port ? Number(u.port) : u.protocol === "https:" ? 443 : 80;
        return { host: u.hostname.replace(/^\[|\]$/g, ""), port };
      } catch {
        return { host: "", port: 0 };
      }
    }
  }
  return { host: "", port: 0 };
}

// ipv4 reads a dotted address as a number, or null.
function ipv4(s: string): number | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s);
  if (!m) return null;
  const o = m.slice(1).map(Number);
  if (o.length !== 4 || o.some((n) => n > 255)) return null;
  return (((o[0] ?? 0) << 24) | ((o[1] ?? 0) << 16) | ((o[2] ?? 0) << 8) | (o[3] ?? 0)) >>> 0;
}

// inRange says whether an IPv4 address is in a listed range ("192.0.2.0/24", or one address).
function inRange(addr: number, range: string): boolean | null {
  const [base, bits] = range.split("/");
  const b = ipv4(base ?? "");
  if (b === null) return null; // an IPv6 range: the server tells
  const n = bits === undefined ? 32 : Number(bits);
  if (!Number.isInteger(n) || n < 0 || n > 32) return null;
  const mask = n === 0 ? 0 : (0xffffffff << (32 - n)) >>> 0;
  return (addr & mask) >>> 0 === (b & mask) >>> 0;
}

// scopeProblem says whether a target is outside what a host's file allows, as far as the form can
// tell: only IPv4 addresses and exact names are judged here; anything else is left to the server's
// own warnings.
export function scopeProblem(policy: ProbePolicy, host: string, port: number): ProblemCode | null {
  if (!host || policy.state !== "on") return null;
  const ports = policy.ports ?? [];
  if (port > 0 && ports.length > 0 && !ports.includes(port)) return "vantage_port_not_allowed";
  const targets = policy.targets ?? [];
  const a = ipv4(host);
  if (a !== null) {
    const allow = policy.allow ?? {};
    const top = a >>> 24;
    // What an agent never connects to, and what only its file can allow (ADR-0021).
    if (a === 0 || top >= 224) return "vantage_outside_scope";
    if (top === 127 && !allow.loopback) return "vantage_outside_scope";
    if (a >>> 16 === 0xa9fe && (!allow.link_local || (a === 0xa9fea9fe && !allow.metadata))) return "vantage_outside_scope";
    return targets.some((t) => inRange(a, t) === true) ? null : "vantage_outside_scope";
  }
  if (host.includes(":")) return null; // an IPv6 address
  if (targets.some((t) => t.toLowerCase() === host.toLowerCase())) return null;
  // A name resolves on the agent: it is allowed when what it resolves to is in a listed range.
  return targets.some((t) => t.includes("/") || /^[\d.]+$/.test(t) || t.includes(":")) ? "vantage_name_unlisted" : "vantage_outside_scope";
}

// problemsOf is what keeps one chosen agent from running the check, in the order a person fixes
// them. serverWarnings are the API's, for a target the form cannot read (an empty address).
export function problemsOf(agent: VantageAgent | undefined, d: VantageDraft, serverWarnings: VantageWarning[] = []): Problem[] {
  if (!agent) return [{ code: "off", blocks: true }];
  if (!agent.eligible) return [{ code: agent.reason ?? "off", blocks: true }];
  const pol = agent.policy;
  const out: Problem[] = [];
  if (pol) {
    if (!(pol.kinds ?? []).includes(d.type)) out.push({ code: "kind", blocks: true });
    const n = needs(d);
    if (n.secret && !pol.allow?.secrets) out.push({ code: "secret", blocks: true });
    if (n.request && !pol.allow?.requests) out.push({ code: "request", blocks: true });
    if (n.content && !pol.allow?.content) out.push({ code: "content", blocks: true });
    const t = targetOf(d);
    const scope = scopeProblem(pol, t.host, t.port);
    if (scope) out.push({ code: scope, blocks: false });
    else if (!t.host) {
      for (const w of serverWarnings) if (w.vantage === agentVantage(agent.host)) out.push({ code: w.code, blocks: false });
    }
  }
  return out;
}

// Words of what a host allows, as parts the screen puts in its own language.
export interface PolicyWords {
  kinds: string[];
  targets: string[];
  ports: number[]; // empty: any port
  secrets: boolean;
  requests: boolean;
  content: boolean;
  loopback: boolean; // loopback, link-local or metadata allowed: said as a warning, not as a feature
  runsPerMinute?: number;
}

export function policyWords(p: ProbePolicy | undefined): PolicyWords | null {
  if (!p || p.state !== "on") return null;
  const a = p.allow ?? {};
  return {
    kinds: p.kinds ?? [],
    targets: p.targets ?? [],
    ports: p.ports ?? [],
    secrets: !!a.secrets,
    requests: !!a.requests,
    content: !!a.content,
    loopback: !!(a.loopback || a.link_local || a.metadata),
    runsPerMinute: p.runs_per_minute,
  };
}

// allowsText is what a host allows, in one line: "Allows ping, tcp to 192.0.2.0/24 · any port · no secrets".
export function allowsText(w: PolicyWords, t: TFunction): string {
  const parts = [
    t("vantage.allows", { kinds: w.kinds.join(", "), targets: w.targets.join(", ") }),
    w.ports.length ? t("vantage.allow_ports", { ports: w.ports.join(", ") }) : t("vantage.allow_any_port"),
    w.secrets ? t("vantage.allow_secrets") : t("vantage.allow_no_secrets"),
  ];
  if (w.requests) parts.push(t("vantage.allow_requests"));
  if (w.content) parts.push(t("vantage.allow_content"));
  if (w.loopback) parts.push(t("vantage.allow_loopback"));
  return parts.join(" · ");
}

// The order agents are listed in: the ones that can be chosen first, then by name.
export function sortAgents(list: VantageAgent[]): VantageAgent[] {
  return [...list].sort((a, b) => Number(b.eligible) - Number(a.eligible) || a.host.localeCompare(b.host));
}

// Whether any agent could be chosen: when none can, the editor says one quiet line, not a list.
export const anyEligible = (list: VantageAgent[]) => list.some((a) => a.eligible);

// What the rule says, in numbers: how many of the vantages that know are failing.
export interface Combined {
  rule: Rule;
  down: number;
  known: number;
  unknown: number;
}

export function combinedOf(rule: string | undefined, status: VantageStatus[]): Combined {
  const down = status.filter((s) => s.state === "down").length;
  const up = status.filter((s) => s.state === "up").length;
  return { rule: rule === "any" ? "any" : "all", down, known: down + up, unknown: status.length - down - up };
}

// statusOrder lists the server first, then the agents by name, as the check keeps them.
export function statusOrder(status: VantageStatus[]): VantageStatus[] {
  return [...status].sort((a, b) => Number(b.vantage === SERVER) - Number(a.vantage === SERVER) || a.vantage.localeCompare(b.vantage));
}

// The strip: one bar for a stretch of the period, read from the vantage's own series and drawn by
// the heartbeat strip every check uses (spec 083), so a vantage's strip reads like a check's.
export const stripCells = BEATS;

export function stripWindow(now: number, periodS: number): { start: number; end: number; step: number } {
  const step = Math.max(60, Math.ceil(periodS / stripCells / 60) * 60);
  const end = Math.floor(now / step) * step + step; // an evaluation covers the stretch before it
  return { start: end - (stripCells - 1) * step, end, step };
}

const quote = (v: string) => `"${v.replaceAll("\\", "\\\\").replaceAll('"', '\\"')}"`;

// stripQuery asks for every vantage of a check at once: each vantage's share of passing runs in
// each stretch, named by the series' host so the answer says which is which.
export function stripQuery(name: string, host: string): SeriesQuery[] {
  const sel = `{check=${quote(name)},host=${quote(host)}}`;
  return [{ expr: `sum by (host) (label_replace(avg_over_time(epiak_check_vantage_up${sel}[$window]), "host", "$1", "vantage", "(.*)"))` }];
}

// latencyQuery is the vantages' mean response time in each stretch, in seconds, named as stripQuery.
export function latencyQuery(name: string, host: string): SeriesQuery[] {
  const sel = `{check=${quote(name)},host=${quote(host)}}`;
  return [{ expr: `avg by (host) (label_replace(avg_over_time(epiak_check_vantage_latency_seconds${sel}[$window]), "host", "$1", "vantage", "(.*)"))` }];
}

// beatsOf turns a vantage's stretches into the strip's answer: a stretch that passed every run is
// up, one with a failure is down, one with no run has no bar. x is each stretch's time.
export function beatsOf(x: number[], up: (number | null)[] | undefined, latency: (number | null)[] | undefined): Beats {
  const out: Beats = { at: [], state: "", ms: [] };
  (up ?? []).forEach((v, i) => {
    if (v === null || x[i] === undefined) return;
    out.at.push(x[i] as number);
    out.state += v >= 0.999 ? "u" : "d";
    const s = latency?.[i];
    out.ms.push(s === null || s === undefined ? 0 : Math.round(s * 1000));
  });
  return out;
}

// seriesFor finds the series of one vantage in the answer; the server's label is "server".
export function seriesFor(series: { label: string; values: (number | null)[] }[], vantage: string): (number | null)[] | undefined {
  const label = hostOfVantage(vantage) ?? SERVER;
  return series.find((s) => s.label === label)?.values;
}

// One row of the check page: what is known of a vantage, or that nothing is yet.
export function rowsFor(vantages: string[] | undefined, status: VantageStatus[] | undefined): VantageStatus[] {
  const known = new Map((status ?? []).map((s) => [s.vantage, s]));
  const list = vantages && vantages.length ? vantages : (status ?? []).map((s) => s.vantage);
  return statusOrder(list.map((v) => known.get(v) ?? { vantage: v, state: "unknown" as const, last_result_at: null, latency_ms: null, last_error: "" }));
}
