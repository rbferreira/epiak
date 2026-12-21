// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// What happened to an object, drawn on its charts (spec 043, #112): the shape of the answer, how
// each event is worded, where the cursor finds one, and the person's choice to see them.
import type { TFunction } from "i18next";
import { useCallback, useSyncExternalStore } from "react";
import { get } from "../api/client";

export type EventKind =
  | "incident_opened"
  | "incident_resolved"
  | "maintenance"
  | "action_run"
  | "agent_update"
  | "config_change"
  | "reboot" // spec 087: the machine started again; detail.shutdown says how the last one ended
  | "shutdown" // spec 116: the agent said its machine began to shut down; detail.kind says how
  | "oom_kill" // the kernel stopped a program for lack of memory; detail.process names it when known
  // Spec 081: what a host's containers did; detail.container names the container.
  | "container_image_changed"
  | "container_exited"
  | "container_oom_kill"
  | "container_vanished"
  | "port_opened" // spec 087, part 2: a port began to be listened on; detail has proto, port, process
  | "port_closed"
  | "firewall_disabled" // the firewall's service stopped
  | "firewall_enabled"
  | "firewall_weakened" // rules removed or a file gone; detail.reason says which
  | "firewall_changed";

// ChartEvent is an event with its times in unix seconds.
export interface ChartEvent {
  at: number;
  until: number | null; // the end of a stretch; null for a moment, or a stretch still going on
  kind: EventKind;
  actor: string;
  detail: Record<string, unknown>;
}

interface Wire {
  at: string;
  until?: string | null;
  kind: EventKind;
  actor?: string;
  detail?: Record<string, unknown>;
}

export function fromWire(w: Wire): ChartEvent {
  return {
    at: Date.parse(w.at) / 1000,
    until: w.until ? Date.parse(w.until) / 1000 : null,
    kind: w.kind,
    actor: w.actor ?? "",
    detail: w.detail ?? {},
  };
}

// fetchEvents asks for the events of an object (host:<name> or check:<id>) between two times.
export async function fetchEvents(object: string, from: number, to: number, signal?: AbortSignal): Promise<ChartEvent[]> {
  const q = new URLSearchParams({ object, from: new Date(from * 1000).toISOString(), to: new Date(to * 1000).toISOString() });
  return (await get<Wire[]>("/chart-events?" + q, { signal })).map(fromWire);
}

// markToken is the token a mark is drawn in: red for an incident that opened and green for one
// that closed, because only those say something is or was wrong; the rest are the muted gray.
export function markToken(kind: EventKind): string {
  switch (kind) {
    case "incident_opened":
      return "--state-down";
    case "incident_resolved":
      return "--state-up";
    case "maintenance":
      return "--state-maintenance";
    default:
      return "--muted";
  }
}

// nearest finds the event under the cursor at time t: a moment within tol seconds (the closest
// one), else a stretch that holds t.
export function nearest(events: ChartEvent[], t: number, tol: number, rangeEnd: number): number {
  let best = -1;
  let bestD = Infinity;
  events.forEach((e, i) => {
    if (e.kind === "maintenance") return;
    const d = Math.abs(e.at - t);
    if (d <= tol && d < bestD) {
      best = i;
      bestD = d;
    }
  });
  if (best >= 0) return best;
  return events.findIndex((e) => e.kind === "maintenance" && t >= e.at && t <= (e.until ?? rangeEnd));
}

// eventText words an event in the reader's language; `when` writes a time of the chart's zone.
export function eventText(e: ChartEvent, t: TFunction, when: (sec: number) => string): string {
  const d = e.detail;
  const s = (k: string) => (typeof d[k] === "string" ? (d[k] as string) : "");
  switch (e.kind) {
    case "incident_opened":
      return t("chart.event.incident_opened", { id: String(d.id ?? ""), severity: t("severity." + s("severity"), { defaultValue: s("severity") }) });
    case "incident_resolved":
      return s("resolution") && s("resolution") !== "recovered"
        ? t("chart.event.incident_resolved_by", { id: String(d.id ?? ""), resolution: t("resolution." + s("resolution"), { defaultValue: s("resolution") }) })
        : t("chart.event.incident_resolved", { id: String(d.id ?? "") });
    case "maintenance":
      return e.until
        ? t("chart.event.maintenance", { from: when(e.at), to: when(e.until) })
        : t("chart.event.maintenance_open", { from: when(e.at) });
    case "action_run":
      return t("chart.event.action_run", { action: s("action"), who: e.actor, state: t("run." + s("state"), { defaultValue: s("state") }) });
    case "agent_update":
      return t("chart.event.agent_update", { from: s("from"), to: s("to"), state: t("chart.event.update." + s("state"), { defaultValue: s("state") }) });
    case "reboot":
      return t("chart.event.reboot_" + (["clean", "unclean"].includes(s("shutdown")) ? s("shutdown") : "unknown"));
    case "shutdown":
      return t("chart.event.shutdown_" + (["reboot", "poweroff", "halt", "kexec"].includes(s("kind")) ? s("kind") : "unknown"));
    case "oom_kill":
      return s("process") ? t("chart.event.oom_kill_process", { process: s("process") }) : t("chart.event.oom_kill");
    case "container_image_changed":
    case "container_exited":
    case "container_oom_kill":
    case "container_vanished":
      return t("chart.event." + e.kind, { container: s("container") });
    case "port_opened":
      return s("process")
        ? t("chart.event.port_opened_process", { port: `${s("proto")}/${s("port")}`, process: s("process") })
        : t("chart.event.port_opened", { port: `${s("proto")}/${s("port")}` });
    case "port_closed":
      return t("chart.event.port_closed", { port: `${s("proto")}/${s("port")}` });
    case "firewall_disabled":
    case "firewall_enabled":
    case "firewall_changed":
      return t("chart.event." + e.kind);
    case "firewall_weakened":
      return t("chart.event.firewall_weakened_" + (["rules_removed", "file_gone"].includes(s("reason")) ? s("reason") : "rules_removed"));
    case "config_change":
      return t("chart.event.config_change", {
        what: t("chart.event.config." + s("action").replace(/\./g, "_"), { defaultValue: s("action") }),
        who: e.actor,
      });
  }
}

// The choice to see events is the person's, shared by every chart and kept in the browser.
const KEY = "epiak.chart.events";
const listeners = new Set<() => void>();

function read(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

function subscribe(fn: () => void): () => void {
  listeners.add(fn);
  window.addEventListener("storage", fn);
  return () => {
    listeners.delete(fn);
    window.removeEventListener("storage", fn);
  };
}

export function useEventsPref(): [boolean, (on: boolean) => void] {
  const on = useSyncExternalStore(subscribe, read, () => false);
  const set = useCallback((v: boolean) => {
    try {
      localStorage.setItem(KEY, v ? "1" : "0");
    } catch {
      // Without storage the choice lasts only until the page is left.
    }
    listeners.forEach((fn) => fn());
  }, []);
  return [on, set];
}
