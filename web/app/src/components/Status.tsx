// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// States and severities, always with their names next to the color (FR-025).
import { useTranslation } from "react-i18next";
import type { LiveStatus } from "../api/live";
import { useRestartKind } from "../routes/Settling";
import { restartStateKey, stateKeyOf } from "../routes/settlingModel";
import { Mark, type MarkTone } from "./Mark";
import s from "./Status.module.css";

export type State = "up" | "down" | "impacted" | "maintenance" | "restarting" | "disabled" | "unknown";
export type Severity = "critical" | "high" | "medium" | "low" | "info";

// A speed check that failed by measuring less than its plan is up and slow, not down: it reads
// "below plan" (#276). The color stays the one of a failure, which it is. A restarting machine has
// the tone of maintenance (nobody has to act); given its host, the badge says how it left
// ("Restarting" or "Shut down by command", spec 116) and otherwise says "Restarting". A row of the
// overview brings the kind with it (restart_kind); a screen that has only the host asks for its window.
export function StateBadge({ state, belowPlan = false, label, host, kind }: { state: string; belowPlan?: boolean; label?: string; host?: string; kind?: string }) {
  const { t } = useTranslation();
  if (state === "restarting" && host && kind === undefined && label === undefined) return <RestartBadge host={host} />;
  return (
    <span className={s.state} data-state={state}>
      <span className={s.mark} aria-hidden="true" />
      {label ?? (belowPlan && state === "down" ? t("state.below_plan") : t(stateKeyOf(state, kind)))}
    </span>
  );
}

// RestartBadge names how the host's machine left, from the open window; only asked for a host
// whose state is restarting, so the other badges need no query.
function RestartBadge({ host }: { host: string }) {
  const { t } = useTranslation();
  const kind = useRestartKind(host);
  return (
    <span className={s.state} data-state="restarting">
      <span className={s.mark} aria-hidden="true" />
      {t(restartStateKey(kind))}
    </span>
  );
}

// severityTone maps a severity word to its mark tone; "info" and unknown values stay plain.
export function severityTone(severity: string): MarkTone {
  if (severity === "critical" || severity === "high" || severity === "medium" || severity === "low") return severity;
  return "plain";
}

// SeverityBadge names a severity through Mark; a resolved or closed incident's is plain (DESIGN.md
// §2 and §4: color and uppercase only on what is open).
export function SeverityBadge({ severity, resolved = false }: { severity: string; resolved?: boolean }) {
  const { t } = useTranslation();
  const open = !resolved;
  return (
    <Mark
      tone={open ? severityTone(severity) : "plain"}
      upper={open && (severity === "critical" || severity === "high")}
      data-severity={severity}
      data-resolved={resolved ? "" : undefined}
    >
      {t("severity." + severity)}
    </Mark>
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
