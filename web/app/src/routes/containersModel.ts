// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The containers lists (spec 081, part 3): the host page's section and the Containers screen share
// these rules. What needs someone comes first, a row says its state in words, and its second line
// only says what there is to say. The server serves facts, never sentences; the words are made here.
import type { TFunction } from "i18next";
import type { InstantSample } from "../charts/query";
import { asRuleSeverity, type RuleSeverity } from "../components/problemRule";

export interface ContainerInfo {
  host: string;
  name: string;
  engine_name?: string;
  image: string;
  compose_project?: string;
  compose_service?: string;
  coolify?: string; // the linked Coolify resource's host
  coolify_component?: string; // component inside a multi-container Coolify resource, from the server
  state: string;
  health?: string;
  started_at?: string;
  finished_at?: string;
  exit_code?: number;
  exit_requested?: boolean;
  oom_killed?: boolean;
  restart_count: number;
  expected: boolean;
  incident?: number;
  first_seen: string;
  last_seen: string;
  gone_at?: string;
}

export interface EngineInfo {
  state: "ok" | "unreachable" | "unknown" | "none";
  kind?: "docker" | "podman";
  version?: string;
  cgroup_v2: boolean;
  omitted: number;
  reported_at?: string;
}

export interface HostContainers {
  engine: EngineInfo;
  containers: ContainerInfo[];
}

export interface Counts {
  attention: number;
  running: number;
  stopped: number;
  all: number;
  omitted: number;
}

export const containerViews = ["attention", "running", "stopped", "all"] as const;
export type ContainerView = (typeof containerViews)[number];

// The host page's section lists at most this many rows before it collapses, and offers a filter
// field above FILTER.
export const FILTER = 10;
export const COLLAPSE = 30;

export const isRunning = (c: Pick<ContainerInfo, "state">) => c.state === "running" || c.state === "restarting" || c.state === "paused";
const isDown = (c: Pick<ContainerInfo, "state">) => c.state === "exited" || c.state === "dead";

// Why a container needs someone, in the order its row says it. The same facts as the server's own
// reading of the views (containers.Container.Attention), plus its open incident. A container that
// is restarting and has no incident is not one of them: the screen counts what the server counts.
export type Reason = "incident" | "unhealthy" | "exited" | "oom" | "vanished";

export function reasons(c: ContainerInfo): Reason[] {
  const out: Reason[] = [];
  if (c.incident) out.push("incident");
  if (c.health === "unhealthy") out.push("unhealthy");
  if (c.state === "gone") {
    if (c.expected) out.push("vanished");
    return out;
  }
  if (isDown(c) && c.exit_requested === false && (c.exit_code === undefined || c.exit_code !== 0 || c.oom_killed)) out.push("exited");
  if (c.oom_killed && isDown(c) && c.exit_requested === false) out.push("oom");
  return out;
}

export const needsSomeone = (c: ContainerInfo) => reasons(c).length > 0;

// sharedReasons returns the attention reasons shared by every container in a group of two or more,
// so the group's heading can say them once instead of repeating the same mark on every row
// (DESIGN.md §4, "Mark what differs, say once what repeats"). An open incident is never lifted:
// its mark on a row is the link to that container's own incident, which the heading cannot be.
export function sharedReasons(cs: readonly ContainerInfo[]): Reason[] {
  if (cs.length < 2) return [];
  const first = cs[0];
  if (!first) return [];
  return reasons(first).filter((r) => r !== "incident" && cs.every((c) => reasons(c).includes(r)));
}

// containerRule is the 4 px left rule of a container row (DESIGN.md §2, §4): its open incident's
// own severity when it has one, else medium when another condition needs attention; nothing when
// nothing is open.
export function containerRule(c: ContainerInfo, incidentSeverity?: string): RuleSeverity | undefined {
  const why = reasons(c);
  if (why.length === 0) return undefined;
  if (c.incident) {
    const sev = asRuleSeverity(incidentSeverity);
    if (sev) return sev;
    if (incidentSeverity === "info") return why.some((r) => r !== "incident") ? "medium" : undefined;
    return "medium";
  }
  return "medium";
}

// stateAt is the timestamp of a container's current state, for the row's time column.
export function stateAt(c: ContainerInfo): string | undefined {
  if (c.state === "running") return c.started_at;
  if (c.state === "exited" || c.state === "dead") return c.finished_at;
  if (c.state === "gone") return c.gone_at;
  return undefined;
}

// rowStateWord is the short state word beside a container's name, omitting what its reason mark
// already says (never "Vanished" + "vanished 40 min ago").
export function rowStateWord(c: ContainerInfo, why: readonly Reason[], t: TFunction): string | null {
  switch (c.state) {
    case "running":
      return t("containers.state_running");
    case "paused":
      return t("containers.state_paused");
    case "restarting":
      return t("containers.state_restarting");
    case "created":
      return t("containers.state_created");
    case "removing":
      return t("containers.state_removing");
    case "exited":
    case "dead":
      if (why.includes("exited")) return null;
      if (c.exit_requested === true) return t("containers.state_stopped_short");
      return t(c.state === "dead" ? "containers.state_dead_short" : "containers.state_exited_short");
    case "gone":
      return why.includes("vanished") ? null : t("containers.state_gone_short");
    default:
      return t("containers.state_unknown");
  }
}

// sorted puts what needs someone first, then the running ones by display name, then the stopped and gone.
export function sorted(cs: readonly ContainerInfo[]): ContainerInfo[] {
  const weight = (c: ContainerInfo) => (needsSomeone(c) ? 0 : isRunning(c) ? 1 : 2);
  return [...cs].sort((a, b) => weight(a) - weight(b) || a.host.localeCompare(b.host) || labelOf(a).title.localeCompare(labelOf(b).title) || a.name.localeCompare(b.name));
}

export interface Tally {
  running: number;
  stopped: number;
  attention: number;
}

// tally counts a host's containers the way the screen's views do: gone ones are neither running
// nor stopped.
export function tally(cs: readonly ContainerInfo[]): Tally {
  let running = 0;
  let stopped = 0;
  let attention = 0;
  for (const c of cs) {
    if (isRunning(c)) running++;
    else if (c.state !== "gone") stopped++;
    if (needsSomeone(c)) attention++;
  }
  return { running, stopped, attention };
}

// matches is the search: the name, engine name, Coolify resource, image, host or Compose project/service, ignoring case and accents.
export function matches(c: ContainerInfo, text: string): boolean {
  const words = fold(text).split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = fold([c.name, c.engine_name ?? "", c.image, c.host, c.compose_project ?? "", c.compose_service ?? "", c.coolify ?? "", c.coolify_component ?? ""].join(" "));
  return words.every((w) => hay.includes(w));
}

// The name a person recognises (issue 316, spec 098). Coolify names its containers by uuid; the
// server links a container to its Coolify resource (`coolify`) and computes `coolify_component`
// over the whole host per resource identity when the resource runs more than one container (with
// scaled replicas disambiguated by raw name). The raw name stays as secondary text when non-empty
// and distinct. This is a display name only: identity, routes and metric labels keep the raw name.
export interface ContainerLabel {
  title: string;
  raw?: string; // the container's own name, when non-empty and distinct from title
}

export function labelOf(c: ContainerInfo): ContainerLabel {
  const coolify = c.coolify?.trim() ?? "";
  if (!coolify) return { title: c.name };
  const component = c.coolify_component?.trim() ?? "";
  const title = component ? `${coolify} · ${component}` : coolify;
  return c.name && title !== c.name ? { title, raw: c.name } : { title };
}

// forgetTitle names the container in the destructive Forget confirmation, always including the raw
// container name (whose identity and history are affected) without repeating it when already present
// in a disambiguated replica title.
export function forgetTitle(c: ContainerInfo, t: TFunction): string {
  const label = labelOf(c);
  if (label.raw && !label.title.includes(label.raw)) {
    return t("containers.forget_title_named", { title: label.title, name: label.raw });
  }
  return t("containers.forget_title", { name: label.title || c.name });
}

const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

// span writes a duration as one unit: 40 s, 12 min, 3 h, 5 d.
export function span(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  return `${Math.floor(s / 86400)} d`;
}

const since = (iso: string | undefined, now: number) => (iso ? span((now - Date.parse(iso)) / 1000) : "");

// stateText is the state in words: "running for 3 d", "exited 2 h ago with code 137".
export function stateText(c: ContainerInfo, now: number, t: TFunction): string {
  switch (c.state) {
    case "running":
      return c.started_at ? t("containers.state_running_for", { span: since(c.started_at, now) }) : t("containers.state_running");
    case "paused":
      return t("containers.state_paused");
    case "restarting":
      return t("containers.state_restarting");
    case "created":
      return t("containers.state_created");
    case "removing":
      return t("containers.state_removing");
    case "exited":
    case "dead": {
      const key = c.state === "dead" ? "containers.state_dead" : "containers.state_exited";
      if (!c.finished_at) return t(key + "_unknown");
      const when = since(c.finished_at, now);
      if (c.exit_requested === true) return t("containers.state_stopped", { span: when });
      if (c.exit_code !== undefined && c.exit_code !== 0) return t(key + "_code", { span: when, code: c.exit_code });
      return t(key, { span: when });
    }
    case "gone":
      return c.gone_at ? t("containers.state_gone", { span: since(c.gone_at, now) }) : t("containers.state_gone_unknown");
    default:
      return t("containers.state_unknown");
  }
}

// imageShort is the image as repository:tag, without the registry's host or a digest.
export function imageShort(image: string): string {
  let s = image.replace(/@sha256:[0-9a-f]+$/, "");
  if (/^(sha256:)?[0-9a-f]{12,}$/.test(s)) return s.replace(/^sha256:/, "").slice(0, 12);
  const slash = s.indexOf("/");
  if (slash > 0) {
    const first = s.slice(0, slash);
    if (first.includes(".") || first.includes(":") || first === "localhost") s = s.slice(slash + 1);
  }
  return s;
}

export interface Usage {
  cpu?: number; // cores
  memory?: number; // bytes
  limit?: number; // bytes
  exits24h?: number;
}

export const usageKey = (host: string, name: string) => host + "/" + name;

const quote = (v: string) => `"${v.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;

// usageQueries are the instant queries that give every container's usage at once, for one host or,
// with none given, for all of them: never one request per row.
export function usageQueries(host?: string) {
  const sel = host ? `{host=${quote(host)}}` : "";
  return {
    cpu: `sum by (host, container) (rate(epiak_container_cpu_seconds_total${sel}[5m]))`,
    memory: `epiak_container_memory_working_set_bytes${sel}`,
    limit: `epiak_container_memory_limit_bytes${sel}`,
    exits: `round(increase(epiak_container_exits_total${sel}[24h]))`,
  } as const;
}

// usageByContainer lays the answers out by host and container.
export function usageByContainer(answers: { cpu: InstantSample[]; memory: InstantSample[]; limit: InstantSample[]; exits: InstantSample[] }): Map<string, Usage> {
  const out = new Map<string, Usage>();
  const at = (s: InstantSample) => {
    const key = usageKey(s.metric.host ?? "", s.metric.container ?? "");
    let u = out.get(key);
    if (!u) {
      u = {};
      out.set(key, u);
    }
    return u;
  };
  for (const s of answers.cpu) at(s).cpu = Math.max(0, s.value);
  for (const s of answers.memory) at(s).memory = Math.max(0, s.value);
  for (const s of answers.limit) at(s).limit = s.value;
  for (const s of answers.exits) at(s).exits24h = Math.max(0, s.value);
  return out;
}

// facts are the words of a row's second line; it is empty when the row has nothing to say. The
// Coolify resource is not here: it is a link, so the row draws it.
export function facts(c: ContainerInfo, exits24h: number | undefined, t: TFunction): string[] {
  const out: string[] = [];
  if (c.image) out.push(imageShort(c.image));
  if (c.compose_project) out.push(t("containers.fact_compose", { project: c.compose_project }));
  if (c.health && c.health !== "unhealthy") out.push(t("containers.health_" + c.health));
  if (isDown(c) && c.exit_requested === false && c.exit_code !== undefined && c.exit_code !== 0) {
    out.push(t("containers.fact_exit_code", { code: c.exit_code }));
  }
  const restarts = exits24h ?? 0;
  if (restarts > 0) out.push(t("containers.fact_restarts", { count: restarts }));
  if (c.expected) out.push(t("containers.fact_expected"));
  return out;
}

// What a row can do. A person who may operate gets the expected switch; "forget" is only for a
// container that is gone; the links are for everyone.
export interface Actions {
  toggle: "expect" | "unexpect" | null;
  forget: boolean;
  incident: number | null;
}

export function actionsOf(c: ContainerInfo, operator: boolean): Actions {
  return {
    toggle: operator ? (c.expected ? "unexpect" : "expect") : null,
    forget: operator && c.state === "gone",
    incident: c.incident ?? null,
  };
}

// The header of the host page's section: what the engine is, how many run and stop, what the agent
// left out, and one line when the engine cannot be read.
export interface Header {
  engine: string; // "Docker 27.1"
  running: number;
  stopped: number;
  omitted: number;
  note: "" | "unreachable" | "unknown" | "cgroup_v1";
}

export function headerOf(h: HostContainers): Header {
  const t = tally(h.containers);
  const kind = h.engine.kind === "podman" ? "Podman" : h.engine.kind === "docker" ? "Docker" : "";
  const engine = [kind, h.engine.version].filter(Boolean).join(" ");
  const note = h.engine.state === "unreachable" ? "unreachable" : h.engine.state === "unknown" ? "unknown" : h.engine.state === "ok" && !h.engine.cgroup_v2 ? "cgroup_v1" : "";
  return { engine, running: t.running, stopped: t.stopped, omitted: h.engine.omitted, note };
}

// shown says whether the section is on the page at all: a host that never reported an engine and
// has no rows has none.
export function shown(h: HostContainers | undefined): boolean {
  return !!h && (h.engine.state !== "none" || h.containers.length > 0);
}

// visible cuts the rows the section draws: the filter first, then, above COLLAPSE and unless all are
// asked for, only the ones that need someone (a problem is never folded away).
export function visible(cs: readonly ContainerInfo[], text: string, all: boolean): { rows: ContainerInfo[]; folded: number } {
  const found = sorted(cs.filter((c) => matches(c, text)));
  if (all || text.trim() !== "" || cs.length <= COLLAPSE) return { rows: found, folded: 0 };
  const rows = found.filter(needsSomeone);
  return { rows, folded: found.length - rows.length };
}

export interface HostGroup {
  host: string;
  containers: ContainerInfo[];
  attention: number;
}

// groupByHost cuts a list into hosts, the hosts with something that needs someone first, then by
// name; inside each, the rows as sorted.
export function groupByHost(cs: readonly ContainerInfo[]): HostGroup[] {
  const by = new Map<string, ContainerInfo[]>();
  for (const c of cs) by.set(c.host, [...(by.get(c.host) ?? []), c]);
  const groups = [...by.entries()].map(([host, list]) => ({ host, containers: sorted(list), attention: list.filter(needsSomeone).length }));
  return groups.sort((a, b) => Number(b.attention > 0) - Number(a.attention > 0) || a.host.localeCompare(b.host));
}

// The overview's timeline (spec 081, FR-026): the happenings a container left, as the server serves
// them, and the lines they make. One line a host, kind and hour, so a crash loop is one line.
export interface ContainerEvent {
  host: string;
  at: string;
  kind: "container_image_changed" | "container_exited" | "container_oom_kill" | "container_vanished";
  container: string;
  title?: string; // the name a person knows it by (its Coolify resource), when not its own (spec 099)
  detail: Record<string, string>;
}

export interface ContainerLine {
  host: string;
  kind: ContainerEvent["kind"];
  at: Date; // the latest of the line
  containers: string[]; // names, newest first, without repeats
  titles: string[]; // what each is called, in the same order
  count: number; // happenings in the line
  first: ContainerEvent; // the newest, whose detail the line may quote
}

// The most container lines the timeline takes, so a bad hour on a big host does not bury the
// incidents.
export const MAX_LINES = 12;

export function containerLines(events: readonly ContainerEvent[], since: Date): ContainerLine[] {
  const lines = new Map<string, ContainerLine>();
  const sortedEvents = events.filter((e) => new Date(e.at) >= since).sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  for (const e of sortedEvents) {
    const at = new Date(e.at);
    const hour = Math.floor(at.getTime() / 3_600_000);
    const key = `${e.host}|${e.kind}|${hour}`;
    const line = lines.get(key);
    if (!line) {
      lines.set(key, { host: e.host, kind: e.kind, at, containers: [e.container], titles: [e.title || e.container], count: 1, first: e });
    } else {
      line.count++;
      if (!line.containers.includes(e.container)) {
        line.containers.push(e.container);
        line.titles.push(e.title || e.container);
      }
    }
  }
  return [...lines.values()].sort((a, b) => b.at.getTime() - a.at.getTime()).slice(0, MAX_LINES);
}
