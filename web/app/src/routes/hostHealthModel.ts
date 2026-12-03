// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The health checks list of a host's page (spec 087, part 3): what the server says, worded for the
// reader. The server gives facts, never sentences; this is where they become words, and where the
// verdict on top is counted. Color is never decided here: only what needs someone carries a
// severity, and the screen draws that.
import type { TFunction } from "i18next";
import { format } from "../charts/query";

export type HealthState = "ok" | "note" | "attention" | "unknown";

export interface HealthItem {
  id: string;
  state: HealthState;
  severity?: string; // only with state attention
  incident?: number;
  chart?: string;
  why?: string; // only with state unknown
  since?: string;
  value?: Record<string, unknown>;
}

export interface Health {
  attention: number;
  unknown: number;
  at: string;
  items: HealthItem[];
}

// Row is an item as the screen draws it: a label, the fact in words, and what to add to it.
export interface Row {
  id: string;
  label: string;
  fact: string;
  note: string; // muted words after the fact: why it is unknown, or what the fact means
  state: HealthState;
  severity?: string;
  incident?: number;
  chart?: string;
  section?: string; // the id of the part of the page that says more (the ports and firewall block)
}

// ageText writes a duration the way a person says it: "41 days", "5 hours", "12 minutes".
export function ageText(seconds: number, t: TFunction): string {
  const s = Math.max(0, seconds);
  if (s >= 2 * 86400) return t("health.age_days", { count: Math.floor(s / 86400) });
  if (s >= 2 * 3600) return t("health.age_hours", { count: Math.floor(s / 3600) });
  return t("health.age_minutes", { count: Math.max(1, Math.floor(s / 60)) });
}

// oomNote says where the latest out-of-memory kill happened: the whole machine, or one container,
// service or guest that reached its own limit while the host had memory (issue #329).
function oomNote(v: Record<string, unknown>, t: TFunction): string {
  const what = str(v.last_process) || t("health.oom_what_unknown");
  const scope = str(v.last_scope);
  if (scope === "host") return t("health.oom_last_host", { what });
  if (scope !== "cgroup") return "";
  const kind = str(v.last_place_kind);
  const ref = str(v.last_place);
  let place = ref;
  if (v.last_place_named !== true && (kind === "lxc" || kind === "container")) place = t("health.oom_place_container", { id: ref });
  else if (kind === "service") place = t("health.oom_place_service", { name: ref.replace(/\.service$/, "") });
  if (!place) return t("health.oom_last_group", { what });
  return t("health.oom_last_limit", { place, what });
}

const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const str = (v: unknown): string => (typeof v === "string" ? v : "");

// verdictOf counts what the list says on top: the items that need someone, and the ones not known.
export function verdictOf(h: Health): { attention: number; unknown: number } {
  return { attention: h.attention, unknown: h.unknown };
}

// verdictText is the line on top: "2 to look at" or "All passing". What is not known is said
// beside it, never folded into "passing".
export function verdictText(h: Health, t: TFunction): { main: string; extra: string } {
  const v = verdictOf(h);
  return {
    main: v.attention > 0 ? t("health.verdict_attention", { count: v.attention }) : t("health.verdict_ok"),
    extra: v.unknown > 0 ? t("health.verdict_unknown", { count: v.unknown }) : "",
  };
}

// rows words every item of the list.
export function rows(h: Health, t: TFunction, lang: string, now: number): Row[] {
  return h.items.map((it) => {
    const r: Row = { id: it.id, label: t("health.item." + it.id), fact: "", note: "", state: it.state, severity: it.severity, incident: it.incident, chart: it.chart };
    if (it.state === "unknown") {
      r.fact = t("health.unknown");
      r.note = t("health.why." + (it.why ?? "unreadable"));
      return r;
    }
    const v = it.value ?? {};
    switch (it.id) {
      case "agent": {
        r.fact = t(v.connected ? "health.agent_connected" : "health.agent_silent", { version: str(v.version) });
        if (v.behind) r.note = t("health.agent_behind");
        break;
      }
      case "boot": {
        const up = num(v.uptime_s) ?? 0;
        r.fact = t("health.boot", { age: ageText(up, t) });
        const sd = str(v.shutdown);
        if (sd === "clean" || sd === "unclean") r.note = t("health.shutdown_" + sd);
        else if (str(v.shutdown_why) && str(v.shutdown_why) !== "no_agent" && str(v.shutdown_why) !== "container") r.note = t("health.shutdown_unknown_" + str(v.shutdown_why), { defaultValue: t("health.shutdown_unknown") });
        break;
      }
      case "oom": {
        const n = num(v.kills_24h) ?? 0;
        r.fact = n === 0 ? t("health.oom_none") : t("health.oom_some", { count: n });
        if (n > 0) r.note = oomNote(v, t);
        break;
      }
      case "kernel": {
        const flags = Array.isArray(v.flags) ? (v.flags as string[]) : [];
        r.fact = flags.length === 0 ? t("health.kernel_ok") : t("health.kernel_flags", { flags: flags.map((f) => t("health.flag." + f, { defaultValue: f })).join(", ") });
        break;
      }
      case "clock":
        r.fact = t(v.synchronised ? "health.clock_ok" : "health.clock_off");
        break;
      case "updates": {
        const pending = num(v.pending) ?? 0;
        const security = num(v.security);
        r.fact = pending === 0 ? t("health.updates_none") : t("health.updates_pending", { count: pending });
        if (pending > 0 && security !== undefined) r.fact += t("health.updates_security", { count: security });
        const lists = num(v.lists_age_s);
        if (lists !== undefined) r.note = t("health.updates_lists", { age: ageText(lists, t) });
        break;
      }
      case "reboot_required": {
        if (!v.required) {
          r.fact = t("health.reboot_no");
        } else {
          const since = it.since ? Date.parse(it.since) : NaN;
          r.fact = Number.isFinite(since) ? t("health.reboot_since", { age: ageText((now - since) / 1000, t) }) : t("health.reboot_yes");
        }
        break;
      }
      case "ports": {
        const listening = num(v.listening) ?? 0;
        const fresh = num(v.new) ?? 0;
        const exposed = num(v.exposed) ?? 0;
        r.fact = t("health.ports_listening", { count: listening });
        if (fresh > 0) r.fact += t("health.ports_new", { count: fresh });
        if (exposed > 0) r.fact += t("health.ports_exposed", { count: exposed });
        const notes: string[] = [];
        const local = num(v.loopback) ?? 0;
        if (local > 0) notes.push(t("health.ports_loopback", { count: local }));
        if (v.probe === false && fresh > 0) notes.push(t("health.ports_probe_off"));
        r.note = notes.join(" · ");
        r.section = "ports";
        break;
      }
      case "firewall": {
        r.fact = v.active === true ? t("health.firewall_on") : v.active === false ? t("health.firewall_off") : t("health.firewall_unknown_state");
        const notes: string[] = [];
        const reduced = Array.isArray(v.reduced) ? (v.reduced as string[]) : [];
        reduced.forEach((x) => notes.push(t("health.firewall_reduced_" + x, { defaultValue: x })));
        if (it.since) {
          const at = Date.parse(it.since);
          if (Number.isFinite(at)) notes.push(t("health.firewall_changed", { age: ageText((now - at) / 1000, t) }));
        }
        const files = num(v.files) ?? 0;
        if (files > 0) notes.push(t("health.firewall_files", { count: files }));
        r.note = notes.join(" · ");
        r.section = "ports";
        break;
      }
      case "swap": {
        const total = num(v.total_bytes) ?? 0;
        const used = num(v.used_percent);
        r.fact = total === 0 || used === undefined ? t("health.swap_none") : t("health.swap_used", { percent: format(used, "percent", lang), total: format(total, "bytes", lang) });
        break;
      }
    }
    return r;
  });
}

// linkTarget is where a row's incident link goes.
export function incidentLink(r: Row): string | null {
  return r.state === "attention" && r.incident ? "/incidents/" + r.incident : null;
}
