// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The ports and firewall block of a host's page (spec 087, part 2): what the server says, worded for
// the reader. Reachability is what the server observed with one connection, never inferred; UDP
// cannot be proven that way and never raises an alert, and the words say so. Colour belongs to the
// ports that need someone, which is decided by the server (`exposed`), not here.
import type { TFunction } from "i18next";
import { ageText } from "./hostHealthModel";

export interface PortListener {
  proto: string;
  addr: string;
  port: number;
  scope: "loopback" | "any" | "specific";
  process?: string;
  ephemeral?: boolean;
  first_seen: string;
  last_seen: string;
  reachable: "untested" | "yes" | "no" | "unknown";
  reachable_at?: string;
  accepted: boolean;
  new: boolean;
  exposed: boolean;
  baseline?: boolean;
  docker?: boolean;
  container?: string;
  gone_at?: string; // missing from the host's reports since then; kept a day in case it comes back
}

export interface FirewallView {
  report: { services: { name: string; state: string; enabled?: boolean }[]; files: { path: string; hash: string; rules: number }[] };
  received_at: string;
  active: boolean | null;
  protected_once: boolean;
  changed_at?: string;
  reduced: string[];
}

export interface PortsAnswer {
  probe: boolean;
  has_report: boolean;
  received_at?: string;
  listeners: PortListener[];
  firewall: FirewallView | null;
}

export type PortState = "exposed" | "new" | "disabled" | "plain" | "local";

// PortRow is one port as the screen draws it: every address it is bound on is one row.
export interface PortRow {
  id: string;
  proto: string;
  port: number;
  name: string; // tcp/80
  where: string; // all addresses, this machine only, or the address
  owner: string; // the program, or why not
  docker: string; // that Docker publishes it, which skips the host's firewall
  container: string; // the container's name, when the container list names it
  seen: string;
  reach: string;
  state: PortState;
  // disabled: an operator switched it off (the server's "accepted"): no alert, never connected to,
  // for good. Every row can be switched off and on, one only this machine reaches too (#418).
  disabled: boolean;
  action: "disable" | "enable";
  gone: boolean; // not listening any more; kept in the list for a day in case it comes back
}

const order: Record<PortState, number> = { exposed: 0, new: 1, plain: 2, disabled: 3, local: 4 };

// portRows merges the sockets of one protocol and port (0.0.0.0 and ::) into a row and puts what
// needs someone first, then what is new, then the rest, and what only this machine can reach last.
export function portRows(a: PortsAnswer, t: TFunction, now: number): PortRow[] {
  const groups = new Map<string, PortListener[]>();
  for (const l of a.listeners) {
    const k = `${l.proto}/${l.port}`;
    groups.set(k, [...(groups.get(k) ?? []), l]);
  }
  const out: PortRow[] = [];
  for (const [name, ls] of groups) {
    const first = ls[0];
    if (!first) continue;
    const local = ls.every((l) => l.scope === "loopback");
    const open = ls.filter((l) => l.scope !== "loopback");
    const any = ls.some((l) => l.exposed);
    const fresh = ls.some((l) => l.new);
    const accepted = ls.some((l) => l.accepted);
    const state: PortState = local ? "local" : any ? "exposed" : fresh ? "new" : accepted ? "disabled" : "plain";
    const ephemeral = ls.every((l) => l.ephemeral);
    const process = ls.map((l) => l.process).find((p) => p) ?? "";
    const oldest = Math.min(...ls.map((l) => Date.parse(l.first_seen)));
    // The best the server observed of any address of the port: each address has its own answer.
    const reachable = (["yes", "no", "untested"] as const).find((r) => open.some((l) => l.reachable === r)) ?? "unknown";
    const gone = ls.every((l) => l.gone_at);
    const goneFor = Math.min(...ls.map((l) => Date.parse(l.gone_at ?? "")));
    let where: string;
    if (local) where = t("ports.where_loopback");
    else if (open.some((l) => l.scope === "any")) where = t("ports.where_any");
    else where = [...new Set(open.map((l) => l.addr))].join(", ");
    let reach: string;
    if (local) reach = t("ports.reach_local");
    else if (accepted) reach = t("ports.reach_disabled");
    else if (first.proto === "udp") reach = t("ports.reach_udp");
    else if (ephemeral) reach = t("ports.reach_ephemeral");
    else if (reachable === "yes") reach = t("ports.reach_yes");
    else if (reachable === "no") reach = t("ports.reach_no");
    else if (!a.probe) reach = t("ports.reach_off");
    else if (reachable === "unknown") reach = t("ports.reach_other_address");
    else reach = t("ports.reach_untested");
    const seenFor = Number.isFinite(oldest) ? ageText((now - oldest) / 1000, t) : "";
    out.push({
      id: name,
      proto: first.proto,
      port: first.port,
      name,
      where,
      owner: process ? process : t("ports.owner_unknown"),
      docker: ls.some((l) => l.docker) ? t("ports.docker") : "",
      container: ls.map((l) => l.container).find((c) => c) ?? "",
      seen:
        gone && Number.isFinite(goneFor)
          ? t("ports.seen_gone", { age: ageText((now - goneFor) / 1000, t) })
          : fresh
            ? t("ports.seen_new", { age: seenFor })
            : seenFor
              ? t("ports.seen", { age: seenFor })
              : "",
      reach,
      state,
      disabled: accepted,
      action: accepted ? "enable" : "disable",
      gone,
    });
  }
  return out.sort((x, y) => order[x.state] - order[y.state] || x.proto.localeCompare(y.proto) || x.port - y.port);
}

// summary is the line over the list: how many ports other machines can try, how many are new.
export function summary(a: PortsAnswer, t: TFunction): string {
  // A port that stopped listening is in the list, but nobody can try it now: it is not counted.
  const rows = portRows(a, t, 0).filter((r) => !r.gone);
  const open = rows.filter((r) => r.state !== "local");
  const parts = [t("ports.summary_open", { count: open.length })];
  const fresh = rows.filter((r) => r.state === "new" || r.state === "exposed").length;
  if (fresh > 0) parts.push(t("ports.summary_new", { count: fresh }));
  const local = rows.length - open.length;
  if (local > 0) parts.push(t("ports.summary_local", { count: local }));
  return parts.join(" · ");
}

// firewallText words the firewall in two parts: its state and what is known of its files.
export function firewallText(f: FirewallView | null, t: TFunction, now: number): { state: string; notes: string[] } {
  if (!f) return { state: t("ports.firewall_none"), notes: [] };
  const names = f.report.services.map((s) => s.name).join(", ");
  const state =
    f.active === true
      ? t("ports.firewall_active", { services: names })
      : f.active === false
        ? t("ports.firewall_stopped", { services: names })
        : t("ports.firewall_unknown");
  const notes: string[] = f.reduced.map((r) => t("ports.firewall_reduced_" + r, { defaultValue: r }));
  if (f.changed_at) {
    const at = Date.parse(f.changed_at);
    if (Number.isFinite(at)) notes.push(t("ports.firewall_changed", { age: ageText((now - at) / 1000, t) }));
  }
  if (f.report.files.length > 0) notes.push(t("ports.firewall_files", { count: f.report.files.length }));
  return { state, notes };
}
