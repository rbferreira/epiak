// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Words of a plan card (spec 114): every heading, field label, formatted value and end reason is
// written by Epiak from its own catalogs, never from the agent's prose.
import i18next from "i18next";
import type { PlanChange, PlanDetail, PlanItem } from "../api/plans";

export type Translate = (key: string, opts?: Record<string, unknown>) => string;

const defaultT: Translate = (key, opts) => i18next.t(key, opts);

// The actions used most, mapped to their catalog key (with _zero, _one and _other forms).
export const ACTION_KEYS: Readonly<Record<string, string>> = {
  accept_rewrites: "plan.action.accept_rewrites",
  "POST /knowledge/{id}/rewrite": "plan.action.knowledge_rewrite",
  "PATCH /checks/{id}": "plan.action.check_update",
  "PATCH /hosts/{name}": "plan.action.host_update",
  "POST /maintenance": "plan.action.maintenance_create",
  "PATCH /maintenance/{id}": "plan.action.maintenance_update",
  "POST /incidents/{id}/ack": "plan.action.incident_ack",
  "PUT /thresholds/{id}/hosts/{name}": "plan.action.threshold_override",
  "POST /channels": "plan.action.channel_create",
  "POST /knowledge": "plan.action.knowledge_create",
  "POST /users": "plan.action.user_create",
  "PUT /label-colors": "plan.action.label_color_set",
  "PATCH /panels/{id}": "plan.action.panel_update",
  "PATCH /status-pages/{id}": "plan.action.status_page_update",
  "PATCH /settings": "plan.action.settings_update",
  "PATCH /hosts/{name}/containers/{container}": "plan.action.container_update",
  "POST /bulk": "plan.action.bulk",
  "DELETE /hosts/{name}": "plan.action.host_delete",
  "DELETE /checks/{id}": "plan.action.check_delete",
  "DELETE /knowledge/{id}": "plan.action.knowledge_discard",
  "POST /knowledge/{id}/archive": "plan.action.knowledge_archive",
};

const METHOD_KEYS: Readonly<Record<string, string>> = {
  DELETE: "plan.action.method.DELETE",
  PATCH: "plan.action.method.PATCH",
  PUT: "plan.action.method.PUT",
  POST: "plan.action.method.POST",
  GET: "plan.action.method.GET",
};

export interface PlanTitle {
  text: string;
  address: string | null;
  known: boolean;
}

// planTitle returns the heading Epiak writes for an action and a count. Unknown actions fall back
// to a plain sentence built from the HTTP method, with the action's address shown under it.
export function planTitle(action: string, count: number, t: Translate = defaultT): PlanTitle {
  const knownKey = ACTION_KEYS[action];
  if (knownKey) {
    return { text: t(knownKey, { count }), address: null, known: true };
  }
  const space = action.indexOf(" ");
  const method = space > 0 ? action.slice(0, space).toUpperCase() : "";
  const address = space > 0 ? action.slice(space + 1).trim() : action.trim();
  const methodKey = METHOD_KEYS[method] ?? "plan.action.method.other";
  return {
    text: t(methodKey, { count }),
    address: address || action,
    known: false,
  };
}

// The fields of checks, hosts, maintenance, thresholds, knowledge, channels, users and panels
// that have plain names in the catalogs (`plan.field.<field>`).
export const KNOWN_FIELDS: ReadonlySet<string> = new Set([
  // Epibot's notebook and its learning mode
  "guidance",
  "hour",
  "max_tokens",
  "pinned",
  "subject",
  "text",
  "weekday",
  // Checks
  "interval_s",
  "timeout_s",
  "confirm_s",
  "recover_s",
  "severity",
  "enabled",
  "flapping",
  "micro_outages",
  "reminders",
  "vantages",
  "vantage_rule",
  // Hosts
  "name",
  "address",
  "labels",
  "depends_on",
  "host_check",
  "ping",
  "package",
  "disabled",
  "stopped_normal",
  // Maintenance
  "object",
  "kind",
  "active",
  "starts_at",
  "ends_at",
  "duration_s",
  "note",
  // Thresholds
  "value",
  "for_s",
  "margin",
  // Knowledge
  "type",
  "title",
  "body",
  "subjects",
  "fix",
  "symptom",
  "cause",
  "steps",
  "summary",
  "status",
  // Channels
  "url",
  "chat_id",
  "secret",
  "quiet_hours",
  // Users
  "username",
  "password",
  "role",
  "language",
  "utc",
  // Panels, containers, labels, common arguments
  "content",
  "expected",
  "color",
  "key",
  "host",
  "port",
  "private_key",
  "rewrite",
  "id",
  // The rest, as the catalogue of actions has them
  "accepted",
  "acknowledge_unofficial",
  "action",
  "agent",
  "agent_auto_update",
  "agent_url",
  "approved_hosts",
  "auth",
  "backup_dir",
  "backup_enabled",
  "backup_frequency",
  "backup_keep",
  "base_url",
  "blip_count",
  "blip_severity",
  "blip_window_s",
  "chart",
  "charts",
  "check_retry_s",
  "checkup",
  "cidr",
  "container",
  "created_at",
  "cron",
  "default_series_limit",
  "diagnostic",
  "dry_run",
  "entries",
  "entry",
  "escalation_count",
  "escalation_window_s",
  "expires_at",
  "expr",
  "extra_ports",
  "feature",
  "fields",
  "filter",
  "flap_changes",
  "flap_quiet_s",
  "flap_window_s",
  "from",
  "heartbeat_enabled",
  "heartbeat_interval_s",
  "heartbeat_url",
  "history_retention_days",
  "hosts",
  "http_cap_mib",
  "ids",
  "incident",
  "incidents",
  "knowledge_draft_threshold_s",
  "label",
  "local_start",
  "mcp_enabled",
  "memory_mib",
  "minutes",
  "mode",
  "model",
  "month_day",
  "month_week",
  "month_weekday",
  "monthly_tokens",
  "objects",
  "of",
  "open",
  "oui_enabled",
  "pace",
  "param",
  "params",
  "parts",
  "passive_enabled",
  "period",
  "policy",
  "port_list",
  "ports",
  "ports_probe",
  "position",
  "proto",
  "public_url",
  "query_concurrency",
  "query_max_samples",
  "query_timeout_s",
  "range_id",
  "raw_metrics",
  "raw_retention_days",
  "regenerate_secret",
  "reminder_critical_s",
  "reminder_high_s",
  "remote_write_enabled",
  "remote_write_series_cap",
  "report",
  "restore_default",
  "revoke_only",
  "rotate",
  "rules",
  "s3",
  "scan_from",
  "schedule_enabled",
  "schedules",
  "scope",
  "search",
  "security",
  "seen",
  "self_profile",
  "send",
  "series_limit",
  "settings",
  "sftp",
  "sid",
  "state",
  "target",
  "telegram_ack_linked_only",
  "templates",
  "times",
  "timezone",
  "tls",
  "tls_ca_pem",
  "tls_fingerprint",
  "to",
  "token",
  "token_id",
  "topic",
  "total_retention_days",
  "unit",
  "user",
  "vantage_hosts",
  "vendor",
  "verdict",
  "version",
  "watched",
  "weekdays",
  "with",
]);

// The fields of an entry of the knowledge base, by its type (internal/knowledge, fieldsOf).
const KNOWLEDGE_FIELDS: ReadonlySet<string> = new Set(["symptom", "cause", "fix", "when", "steps", "url", "workaround", "until", "summary", "impact", "follow_ups"]);

export interface FieldLabel {
  label: string;
  mono: boolean;
}

// fieldName turns a raw API field name into its catalog label. Fields without a key are returned
// verbatim with mono=true so the card draws them in monospace.
export function fieldName(field: string, t: Translate = defaultT): FieldLabel {
  if (KNOWN_FIELDS.has(field)) {
    return { label: t("plan.field." + field), mono: false };
  }
  if (field.startsWith("fields.") && KNOWLEDGE_FIELDS.has(field.slice(7))) {
    return { label: t("knowledge.field." + field.slice(7)), mono: false }; // as its own screen calls it
  }
  return { label: field, mono: true };
}

// formatSeconds writes seconds in MESSAGES.md's duration form: the two largest units, each with a
// space before its symbol ("45 s", "5 min", "1 h 19 min", "2 d 3 h").
export function formatSeconds(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return String(seconds);
  if (seconds === 0) return "0 s";
  if (seconds < 60) {
    const clean = Number.isInteger(seconds) ? seconds : Number(seconds.toFixed(2));
    return `${clean} s`;
  }
  let rem = Math.round(seconds);
  const parts: string[] = [];
  for (const [unit, size] of [
    ["d", 86400],
    ["h", 3600],
    ["min", 60],
    ["s", 1],
  ] as const) {
    if (rem >= size) {
      parts.push(`${Math.floor(rem / size)} ${unit}`);
      rem %= size;
      if (parts.length === 2) break;
    }
  }
  return parts.join(" ");
}

export interface FormattedValue {
  text: string;
  block: boolean;
  mono: boolean;
  empty: boolean;
}

const LONG_TEXT_LIMIT = 60;

// isFlatTextMap matches a plain object whose every value is a string (e.g. labels {"tier": "core"}).
export function isFlatTextMap(value: unknown): value is Record<string, string> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return false;
  return Object.values(value as Record<string, unknown>).every((v) => typeof v === "string");
}

// formatFlatTextMap writes a flat string map as "key = value, key2 = value2", sorted by key.
export function formatFlatTextMap(map: Record<string, string>): string {
  return Object.entries(map)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([k, v]) => `${k} = ${v}`)
    .join(", ");
}

export interface MapDiffPart {
  kind: "added" | "removed";
  key: string;
  value: string;
}

// diffFlatTextMaps returns only the keys that differ between two flat string maps (added "+ k = v",
// removed "− k = v"), or null when the values are not flat string maps.
export function diffFlatTextMaps(before: unknown, after: unknown): MapDiffPart[] | null {
  const bMap = before === null || before === undefined ? {} : isFlatTextMap(before) ? before : null;
  const aMap = after === null || after === undefined ? {} : isFlatTextMap(after) ? after : null;
  if (!bMap || !aMap) return null;
  // Require at least one side to be an actual object so null -> null is not treated as a map diff.
  if (!isFlatTextMap(before) && !isFlatTextMap(after)) return null;
  const keys = Array.from(new Set([...Object.keys(bMap), ...Object.keys(aMap)])).sort((a, b) => a.localeCompare(b));
  const parts: MapDiffPart[] = [];
  for (const key of keys) {
    const hasBefore = Object.prototype.hasOwnProperty.call(bMap, key);
    const hasAfter = Object.prototype.hasOwnProperty.call(aMap, key);
    const bv = bMap[key];
    const av = aMap[key];
    if (hasBefore && !hasAfter && bv !== undefined) {
      parts.push({ kind: "removed", key, value: bv });
    } else if (!hasBefore && hasAfter && av !== undefined) {
      parts.push({ kind: "added", key, value: av });
    } else if (hasBefore && hasAfter && bv !== av && bv !== undefined && av !== undefined) {
      parts.push({ kind: "removed", key, value: bv });
      parts.push({ kind: "added", key, value: av });
    }
  }
  return parts;
}

export function formatMapDiff(parts: readonly MapDiffPart[]): string {
  if (parts.length === 0) return "—";
  return parts.map((p) => `${p.kind === "added" ? "+" : "−"} ${p.key} = ${p.value}`).join(", ");
}

// isLongValue says when a change's values stack (before above after) instead of sitting side by
// side: multi-line or long text, or non-flat structured objects.
export function isLongValue(value: unknown): boolean {
  if (typeof value === "string") return value.includes("\n") || value.length > LONG_TEXT_LIMIT;
  if (Array.isArray(value)) return value.some((v) => v !== null && typeof v === "object");
  if (isFlatTextMap(value)) return Object.values(value).some((v) => v.includes("\n"));
  return value !== null && typeof value === "object";
}

// formatValue formats an argument or change value for display: booleans as yes/no, *_s numbers as
// durations, primitive lists joined with commas, flat text maps as "k = v", other objects as small
// indented text.
export function formatValue(field: string, value: unknown, t: Translate = defaultT): FormattedValue {
  if (value === null || value === undefined || value === "") {
    return { text: "—", block: false, mono: false, empty: true };
  }
  if (typeof value === "boolean") {
    return { text: t(value ? "plan.bool.yes" : "plan.bool.no"), block: false, mono: false, empty: false };
  }
  if (typeof value === "number") {
    if (field.endsWith("_s") && Number.isFinite(value) && value >= 0) {
      return { text: formatSeconds(value), block: false, mono: true, empty: false };
    }
    return { text: String(value), block: false, mono: true, empty: false };
  }
  if (typeof value === "string") {
    return { text: value, block: value.includes("\n") || value.length > LONG_TEXT_LIMIT, mono: false, empty: false };
  }
  if (Array.isArray(value)) {
    if (value.length === 0) return { text: "—", block: false, mono: false, empty: true };
    const primitive = value.every((v) => v === null || (typeof v !== "object" && typeof v !== "function"));
    if (primitive) {
      const joined = value
        .map((v) => (typeof v === "boolean" ? t(v ? "plan.bool.yes" : "plan.bool.no") : v === null ? "—" : String(v)))
        .join(", ");
      return { text: joined, block: joined.length > LONG_TEXT_LIMIT, mono: false, empty: false };
    }
    return { text: JSON.stringify(value, null, 2), block: true, mono: true, empty: false };
  }
  if (typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>);
    if (entries.length === 0) return { text: "—", block: false, mono: false, empty: true };
    if (isFlatTextMap(value)) {
      return {
        text: formatFlatTextMap(value),
        block: Object.values(value).some((v) => v.includes("\n")),
        mono: false,
        empty: false,
      };
    }
    return { text: JSON.stringify(value, null, 2), block: true, mono: true, empty: false };
  }
  return { text: String(value), block: false, mono: false, empty: false };
}

// isCreateAction identifies POST creation routes (where before is always null because the object
// does not exist yet).
export function isCreateAction(action: string): boolean {
  if (!action.startsWith("POST ")) return false;
  if (action.includes("{")) return false;
  if (action === "POST /bulk") return false;
  if (action.endsWith("/update") || action.endsWith("/test") || action.endsWith("/rescan")) return false;
  return true;
}

// extraArgs returns every argument in item.args that is not already listed in item.changes, so
// nothing that will run is ever hidden.
export function extraArgs(args: Record<string, unknown> | undefined, changes: readonly PlanChange[]): [string, unknown][] {
  if (!args) return [];
  const shown = new Set(changes.map((c) => c.field));
  return Object.entries(args).filter(([k, v]) => !shown.has(k) && v !== undefined);
}

// deepEqual compares JSON-shaped values regardless of object key order.
export function deepEqual(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) return true;
  if (a === null || b === null || typeof a !== "object" || typeof b !== "object") return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length) return false;
    return a.every((v, i) => deepEqual(v, b[i]));
  }
  const ao = a as Record<string, unknown>;
  const bo = b as Record<string, unknown>;
  const ak = Object.keys(ao);
  const bk = Object.keys(bo);
  if (ak.length !== bk.length) return false;
  return ak.every((k) => Object.prototype.hasOwnProperty.call(bo, k) && deepEqual(ao[k], bo[k]));
}

export interface CommonChange {
  field: string;
  after: unknown;
  sameBefore: boolean;
  before?: unknown;
}

export interface ItemBefore {
  field: string;
  before: unknown;
}

export interface ItemOwn {
  n: number;
  changes: PlanChange[];
  befores: ItemBefore[];
  args: [string, unknown][];
}

export interface SplitCommon {
  common: {
    changes: CommonChange[];
    args: [string, unknown][];
  };
  byItem: Map<number, ItemOwn>;
}

// splitCommon factors out what every choosable item shares (when there are two or more): changes
// with equal field and after across all items, and extra arguments equal across all items. Every
// entry of every item's args and changes lives either in common or in that item's own entry.
export function splitCommon(items: readonly PlanItem[]): SplitCommon {
  const byItem = new Map<number, ItemOwn>();
  if (items.length < 2) {
    for (const it of items) {
      const changes = it.changes ?? [];
      byItem.set(it.n, { n: it.n, changes, befores: [], args: extraArgs(it.args, changes) });
    }
    return { common: { changes: [], args: [] }, byItem };
  }

  const first = items[0];
  if (!first) return { common: { changes: [], args: [] }, byItem };

  const changeMaps = items.map((it) => {
    const m = new Map<string, PlanChange>();
    for (const c of it.changes ?? []) m.set(c.field, c);
    return m;
  });

  const commonChanges: CommonChange[] = [];
  const commonChangeFields = new Set<string>();
  const diffBeforeFields = new Set<string>();

  for (const c of first.changes ?? []) {
    if (commonChangeFields.has(c.field)) continue;
    const allMatchAfter = changeMaps.every((m) => {
      const other = m.get(c.field);
      return other !== undefined && deepEqual(other.after, c.after);
    });
    if (!allMatchAfter) continue;
    const allMatchBefore = changeMaps.every((m) => {
      const other = m.get(c.field);
      return other !== undefined && deepEqual(other.before, c.before);
    });
    commonChangeFields.add(c.field);
    if (allMatchBefore) {
      commonChanges.push({ field: c.field, after: c.after, sameBefore: true, before: c.before });
    } else {
      diffBeforeFields.add(c.field);
      commonChanges.push({ field: c.field, after: c.after, sameBefore: false });
    }
  }

  const extraLists = items.map((it) => extraArgs(it.args, it.changes ?? []));
  const extraMaps = extraLists.map((list) => new Map<string, unknown>(list));
  const firstExtra = extraLists[0] ?? [];

  const commonArgs: [string, unknown][] = [];
  const commonArgKeys = new Set<string>();
  for (const [k, v] of firstExtra) {
    if (commonArgKeys.has(k)) continue;
    if (extraMaps.every((m) => m.has(k) && deepEqual(m.get(k), v))) {
      commonArgKeys.add(k);
      commonArgs.push([k, v]);
    }
  }

  items.forEach((it, idx) => {
    const changes = (it.changes ?? []).filter((c) => !commonChangeFields.has(c.field));
    const befores: ItemBefore[] = [];
    for (const c of it.changes ?? []) {
      if (diffBeforeFields.has(c.field)) befores.push({ field: c.field, before: c.before });
    }
    const args = (extraLists[idx] ?? []).filter(([k]) => !commonArgKeys.has(k));
    byItem.set(it.n, { n: it.n, changes, befores, args });
  });

  return { common: { changes: commonChanges, args: commonArgs }, byItem };
}

// detailText turns an item or plan detail code and its parameters into a sentence.
export function detailText(detail: PlanDetail | null | undefined, t: Translate = defaultT): string {
  if (!detail?.code) return "";
  const p = detail.params ?? {};
  switch (detail.code) {
    case "changed":
      return t("plan.detail.changed");
    case "gone":
      return t("plan.detail.gone");
    case "refused": {
      if (p.message) return t("plan.detail.refused_says", { message: p.message }); // Epiak's own sentence
      return t("plan.detail.refused"); // the code and the status are for the log, not for the person
    }
    case "call_failed":
      return p.error ? t("plan.detail.call_failed_with", { error: p.error }) : t("plan.detail.call_failed");
    case "read_failed":
      return p.error ? t("plan.detail.read_failed_with", { error: p.error }) : t("plan.detail.read_failed");
    case "rewritten_not_confirmed":
      return t("plan.detail.rewritten_not_confirmed");
    case "missing_field": {
      const name = p.field ? fieldName(p.field, t).label : "";
      return name ? t("plan.detail.missing_field", { field: name }) : t("plan.detail.missing_field_generic");
    }
    case "stopped_by":
      return p.person ? t("plan.detail.stopped_by", { person: p.person }) : t("plan.detail.stopped_by_generic");
    case "person_gone":
      return t("plan.detail.person_gone");
    case "person_disabled":
      return p.person ? t("plan.detail.person_disabled", { person: p.person }) : t("plan.detail.person_disabled_generic");
    case "role_lowered":
      return p.person ? t("plan.detail.role_lowered", { person: p.person }) : t("plan.detail.role_lowered_generic");
    case "store_failed":
      return t("plan.detail.store_failed");
    case "undone":
      return t("plan.detail.undone");
    case "restarted":
      return t("plan.detail.restarted");
    default:
      return ""; // a code this screen does not know yet is not shown: the item's mark already says how it ended
  }
}

// itemName is an item as its line calls it: its name, else its number among others; alone and without
// a name (the settings), nothing, since the heading says it.
export function itemName(item: PlanItem, total: number): string {
  return item.name || (total > 1 ? `#${item.n}` : "");
}

// itemLink returns the in-app address of the object an item acts on, when Epiak has a screen for
// it (for example a knowledge note that lacks a required field).
export function itemLink(action: string, args: Record<string, unknown> | undefined): string | null {
  if (!args) return null;
  if ((action === "accept_rewrites" || action.includes("/knowledge/{id}")) && args.id != null) {
    return `/knowledge/${encodeURIComponent(String(args.id))}`;
  }
  if (action.includes("/hosts/{name}/containers/{container}") && args.name && args.container) {
    return `/hosts/${encodeURIComponent(String(args.name))}/containers/${encodeURIComponent(String(args.container))}`;
  }
  if (action.includes("/hosts/{name}") && args.name) {
    return `/hosts/${encodeURIComponent(String(args.name))}`;
  }
  if (action.includes("/checks/{id}") && args.id != null) {
    return `/checks/${encodeURIComponent(String(args.id))}`;
  }
  if (action.includes("/incidents/{id}") && args.id != null) {
    return `/incidents/${encodeURIComponent(String(args.id))}`;
  }
  return null;
}

// madeEntries extracts one-time secret values created by an item so they can be shown in a copy box.
export function madeEntries(made: unknown): { key: string | null; value: string }[] {
  if (typeof made === "string") {
    return made.length > 0 ? [{ key: null, value: made }] : [];
  }
  if (made && typeof made === "object" && !Array.isArray(made)) {
    const out: { key: string | null; value: string }[] = [];
    for (const [k, v] of Object.entries(made as Record<string, unknown>)) {
      if (typeof v === "string" && v.length > 0) out.push({ key: k, value: v });
    }
    return out;
  }
  return [];
}
