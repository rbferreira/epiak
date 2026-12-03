// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The severity rule on the left of a row or card with something open now (DESIGN.md §2, §4, §6):
// critical, high, medium or low for an open problem; resolved (--up) for a closed incident;
// undefined when nothing is open.
export type RuleSeverity = "critical" | "high" | "medium" | "low";
export type RuleTone = RuleSeverity | "resolved";

const severityRank: Record<RuleSeverity, number> = { critical: 0, high: 1, medium: 2, low: 3 };

// asRuleSeverity narrows a severity string to the four open severities that draw a rule; "info"
// and unknown values are not open problem severities.
export function asRuleSeverity(raw: string | null | undefined): RuleSeverity | undefined {
  if (raw === "critical" || raw === "high" || raw === "medium" || raw === "low") return raw;
  return undefined;
}

// worstSeverity returns the most severe open severity among candidates, or undefined when none
// carries an open severity.
export function worstSeverity(severities: Iterable<string | null | undefined>): RuleSeverity | undefined {
  let best: RuleSeverity | undefined;
  for (const raw of severities) {
    const s = asRuleSeverity(raw);
    if (s && (!best || severityRank[s] < severityRank[best])) best = s;
  }
  return best;
}
