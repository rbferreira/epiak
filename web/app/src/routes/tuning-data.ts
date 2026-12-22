// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The shape of GET /insights/tuning (spec 057) and the pure mapping from a suggestion to the
// sentence the screen shows. The rules themselves are on the server; this file only words them.

export type SuggestionKind = "confirmation" | "threshold_duration" | "threshold_value";

export interface Suggestion {
  kind: SuggestionKind;
  object: { key: string; name: string };
  current: number;
  proposed: number;
  unit: "s" | "value";
  incidents: number;
  flapping: number;
  short: number;
  avoided: number | null;
  link: string;
}

export interface Rules {
  window_s: number;
  short_s: number;
  min_incidents: number;
  confirm_min_s: number;
  confirm_max_s: number;
  for_short_s: number;
  for_max_s: number;
  value_step: number;
}

export interface Tuning {
  window: { from: string; to: string };
  rules: Rules;
  suggestions: Suggestion[];
}

export interface Line {
  key: string;
  values: Record<string, string | number>;
}

// tuningLine picks the sentence of a suggestion and fills it in, numbers in the reader's language.
export function tuningLine(s: Suggestion, lang: string): Line {
  const num = new Intl.NumberFormat(lang, { maximumFractionDigits: 2 });
  const values = {
    object: s.object.name,
    current: num.format(s.current),
    proposed: num.format(s.proposed),
    count: s.incidents, // the sentence is worded by how many incidents there were
    flapping: s.flapping,
    avoided: s.avoided ?? 0,
  };
  switch (s.kind) {
    case "confirmation":
      return { key: "tuning.confirmation", values };
    case "threshold_duration":
      return { key: "tuning.duration", values };
    default:
      return { key: "tuning.value", values };
  }
}

// ruleValues states the constants the report used, in the units people read them in.
export function ruleValues(r: Rules): Record<string, number> {
  return {
    days: Math.round(r.window_s / 86_400),
    short: Math.round(r.short_s / 60),
    min: r.min_incidents,
    confirm: r.confirm_max_s,
    forMax: r.for_max_s,
    step: Math.round(r.value_step * 100),
  };
}
