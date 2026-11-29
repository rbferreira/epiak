// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// States and severities, always with their names next to the color (FR-025).
import { useTranslation } from "react-i18next";
import type { LiveStatus } from "../api/live";
import s from "./Status.module.css";

export type State = "up" | "down" | "impacted" | "maintenance" | "disabled" | "unknown";
export type Severity = "critical" | "high" | "medium" | "low" | "info";

// A speed check that failed by measuring less than its plan is up and slow, not down: it reads
// "below plan" (#276). The color stays the one of a failure, which it is.
export function StateBadge({ state, belowPlan = false, label }: { state: string; belowPlan?: boolean; label?: string }) {
  const { t } = useTranslation();
  return (
    <span className={s.state} data-state={state}>
      <span className={s.mark} aria-hidden="true" />
      {label ?? (belowPlan && state === "down" ? t("state.below_plan") : t("state." + state))}
    </span>
  );
}

// SeverityBadge names a severity; a resolved incident's is gray (DESIGN.md: color only on what is
// open).
export function SeverityBadge({ severity, resolved = false }: { severity: string; resolved?: boolean }) {
  const { t } = useTranslation();
  return (
    <span className={s.severity} data-severity={severity} data-resolved={resolved ? "" : undefined}>
      {t("severity." + severity)}
    </span>
  );
}

// LiveBadge says whether the screen follows changes as they happen (FR-008).
export function LiveBadge({ status }: { status: LiveStatus }) {
  const { t } = useTranslation();
  return (
    <span className={s.live} data-live={status} role="status" aria-live="polite">
      <span className={s.mark} aria-hidden="true" />
      {t("live." + status)}
    </span>
  );
}

const severityRank: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3, info: 4 };

// bySeverity orders incidents most severe first, then oldest first.
export function bySeverity<T extends { severity: string; opened_at: string }>(a: T, b: T): number {
  return (severityRank[a.severity] ?? 9) - (severityRank[b.severity] ?? 9) || a.opened_at.localeCompare(b.opened_at);
}
