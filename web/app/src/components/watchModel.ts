// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Spec 090: watching the fix. A condition on stored data is checked every minute, without any
// model; it records whether the fix held and never closes the incident.

export interface Condition {
  kind: "metric_below" | "metric_above" | "check_passes" | string;
  target: string;
  target_name: string;
  value: number | null;
  unit: string;
  minutes: number | null;
  times: number | null;
  interval_s: number | null;
  // In the reader's language, from the server (spec 099): what it measures, a noun phrase; the
  // clause of its good side; whether it counts events, so its value is not quoted.
  measure?: string;
  clause?: string;
  event?: boolean;
}

export interface Watch extends Condition {
  id: number;
  incident_id: number;
  state: "proposed" | "watching" | "held" | "broken" | "expired" | "stopped";
  source: "rule" | "person" | "model";
  model: string | null;
  note: string | null;
  started_by: string | null;
  started_at: string;
  held_s: number;
  passes: number;
  needed_s: number;
  last_data_at: string | null;
  fresh: boolean;
  ended_at: string | null;
  last_value: number | null;
  text: string;
}

export interface WatchView {
  current: Watch | null;
  proposal: Watch | null;
  default: Condition | null;
  targets: Condition[];
  allowed: boolean;
}

export const MIN_MINUTES = 5;
export const MAX_MINUTES = 1440;
export const MIN_TIMES = 3;
export const MAX_TIMES = 1000;
export const MAX_NOTE = 500;

const round = (v: number) => String(Math.round(v * 100) / 100);

// formatValue writes a value with its threshold's unit, as the server does: "83%", "1.5 GiB".
export function formatValue(v: number | null, unit: string): string {
  if (v === null || !Number.isFinite(v)) return "";
  switch (unit) {
    case "percent":
      return round(v) + "%";
    case "ratio":
      return round(v * 100) + "%";
    case "seconds":
      return Math.abs(v) < 1 ? round(v * 1000) + " ms" : round(v) + " s";
    case "bytes": {
      const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
      let x = v;
      let k = 0;
      while (Math.abs(x) >= 1024 && k < units.length - 1) {
        x /= 1024;
        k++;
      }
      return round(x) + " " + units[k];
    }
    case "":
    case "count":
      return round(v);
  }
  return round(v) + " " + unit;
}

// unitLabel is the unit alone, as formatValue writes it after a number: "%", "s", "GiB"; nothing for a count.
export function unitLabel(unit: string): string {
  switch (unit) {
    case "percent":
    case "ratio":
      return "%";
    case "seconds":
      return "s";
    case "bytes":
      return "B";
    case "":
    case "count":
      return "";
  }
  return unit;
}

export const isMetric = (c: Condition) => c.kind === "metric_below" || c.kind === "metric_above";

type T = (key: string, opts?: Record<string, unknown>) => string;

// what says the condition as a clause: "o uso de disco de / no host nas1 ficar abaixo de 83%", as
// the server words it in the reader's language; composed here only for an old event without it.
export function what(t: T, c: Condition): string {
  if (c.clause) return c.clause;
  if (c.kind === "check_passes") return t("watch.what_check", { name: c.target_name, times: c.times ?? 0 });
  const key = c.kind === "metric_above" ? "watch.what_above" : "watch.what_below";
  return t(key, { name: c.target_name, value: formatValue(c.value, c.unit) });
}

// progress is how far a watch got: minutes for a metric, passes for a check.
export function progress(w: Watch): { done: number; of: number; unit: "min" | "passes" } {
  if (w.kind === "check_passes") return { done: Math.min(w.passes, w.times ?? 0), of: w.times ?? 0, unit: "passes" };
  const of = w.minutes ?? 0;
  return { done: Math.min(Math.floor(w.held_s / 60), of), of, unit: "min" };
}

// Form is what a person edits to start or change a watch.
export interface Form {
  target: string;
  value: string;
  minutes: string;
  times: string;
  note: string;
}

// formFor starts the form from the current watch when it watches the same target, else from the
// target's rule.
export function formFor(target: Condition, current: Watch | null): Form {
  const from = current && current.target === target.target && current.state === "watching" ? current : target;
  return {
    target: target.target,
    value: from.value === null ? "" : String(from.value),
    minutes: from.minutes === null ? "" : String(from.minutes),
    times: from.times === null ? "" : String(from.times),
    note: current?.note ?? "",
  };
}

// formTarget is the target the open form is for, or null when no form is open or its target went
// away meanwhile (a threshold removed, a check disabled): the form then counts as closed, so the
// panel's own buttons come back instead of nothing being shown.
export function formTarget(f: Form | null, targets: Condition[]): Condition | null {
  return f ? (targets.find((c) => c.target === f.target) ?? null) : null;
}

// formErrors are the fields a person must fix before sending, as catalog keys; the server checks
// the same, and the side of the threshold too.
export function formErrors(f: Form, target: Condition): Partial<Record<keyof Form, string>> {
  const out: Partial<Record<keyof Form, string>> = {};
  if (isMetric(target)) {
    if (f.value.trim() === "" || !Number.isFinite(Number(f.value))) out.value = "watch.form.value_error";
    const m = Number(f.minutes);
    if (!Number.isInteger(m) || m < MIN_MINUTES || m > MAX_MINUTES) out.minutes = "watch.form.minutes_error";
  } else {
    const n = Number(f.times);
    const iv = target.interval_s ?? 0;
    if (!Number.isInteger(n) || n < MIN_TIMES || n > MAX_TIMES || n * iv < MIN_MINUTES * 60) out.times = "watch.form.times_error";
  }
  if (f.note.length > MAX_NOTE) out.note = "watch.form.note_error";
  return out;
}

// body is what PUT /incidents/{id}/watch takes from a form.
export function body(f: Form, target: Condition): Record<string, unknown> {
  const out: Record<string, unknown> = { target: f.target, note: f.note.trim() };
  if (isMetric(target)) {
    out.value = Number(f.value);
    out.minutes = Number(f.minutes);
  } else {
    out.times = Number(f.times);
  }
  return out;
}

// timelineWhat says a watch event of the timeline from its detail.
export function timelineWhat(t: T, d: Record<string, unknown>): string {
  const c: Condition = {
    kind: String(d.kind ?? ""),
    target: String(d.target ?? ""),
    target_name: String(d.name ?? d.target ?? ""),
    value: typeof d.value === "number" ? d.value : null,
    unit: String(d.unit ?? ""),
    minutes: typeof d.minutes === "number" ? d.minutes : null,
    times: typeof d.times === "number" ? d.times : null,
    interval_s: null,
    clause: typeof d.clause === "string" ? d.clause : undefined,
  };
  const base = what(t, c);
  return isMetric(c) && c.minutes ? t("watch.for_minutes", { what: base, minutes: c.minutes }) : base;
}
